package clashparse

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

const yamlSub = `port: 7890
socks-port: 7891
proxies:
  - name: HK 01
    type: ss
    server: hk1.example.com
    port: 8388
    cipher: aes-256-gcm
    password: sekrit
    udp: true
  - name: TKY 02
    type: vmess
    server: tk.example.com
    port: 443
    uuid: xxxx
    tls: true
proxy-groups:
  - name: PROXY
    type: select
    proxies:
      - HK 01
      - TKY 02
  - name: auto
    type: url-test
    proxies:
      - HK 01
`

func TestParseYAML(t *testing.T) {
	p, err := Parse([]byte(yamlSub))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(p.Proxies) != 2 {
		t.Fatalf("want 2 proxies, got %d", len(p.Proxies))
	}
	p0 := p.Proxies[0]
	if p0.Name != "HK 01" || p0.Type != "ss" || p0.Server != "hk1.example.com" || p0.Port != 8388 {
		t.Errorf("proxy0 = %+v", p0)
	}
	if p0.Extra["cipher"] != "aes-256-gcm" || p0.Extra["udp"] != true {
		t.Errorf("proxy0 extra = %+v", p0.Extra)
	}
	p1 := p.Proxies[1]
	if p1.Name != "TKY 02" || !p1.TLS || p1.Port != 443 {
		t.Errorf("proxy1 = %+v", p1)
	}
	if len(p.Groups) != 2 {
		t.Fatalf("want 2 groups, got %d", len(p.Groups))
	}
	if len(p.Groups[0].Proxies) != 2 || p.Groups[0].Name != "PROXY" {
		t.Errorf("group0 = %+v", p.Groups[0])
	}
}

func TestParseBase64YAML(t *testing.T) {
	enc := base64.StdEncoding.EncodeToString([]byte(yamlSub))
	p, err := Parse([]byte(enc))
	if err != nil {
		t.Fatalf("Parse(base64): %v", err)
	}
	if len(p.Proxies) != 2 {
		t.Fatalf("want 2 proxies, got %d", len(p.Proxies))
	}
}

func TestParseLinks(t *testing.T) {
	vobj := map[string]any{
		"v": "2", "ps": "VM node", "add": "vm.example.com", "port": "443",
		"id": "uuid", "net": "ws", "path": "/ws", "tls": "tls",
	}
	vj, _ := json.Marshal(vobj)
	vmlink := "vmess://" + base64.StdEncoding.EncodeToString(vj) + "#VM%20node"

	ssPlain := "ss://aes-256-gcm:pw@ss1.example.com:8388/#SS%20Plain"
	ssB64 := "ss://" + base64.StdEncoding.EncodeToString([]byte("aes-256-gcm:pw@ss2.example.com:8388")) + "#SS%20B64"
	trojan := "trojan://password@tr.example.com:443?sni=tr.example.com#TR%20Node"
	vless := "vless://uuid-123@vl.example.com:2053?encryption=none#VL%20Node"
	hy2 := "hysteria2://auth@hy.example.com:8443/insecure#HY2"

	body := strings.Join([]string{vmlink, ssPlain, ssB64, trojan, vless, hy2}, "\n")
	p, err := Parse([]byte(body))
	if err != nil {
		t.Fatalf("Parse(links): %v", err)
	}
	if len(p.Proxies) != 6 {
		t.Fatalf("want 6 proxies, got %d: %+v", len(p.Proxies), p.Proxies)
	}
	want := []struct {
		name, typ, server string
		port              int
		tls               bool
	}{
		{"VM node", "vmess", "vm.example.com", 443, true},
		{"SS Plain", "ss", "ss1.example.com", 8388, false},
		{"SS B64", "ss", "ss2.example.com", 8388, false},
		{"TR Node", "trojan", "tr.example.com", 443, true},
		{"VL Node", "vless", "vl.example.com", 2053, false},
		{"HY2", "hysteria2", "hy.example.com", 8443, true},
	}
	for i, w := range want {
		got := p.Proxies[i]
		if got.Name != w.name || got.Type != w.typ || got.Server != w.server || got.Port != w.port || got.TLS != w.tls {
			t.Errorf("link %d: got %+v want %+v", i, got, w)
		}
	}
}

