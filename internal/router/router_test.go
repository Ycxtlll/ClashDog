package router

import (
	"context"
	"errors"
	"net"
	"testing"
)

type fakeDialer struct {
	targets []string
	conn    net.Conn
	err     error
}

func (f *fakeDialer) DialContext(_ context.Context, target string) (net.Conn, error) {
	f.targets = append(f.targets, target)
	return f.conn, f.err
}

func TestParseMode(t *testing.T) {
	cases := map[string]Mode{
		"direct": ModeDirect, "DIRECT": ModeDirect,
		"rule": ModeRule, "rules": ModeRule,
		"global": ModeGlobal, "": ModeGlobal, "junk": ModeGlobal,
	}
	for in, want := range cases {
		if got := ParseMode(in); got != want {
			t.Errorf("ParseMode(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestParseRules(t *testing.T) {
	rules := ParseRules([]string{
		"DOMAIN,example.com,DIRECT",
		"DOMAIN-SUFFIX,google.com,PROXY",
		"DOMAIN-KEYWORD,ads,REJECT",
		"IP-CIDR,10.0.0.0/8,DIRECT,no-resolve",
		"IP-CIDR6,::1/128,DIRECT",
		"MATCH,DIRECT",
		"RULE-SET,reject-list,REJECT",
		"GEOIP,CN,DIRECT",
		"DOMAIN",       // no policy → skipped
		"RULE-SET,foo", // incomplete → skipped
		"",
	})
	if len(rules) != 6 {
		t.Fatalf("got %d rules, want 6: %+v", len(rules), rules)
	}
	if rules[0].Verdict != VerdictDirect || rules[1].Verdict != VerdictProxy || rules[2].Verdict != VerdictReject {
		t.Fatalf("verdicts wrong: %+v", rules[:3])
	}
}

func TestDecideModes(t *testing.T) {
	rules := ParseRules([]string{"DOMAIN,example.com,DIRECT", "DOMAIN-SUFFIX,ads.test,REJECT"})

	r := New(ModeDirect, rules, nil)
	if got := r.Decide("example.com:443"); got != VerdictDirect {
		t.Fatalf("direct mode = %v", got)
	}
	r = New(ModeGlobal, rules, nil)
	if got := r.Decide("example.com:443"); got != VerdictProxy {
		t.Fatalf("global mode = %v", got)
	}
	r = New(ModeRule, rules, nil)
	if got := r.Decide("example.com:443"); got != VerdictDirect {
		t.Fatalf("rule domain = %v", got)
	}
	if got := r.Decide("x.ads.test:443"); got != VerdictReject {
		t.Fatalf("rule suffix = %v", got)
	}
	if got := r.Decide("other.test:443"); got != VerdictProxy {
		t.Fatalf("rule fallback = %v", got)
	}
}

func TestRuleIPCIDR(t *testing.T) {
	r := New(ModeRule, ParseRules([]string{"IP-CIDR,10.0.0.0/8,DIRECT", "IP-CIDR6,fd00::/8,DIRECT"}), nil)
	if got := r.Decide("10.1.2.3:80"); got != VerdictDirect {
		t.Fatalf("ipv4 cidr = %v", got)
	}
	if got := r.Decide("[fd00::1]:80"); got != VerdictDirect {
		t.Fatalf("ipv6 cidr = %v", got)
	}
	if got := r.Decide("11.0.0.1:80"); got != VerdictProxy {
		t.Fatalf("ipv4 outside = %v", got)
	}
}

func TestRuleKeywordAndCase(t *testing.T) {
	r := New(ModeRule, ParseRules([]string{"DOMAIN-KEYWORD,ADs,REJECT", "DOMAIN,Example.COM,DIRECT"}), nil)
	if got := r.Decide("tracker-ADS.example.net:443"); got != VerdictReject {
		t.Fatalf("keyword = %v", got)
	}
	if got := r.Decide("example.com:443"); got != VerdictDirect {
		t.Fatalf("domain case-insensitive = %v", got)
	}
}

func TestPolicyGroupNames(t *testing.T) {
	r := New(ModeRule, ParseRules([]string{
		"DOMAIN-SUFFIX,local,🎯 本地直连",
		"DOMAIN-KEYWORD,ads,广告拦截",
		"DOMAIN,cdn.example.com,♻️ 自动选择",
	}), nil)
	if got := r.Decide("nas.local:80"); got != VerdictDirect {
		t.Fatalf("本地直连 group = %v", got)
	}
	if got := r.Decide("ads.example.com:443"); got != VerdictReject {
		t.Fatalf("广告拦截 group = %v", got)
	}
	if got := r.Decide("cdn.example.com:443"); got != VerdictProxy {
		t.Fatalf("auto-select group = %v", got)
	}
}

func TestDialDispatches(t *testing.T) {
	eg := &fakeDialer{}
	r := New(ModeGlobal, nil, eg)
	_, verdict, err := r.DialContext(context.Background(), "example.com:443")
	if err != nil || verdict != VerdictProxy {
		t.Fatalf("global dial: verdict=%v err=%v", verdict, err)
	}
	if len(eg.targets) != 1 || eg.targets[0] != "example.com:443" {
		t.Fatalf("egress targets = %v", eg.targets)
	}
	if _, _, err := r2Reject().DialContext(context.Background(), "x.test:1"); !errors.Is(err, ErrRejected) {
		t.Fatalf("reject err = %v", err)
	}
	if _, _, err := New(ModeGlobal, nil, nil).DialContext(context.Background(), "x.test:1"); err == nil {
		t.Fatal("expected no-egress error")
	}
}

func r2Reject() *Router {
	return New(ModeRule, ParseRules([]string{"MATCH,REJECT"}), nil)
}

func TestDialDirectHitsRealSocket(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err == nil {
			c.Close()
		}
	}()
	r := New(ModeDirect, nil, nil)
	conn, verdict, err := r.DialContext(context.Background(), ln.Addr().String())
	if err != nil {
		t.Fatalf("direct dial: %v", err)
	}
	if verdict != VerdictDirect {
		t.Fatalf("verdict = %v", verdict)
	}
	conn.Close()
}
