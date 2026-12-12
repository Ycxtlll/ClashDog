// Package clashparse turns a Clash subscription body into a structured
// profile. Three input shapes are supported:
//
//  1. Clash YAML (proxies / proxy-groups)
//  2. base64-wrapped Clash YAML
//  3. a newline-separated list of proxy links
//     (ss:// vmess:// trojan:// vless:// hysteria2:// ...)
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
	Proxies []Proxy `yaml:"proxies"`
	Groups  []Group `yaml:"groups,omitempty"`
	Quota   Quota   `yaml:"quota,omitempty"`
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
	if len(p.Proxies) == 0 {
		return nil, false
	}
	return p, true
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
	if q := strings.IndexByte(rest, '?'); q >= 0 {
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
		for _, k := range []string{"net", "host", "path", "aid", "cipher", "sni", "alpn"} {
			if v[k] != nil {
				extra[k] = v[k]
			}
		}
		if len(extra) > 0 {
			px.Extra = extra
		}
		return px, px.Server != ""

	case "ss", "shadowsocks":
		hostport := rest
		if at := strings.LastIndexByte(rest, '@'); at >= 0 {
			hostport = rest[at+1:]
		} else {
			dec, err := tryBase64([]byte(rest))
			if err != nil {
				return Proxy{}, false
			}
			hostport = string(dec)
		}
		if q := strings.IndexByte(hostport, '?'); q >= 0 {
			hostport = hostport[:q]
		}
		if q := strings.IndexByte(hostport, '/'); q >= 0 {
			hostport = hostport[:q]
		}
		if at := strings.LastIndexByte(hostport, '@'); at >= 0 {
			hostport = hostport[at+1:]
		}
		h, p, err := net.SplitHostPort(hostport)
		if err != nil {
			return Proxy{}, false
		}
		port, _ := strconv.Atoi(p)
		px.Server, px.Port = h, port
		return px, px.Server != ""

	default:
		u, err := url.Parse(scheme + "://" + rest)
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
		switch scheme {
		case "trojan", "hysteria2", "hy2":
			px.TLS = true
		}
		if sni := u.Query().Get("sni"); sni != "" {
			px.Extra = map[string]any{"sni": sni}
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