func TestParseErrors(t *testing.T) {
	if _, err := Parse(nil); err == nil {
		t.Error("empty body should fail")
	}
	if _, err := Parse([]byte("hello world, not a subscription")); err == nil {
		t.Error("garbage should fail")
	}
}

// singleExtra parses a one-link body and returns its Extra map.
func singleExtra(t *testing.T, link string) map[string]any {
	t.Helper()
	p, err := Parse([]byte(link))
	if err != nil || len(p.Proxies) != 1 {
		t.Fatalf("parse %q: err=%v proxies=%d", link, err, len(p.Proxies))
	}
	return p.Proxies[0].Extra
}

func TestParseSSLinkParams(t *testing.T) {
	b64 := func(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
	cases := []struct {
		link string
		want map[string]any
	}{
		// SIP002 with base64 userinfo.
		{"ss://" + b64("aes-256-gcm:pw") + "@ss1.example.com:8388#A",
			map[string]any{"cipher": "aes-256-gcm", "password": "pw"}},
		// Plain userinfo whose password itself contains ':'.
		{"ss://aes-128-gcm:pa:ss@ss2.example.com:1#B",
			map[string]any{"cipher": "aes-128-gcm", "password": "pa:ss"}},
		// Percent-encoded '@' in the password.
		{"ss://aes-256-gcm:p%40ss@ss3.example.com:2#C",
			map[string]any{"cipher": "aes-256-gcm", "password": "p@ss"}},
		// Legacy SIP001: the whole line body is base64.
		{"ss://" + b64("chacha20-ietf-poly1305:pw@ss4.example.com:8388") + "#D",
			map[string]any{"cipher": "chacha20-ietf-poly1305", "password": "pw"}},
		// SIP003 plugin query.
		{"ss://aes-256-gcm:pw@ss5.example.com:8388?plugin=obfs-local#E",
			map[string]any{"cipher": "aes-256-gcm", "password": "pw", "plugin": "obfs-local"}},
		// Scheme alias.
		{"shadowsocks://" + b64("aes-256-gcm:pw") + "@ss6.example.com:8388#F",
			map[string]any{"cipher": "aes-256-gcm", "password": "pw"}},
	}
	for i, c := range cases {
		got := singleExtra(t, c.link)
		for k, want := range c.want {
			if got == nil || got[k] != want {
				t.Errorf("case %d: extra[%s] = %v, want %v (full=%v)", i, k, got[k], want, got)
			}
		}
	}
}

func TestParseTrojanVlessHy2Params(t *testing.T) {
	trojan := "trojan://pass%40word@tr.example.com:443?sni=real.example.com&allowInsecure=1#TR"
	got := singleExtra(t, trojan)
	if got["password"] != "pass@word" || got["sni"] != "real.example.com" || got["skip-cert-verify"] != true {
		t.Errorf("trojan extra = %v", got)
	}

	vless := "vless://uuid-1@vl.example.com:2053?encryption=none&security=reality&flow=xtls-rprx-vision&pbk=PK&sid=SID&type=grpc&serviceName=svc&fp=chrome#VL"
	got = singleExtra(t, vless)
	if got["uuid"] != "uuid-1" || got["flow"] != "xtls-rprx-vision" ||
		got["pbk"] != "PK" || got["sid"] != "SID" ||
		got["network"] != "grpc" || got["service-name"] != "svc" ||
		got["fingerprint"] != "chrome" {
		t.Errorf("vless extra = %v", got)
	}
	if _, ok := got["encryption"]; ok {
		t.Errorf("vless encryption=none must be dropped: %v", got)
	}

	hy2 := "hysteria2://auth%40hy@hy.example.com:8443/insecure?obfs=salamander&obfs-password=op#HY"
	got = singleExtra(t, hy2)
	if got["password"] != "auth@hy" || got["obfs"] != "salamander" ||
		got["obfs-password"] != "op" || got["skip-cert-verify"] != true {
		t.Errorf("hysteria2 extra = %v", got)
	}
}

func TestParseVmessLinkParams(t *testing.T) {
	vobj := map[string]any{
		"v": "2", "ps": "VM", "add": "vm.example.com", "port": 443,
		"id": "u-1", "aid": "2", "net": "ws", "host": "h.example.com",
		"path": "/p", "tls": "tls", "fp": "chrome",
	}
	vj, _ := json.Marshal(vobj)
	link := "vmess://" + base64.StdEncoding.EncodeToString(vj) + "#VM"
	got := singleExtra(t, link)
	if got["uuid"] != "u-1" || got["alterId"] != "2" ||
		got["network"] != "ws" || got["host"] != "h.example.com" ||
		got["path"] != "/p" || got["fingerprint"] != "chrome" {
		t.Errorf("vmess extra = %v", got)
	}
}

func TestYAMLKeyAliases(t *testing.T) {
	body := `proxies:
  - name: A
    type: trojan
    server: a.example.com
    port: 443
    password: pw
    sni: real.example.com
    client-fingerprint: chrome
    ws-opts:
      path: /ws
      headers:
        Host: ws.example.com
    servername: srv.example.com
  - name: B
    type: vless
    server: b.example.com
    port: 2053
    uuid: u1
    servername: b.example.com
    public-key: pk
    short-id: sid
    alter-id: 3
    grpc-service-name: gs
`
	p, err := Parse([]byte(body))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	a, b := p.Proxies[0].Extra, p.Proxies[1].Extra
	if a["sni"] != "real.example.com" {
		t.Errorf("native sni must win over servername alias: %v", a)
	}
	if a["fingerprint"] != "chrome" || a["path"] != "/ws" || a["host"] != "ws.example.com" {
		t.Errorf("yaml extra = %v", a)
	}
	if b["sni"] != "b.example.com" || b["pbk"] != "pk" || b["sid"] != "sid" ||
		b["alterId"] != 3 || b["service-name"] != "gs" {
		t.Errorf("alias extra = %v", b)
	}
}

func TestFormatBytes(t *testing.T) {
	cases := []struct {
		in   uint64
		want string
	}{
		{0, "0 B"},
		{1023, "1023 B"},
		{1024, "1.00 KB"},
		{1536, "1.50 KB"},
		{1 << 30, "1.00 GB"},
		{10 << 30, "10.00 GB"},
	}
	for _, c := range cases {
		if got := FormatBytes(c.in); got != c.want {
			t.Errorf("FormatBytes(%d) = %q want %q", c.in, got, c.want)
		}
	}
}

func TestFormatPair(t *testing.T) {
	cases := []struct {
		used, total uint64
		want        string
	}{
		{6 << 30, 100 << 30, "6.0/100.0 GB"},
		{512, 1024, "0.5/1.0 KB"},
		{1536, 2048, "1.5/2.0 KB"},
	}
	for _, c := range cases {
		if got := FormatPair(c.used, c.total); got != c.want {
			t.Errorf("FormatPair(%d,%d) = %q want %q", c.used, c.total, got, c.want)
		}
	}
}

func TestQuotaMath(t *testing.T) {
	q := Quota{Upload: 100, Download: 300, Total: 1000, Expire: 1767225600}
	if q.Used() != 400 {
		t.Errorf("Used = %d", q.Used())
	}
	if q.Percent() != 40 {
		t.Errorf("Percent = %f", q.Percent())
	}
	if q.ExpireTime().Unix() != 1767225600 {
		t.Errorf("ExpireTime = %v", q.ExpireTime())
	}
	if (Quota{}).ExpireTime() != (time.Time{}) {
		t.Error("zero expire should give zero time")
	}
}
