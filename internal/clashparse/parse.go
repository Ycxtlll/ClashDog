// Package clashparse turns a Clash subscription body into a structured
// profile. Three input shapes are supported:
//
//  1. Clash YAML (proxies / proxy-groups)
//  2. base64-wrapped Clash YAML
//  3. a newline-separated list of proxy links
//     (ss:// vmess:// trojan:// vless:// hysteria2:// ...)
//
// Both paths normalize node parameters onto one canonical Extra key set
// (cipher/password/uuid/flow/sni/... — see docs/PROTOCOL.md §5), so
// internal/tunnel can dial a node without knowing its source format.
package clashparse

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Proxy is one node.
type Proxy struct {
	Name      string         `yaml:"name"`
	Type      string         `yaml:"type"`
	Server    string         `yaml:"server"`
	Port      int            `yaml:"port"`
	TLS       bool           `yaml:"tls,omitempty"`
	Extra     map[string]any `yaml:"extra,omitempty"`
	LatencyMs int64          `yaml:"latency_ms"` // -1 = not measured
	Alive     bool           `yaml:"alive"`
}

// Group is a proxy-group entry.
type Group struct {
	Name    string   `yaml:"name"`
	Type    string   `yaml:"type"`
	Proxies []string `yaml:"proxies,omitempty"`
}

// Quota comes from the subscription-userinfo response header.
type Quota struct {
	Upload   uint64 `yaml:"upload"`
	Download uint64 `yaml:"download"`
	Total    uint64 `yaml:"total"`
	Expire   int64  `yaml:"expire"` // unix seconds; 0 = unknown
	Has      bool   `yaml:"has"`
}

// Used returns upload+download, the usual "used traffic" figure.
func (q Quota) Used() uint64 { return q.Upload + q.Download }

// Percent returns used/total in [0, ∞). 0 when total is unknown.
func (q Quota) Percent() float64 {
	if q.Total == 0 {
		return 0
	}
	return float64(q.Used()) / float64(q.Total) * 100
}

// ExpireTime returns the expiry as a time.Time (zero value when unknown).
func (q Quota) ExpireTime() time.Time {
	if q.Expire <= 0 {
		return time.Time{}
	}
	return time.Unix(q.Expire, 0)
}

// Profile is a parsed subscription.
type Profile struct {
	Proxies []Proxy  `yaml:"proxies"`
	Groups  []Group  `yaml:"groups,omitempty"`
	Rules   []string `yaml:"rules,omitempty"`
	Quota   Quota    `yaml:"quota,omitempty"`
}

// Parse detects the subscription format and parses it.
func Parse(body []byte) (*Profile, error) {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 {
		return nil, errors.New("空的订阅内容")
	}
	if p, ok := tryYAML(trimmed); ok {
		return p, nil
	}
	if dec, err := tryBase64(trimmed); err == nil {
		dec = bytes.TrimSpace(dec)
		if p, ok := tryYAML(dec); ok {
			return p, nil
		}
		if p, ok := tryLinks(dec); ok {
			return p, nil
		}
	}
	if p, ok := tryLinks(trimmed); ok {
		return p, nil
	}
	return nil, errors.New("无法识别的订阅格式")
}

// ---------------------------------------------------------------- YAML

func tryYAML(b []byte) (*Profile, bool) {
	var raw map[string]any
	if err := yaml.Unmarshal(b, &raw); err != nil || raw == nil {
		return nil, false
	}
	list, ok := raw["proxies"].([]any)
	if !ok {
		return nil, false
	}
	p := &Profile{}
	for _, item := range list {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		px := Proxy{LatencyMs: -1}
		px.Name = str(m["name"])
		px.Type = str(m["type"])
		px.Server = str(m["server"])
		px.Port = intOf(m["port"])
		switch v := m["tls"].(type) {
		case bool:
			px.TLS = v
		case string:
			px.TLS = v != "" && v != "false"
		}
		extra := map[string]any{}
		for k, v := range m {
			switch k {
			case "name", "type", "server", "port", "tls":
				continue
			case "ws-opts", "ws-headers":
				flattenTransportOpts(extra, v)
				continue
			}
			if ck, ok := extraKeyAlias[k]; ok {
				if _, exists := extra[ck]; exists {
					extra[k] = v // canonical name taken; keep the native spelling
					continue
				}
				extra[ck] = v
				continue
			}
			extra[k] = v
		}
		if len(extra) > 0 {
			px.Extra = extra
		}
		p.Proxies = append(p.Proxies, px)
	}
	if gr, ok := raw["proxy-groups"].([]any); ok {
		for _, item := range gr {
			m, ok := item.(map[string]any)
			if !ok {
				continue
			}
			g := Group{Name: str(m["name"]), Type: str(m["type"])}
			if pl, ok := m["proxies"].([]any); ok {
				for _, x := range pl {
					if s := str(x); s != "" {
						g.Proxies = append(g.Proxies, s)
					}
				}
			}
			p.Groups = append(p.Groups, g)
		}
	}
	if rl, ok := raw["rules"].([]any); ok {
		for _, x := range rl {
			if s := str(x); s != "" {
				p.Rules = append(p.Rules, s)
			}
		}
	}
	if len(p.Proxies) == 0 {
		return nil, false
	}
	return p, true
}

