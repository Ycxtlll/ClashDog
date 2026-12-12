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
