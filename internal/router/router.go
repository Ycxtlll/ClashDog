// Package router decides, per outbound connection, whether to dial directly,
// through the subscription egress node, or to refuse it.
//
// The decision follows the proxyd mode (direct / rule / global). In rule mode a
// Clash-style rule list is matched against the target host: the classic rule
// types DOMAIN, DOMAIN-SUFFIX, DOMAIN-KEYWORD, IP-CIDR, IP-CIDR6 and MATCH are
// supported; rule-set / geo / logic rules are skipped, and unmatched targets
// fall back to the egress node.
package router

import (
	"context"
	"errors"
	"net"
	"strings"
	"time"

	"clashdog/internal/tunnel"
)

// Mode is the proxyd operating mode.
type Mode int

const (
	// ModeDirect sends every connection straight to the internet.
	ModeDirect Mode = iota
	// ModeRule matches the subscription rule list.
	ModeRule
	// ModeGlobal sends every connection through the egress node.
	ModeGlobal
)

// ParseMode converts a config string ("direct", "rule", "global"; empty or
// unknown → global).
func ParseMode(s string) Mode {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "direct":
		return ModeDirect
	case "rule", "rules":
		return ModeRule
	default:
		return ModeGlobal
	}
}

func (m Mode) String() string {
	switch m {
	case ModeDirect:
		return "直连"
	case ModeRule:
		return "规则"
	default:
		return "全局"
	}
}

// Token is the canonical config spelling of the mode.
func (m Mode) Token() string {
	switch m {
	case ModeDirect:
		return "direct"
	case ModeRule:
		return "rule"
	default:
		return "global"
	}
}

// Verdict is how one connection was routed.
type Verdict int

const (
	VerdictDirect Verdict = iota
	VerdictProxy
	VerdictReject
)

func (v Verdict) String() string {
	switch v {
	case VerdictDirect:
		return "直连"
	case VerdictReject:
		return "拒绝"
	default:
		return "代理"
	}
}

// ErrRejected is returned for targets a REJECT rule matched.
var ErrRejected = errors.New("router: rejected by rule")

// Rule is one parsed Clash rule line.
type Rule struct {
	Type    string // DOMAIN, DOMAIN-SUFFIX, DOMAIN-KEYWORD, IP-CIDR, IP-CIDR6, MATCH
	Payload string
	Verdict Verdict
}

// ParseRules parses Clash rule lines. Lines with unknown types or malformed
// payloads are skipped rather than failing the whole list.
func ParseRules(lines []string) []Rule {
	out := make([]Rule, 0, len(lines))
	for _, line := range lines {
		parts := strings.Split(line, ",")
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
		if len(parts) < 2 {
			continue
		}
		typ := strings.ToUpper(parts[0])
		var payload, policy string
		if typ == "MATCH" {
			payload, policy = "*", parts[1]
		} else {
			if len(parts) < 3 {
				continue
			}
			payload, policy = parts[1], parts[2]
		}
		switch typ {
		case "DOMAIN", "DOMAIN-SUFFIX", "DOMAIN-KEYWORD", "IP-CIDR", "IP-CIDR6", "MATCH":
		default:
			continue // RULE-SET / GEOIP / GEOSITE / logic rules: skip
		}
		if payload == "" {
			continue
		}
		out = append(out, Rule{Type: typ, Payload: payload, Verdict: policyVerdict(policy)})
	}
	return out
}

func policyVerdict(policy string) Verdict {
	up := strings.ToUpper(policy)
	switch {
	case strings.Contains(up, "DIRECT") || strings.Contains(policy, "直连"):
		return VerdictDirect
	case strings.Contains(up, "REJECT") || strings.Contains(policy, "拒绝") ||
		strings.Contains(policy, "拦截") || strings.Contains(policy, "广告"):
		return VerdictReject
	default: // PROXY, GLOBAL, group or node names
		return VerdictProxy
	}
}

// Router routes connections according to mode + rules.
type Router struct {
	Mode   Mode
	Rules  []Rule
	Egress tunnel.Dialer // nil in pure-direct setups
}

// New builds a router.
func New(mode Mode, rules []Rule, egress tunnel.Dialer) *Router {
	return &Router{Mode: mode, Rules: rules, Egress: egress}
}

var directDialer = &net.Dialer{Timeout: 10 * time.Second}

// Decide returns the verdict for target without dialing.
func (r *Router) Decide(target string) Verdict {
	if r.Mode == ModeDirect {
		return VerdictDirect
	}
	if r.Mode == ModeGlobal {
		return VerdictProxy
	}
	host := hostOf(target)
	for _, rule := range r.Rules {
		if ruleMatches(rule, host) {
			return rule.Verdict
		}
	}
	return VerdictProxy
}

// DialContext dials target according to the router's decision.
func (r *Router) DialContext(ctx context.Context, target string) (net.Conn, Verdict, error) {
	verdict := r.Decide(target)
	switch verdict {
	case VerdictReject:
		return nil, verdict, ErrRejected
	case VerdictDirect:
		c, err := directDialer.DialContext(ctx, "tcp", target)
		return c, verdict, err
	default:
		if r.Egress == nil {
			return nil, verdict, errors.New("router: no egress node available")
		}
		c, err := r.Egress.DialContext(ctx, target)
		return c, verdict, err
	}
}

func hostOf(target string) string {
	if host, _, err := net.SplitHostPort(target); err == nil {
		return host
	}
	return target
}

func ruleMatches(rule Rule, host string) bool {
	h := strings.ToLower(host)
	switch rule.Type {
	case "MATCH":
		return true
	case "DOMAIN":
		return h == strings.ToLower(rule.Payload)
	case "DOMAIN-SUFFIX":
		suf := strings.ToLower(strings.TrimPrefix(rule.Payload, "."))
		return h == suf || strings.HasSuffix(h, "."+suf)
	case "DOMAIN-KEYWORD":
		return strings.Contains(h, strings.ToLower(rule.Payload))
	case "IP-CIDR", "IP-CIDR6":
		ip := net.ParseIP(host)
		if ip == nil {
			return false // only literal IPs; we never resolve names for rules
		}
		cidr := rule.Payload
		if !strings.Contains(cidr, "/") {
			if ip.To4() != nil {
				cidr += "/32"
			} else {
				cidr += "/128"
			}
		}
		_, ipnet, err := net.ParseCIDR(cidr)
		return err == nil && ipnet.Contains(ip)
	}
	return false
}