// extraKeyAlias maps native clash YAML key spellings onto the canonical Extra
// key set shared with the link parser (docs/PROTOCOL.md §5).
var extraKeyAlias = map[string]string{
	"client-fingerprint": "fingerprint",
	"fp":                 "fingerprint",
	"servername":         "sni",
	"serviceName":        "service-name",
	"grpc-service-name":  "service-name",
	"ws-path":            "path",
	"alter-id":           "alterId",
	"public-key":         "pbk",
	"short-id":           "sid",
}

// flattenTransportOpts lifts clash's nested ws-opts / ws-headers maps into the
// canonical flat keys path/host.
func flattenTransportOpts(extra map[string]any, v any) {
	m, ok := v.(map[string]any)
	if !ok {
		return
	}
	for k, val := range m {
		switch strings.ToLower(k) {
		case "path":
			setStr(extra, "path", str(val))
		case "host":
			setStr(extra, "host", str(val))
		case "headers":
			if hm, ok := val.(map[string]any); ok {
				for hk, hv := range hm {
					if strings.EqualFold(hk, "host") {
						setStr(extra, "host", str(hv))
					}
				}
			}
		}
	}
}

// ---------------------------------------------------------------- base64

func tryBase64(b []byte) ([]byte, error) {
	var buf bytes.Buffer
	for _, c := range b {
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
			c == '+' || c == '/' || c == '=' || c == '-' || c == '_' {
			buf.WriteByte(c)
		}
	}
	s := buf.String()
	if len(s) < 16 {
		return nil, errors.New("too short for base64")
	}
	encs := []*base64.Encoding{
		base64.StdEncoding,
		base64.URLEncoding,
		base64.RawStdEncoding,
		base64.RawURLEncoding,
	}
	for _, enc := range encs {
		if dec, err := enc.DecodeString(s); err == nil && looksTextual(dec) {
			return dec, nil
		}
	}
	return nil, errors.New("not valid base64")
}

func looksTextual(b []byte) bool {
	if len(b) == 0 {
		return false
	}
	printable := 0
	for _, c := range b {
		if c == '\n' || c == '\r' || c == '\t' || (c >= 0x20 && c < 0x7f) || c >= 0x80 {
			printable++
		}
	}
	return float64(printable)/float64(len(b)) > 0.9
}

// ---------------------------------------------------------------- links

func tryLinks(b []byte) (*Profile, bool) {
	p := &Profile{}
	seen := map[string]bool{}
	for _, raw := range bytes.Split(b, []byte("\n")) {
		line := strings.TrimSpace(string(raw))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		px, ok := parseLink(line)
		if !ok {
			continue
		}
		key := px.Type + "|" + px.Name
		if seen[key] {
			continue
		}
		seen[key] = true
		p.Proxies = append(p.Proxies, px)
	}
	if len(p.Proxies) == 0 {
		return nil, false
	}
	return p, true
}

func parseLink(line string) (Proxy, bool) {
	idx := strings.Index(line, "://")
	if idx <= 0 {
		return Proxy{}, false
	}
	scheme := strings.ToLower(line[:idx])
	switch scheme {
	case "shadowsocks":
		scheme = "ss"
	case "hy2":
		scheme = "hysteria2"
	}
	rest := line[idx+3:]

	frag := ""
	if h := strings.IndexByte(rest, '#'); h >= 0 {
		frag = rest[h+1:]
		rest = rest[:h]
	}
	name := frag
	if u, err := url.PathUnescape(frag); err == nil && u != "" {
		name = u
	}
	query := ""
	if q := strings.IndexByte(rest, '?'); q >= 0 {
		query = rest[q+1:]
		rest = rest[:q]
	}

	px := Proxy{Name: name, Type: scheme, LatencyMs: -1}

	switch scheme {
	case "vmess":
		dec, err := tryBase64([]byte(rest))
		if err != nil {
			return Proxy{}, false
		}
		var v map[string]any
		if err := json.Unmarshal(dec, &v); err != nil {
			return Proxy{}, false
		}
		if ps := str(v["ps"]); ps != "" {
			px.Name = ps
		}
		px.Server = str(v["add"])
		px.Port = intOf(v["port"])
		if t := str(v["tls"]); t != "" && t != "false" {
			px.TLS = true
		}
		extra := map[string]any{}
		if id := str(v["id"]); id != "" {
			extra["uuid"] = id
		}
		if v["aid"] != nil {
			extra["alterId"] = v["aid"]
		}
		for _, k := range []string{"cipher", "scy", "sni", "alpn", "obfs"} {
			if v[k] != nil {
				extra[k] = v[k]
			}
		}
		setStr(extra, "network", str(v["net"]))
		setStr(extra, "host", str(v["host"]))
		setStr(extra, "path", str(v["path"]))
		setStr(extra, "fingerprint", str(v["fp"]))
		setStr(extra, "obfs-password", str(v["obfsParam"]))
		if len(extra) > 0 {
			px.Extra = extra
		}
		return px, px.Server != ""

	case "ss":
		// SIP002: [userinfo]@host:port — userinfo is base64("method:password")
		// or plain "method:password". SIP001 (legacy): the whole rest is
		// base64("method:password@host:port").
		userinfo, hostport := "", rest
		if at := strings.LastIndexByte(rest, '@'); at >= 0 {
			userinfo, hostport = rest[:at], rest[at+1:]
		} else if dec, err := tryBase64([]byte(rest)); err == nil {
			hostport = string(dec)
			if at := strings.LastIndexByte(hostport, '@'); at >= 0 {
				userinfo, hostport = hostport[:at], hostport[at+1:]
			}
		}
		if i := strings.IndexAny(hostport, "?/"); i >= 0 {
			hostport = hostport[:i]
		}
		h, p, err := net.SplitHostPort(hostport)
		if err != nil {
			return Proxy{}, false
		}
		port, _ := strconv.Atoi(p)
		px.Server, px.Port = h, port
		extra := map[string]any{}
		if cipher, password, ok := splitSSUserinfo(userinfo); ok {
			extra["cipher"] = cipher
			extra["password"] = password
		}
		if query != "" {
			qv, _ := url.ParseQuery(query)
			if v := qv.Get("plugin"); v != "" {
				extra["plugin"] = v
			}
			if v := qv.Get("plugin-opts"); v != "" {
				extra["plugin-opts"] = v
			}
		}
		if len(extra) > 0 {
			px.Extra = extra
		}
		return px, px.Server != ""

	default:
		full := scheme + "://" + rest
		if query != "" {
			full += "?" + query
		}
		u, err := url.Parse(full)
		if err != nil || u.Hostname() == "" {
			return Proxy{}, false
		}
		px.Server = u.Hostname()
		if p := u.Port(); p != "" {
			port, _ := strconv.Atoi(p)
			px.Port = port
		} else {
			px.Port = defaultPort(scheme)
		}
		q := u.Query()
		extra := map[string]any{}
		setStr(extra, "sni", q.Get("sni"))
		setStr(extra, "alpn", q.Get("alpn"))
		setStr(extra, "fingerprint", firstNonEmpty(q.Get("fp"), q.Get("fingerprint")))
		setStr(extra, "network", q.Get("type"))
		setStr(extra, "host", q.Get("host"))
		setStr(extra, "path", q.Get("path"))
		setStr(extra, "service-name", firstNonEmpty(q.Get("serviceName"), q.Get("service-name")))
		switch scheme {
		case "trojan":
			px.TLS = true
			setStr(extra, "password", linkUserinfo(u))
			setBoolQ(extra, "skip-cert-verify", q, "skip-cert-verify", "allowInsecure")
		case "vless":
			if id := u.User.Username(); id != "" {
				extra["uuid"] = id
			}
			setStr(extra, "flow", q.Get("flow"))
			if enc := q.Get("encryption"); enc != "" && enc != "none" {
				extra["encryption"] = enc
			}
			setStr(extra, "pbk", q.Get("pbk"))
			setStr(extra, "sid", q.Get("sid"))
			if sec := q.Get("security"); sec == "tls" || sec == "reality" {
				px.TLS = true
			}
			setBoolQ(extra, "skip-cert-verify", q, "skip-cert-verify", "allowInsecure")
		case "hysteria2":
			px.TLS = true
			setStr(extra, "password", linkUserinfo(u))
			setStr(extra, "obfs", q.Get("obfs"))
			setStr(extra, "obfs-password", q.Get("obfs-password"))
			setBoolQ(extra, "skip-cert-verify", q, "insecure", "skip-cert-verify")
			if strings.Contains(u.Path, "insecure") {
				extra["skip-cert-verify"] = true
			}
		}
		if len(extra) > 0 {
			px.Extra = extra
		}
		return px, true
	}
}

func defaultPort(scheme string) int {
	switch scheme {
	case "trojan", "vless", "hysteria2", "hy2", "https":
		return 443
	case "socks5":
		return 1080
	case "http":
		return 80
	}
	return 0
}

func setStr(m map[string]any, key, v string) {
	if v != "" {
		m[key] = v
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

// setBoolQ records a boolean flag from the first present query key. A bare
// "?flag" (empty value) counts as true.
func setBoolQ(m map[string]any, key string, q url.Values, names ...string) {
	for _, name := range names {
		vs, ok := q[name]
		if !ok || len(vs) == 0 {
			continue
		}
		switch strings.ToLower(vs[0]) {
		case "0", "false":
			m[key] = false
		default:
			m[key] = true
		}
		return
	}
}

// linkUserinfo returns the decoded userinfo of a link URL, which for trojan /
// vless / hysteria2 links carries the password or uuid.
func linkUserinfo(u *url.URL) string {
	if u == nil || u.User == nil {
		return ""
	}
	if p, ok := u.User.Password(); ok {
		return p
	}
	return u.User.Username()
}

// splitSSUserinfo decodes SIP002 userinfo: either plain "method:password" or
// base64 of it (possibly percent-encoded).
func splitSSUserinfo(userinfo string) (cipher, password string, ok bool) {
	if userinfo == "" {
		return "", "", false
	}
	info := userinfo
	if u, err := url.PathUnescape(info); err == nil {
		info = u
	}
	if !strings.Contains(info, ":") {
		dec, err := tryBase64([]byte(info))
		if err != nil {
			return "", "", false
		}
		info = string(dec)
	}
	i := strings.IndexByte(info, ':')
	if i <= 0 {
		return "", "", false
	}
	return info[:i], info[i+1:], true
}

// ---------------------------------------------------------------- helpers

func str(v any) string {
	switch s := v.(type) {
	case string:
		return s
	case nil:
		return ""
	default:
		return fmt.Sprint(v)
	}
}

func intOf(v any) int {
	switch n := v.(type) {
	case int:
		return n
	case int64:
		return int(n)
	case float64:
		return int(n)
	case string:
		i, _ := strconv.Atoi(n)
		return i
	}
	return 0
}

// FormatPair formats used/total sharing one unit, e.g. "6.0/100.0 GB".
func FormatPair(used, total uint64) string {
	const k = 1024.0
	units := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	f := float64(total)
	i := 0
	for f >= k && i < len(units)-1 {
		f /= k
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0f/%.0f %s", float64(used), float64(total), units[0])
	}
	div := 1.0
	for j := 0; j < i; j++ {
		div *= k
	}
	return fmt.Sprintf("%.1f/%.1f %s", float64(used)/div, float64(total)/div, units[i])
}

// FormatBytes renders a byte count as a human-friendly string.
func FormatBytes(n uint64) string {
	const k = 1024.0
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KB", "MB", "GB", "TB", "PB"}
	f := float64(n)
	i := -1
	for f >= k && i < len(units)-1 {
		f /= k
		i++
	}
	return fmt.Sprintf("%.2f %s", f, units[i])
}
