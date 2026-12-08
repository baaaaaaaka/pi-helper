package localproxy

import (
	"fmt"
	"net"
	"net/netip"
	"strings"
)

type HostMatch uint8

const (
	ExactHost HostMatch = iota + 1
	HostSuffix
)

type Route uint8

const (
	SSHRoute Route = iota
	DirectRoute
)

const (
	MaxHostRules      = 256
	maxDNSHostLength  = 253
	maxDNSLabelLength = 63
)

type HostRule struct {
	Host  string
	Match HostMatch
	Route Route
}

// HostRoutes is immutable. The zero value routes every target through SSH.
type HostRoutes struct {
	rules []HostRule
}

// CompileHostRules copies the rules in priority order. A suffix includes the
// base domain and its subdomains. Use ASCII or punycode for DNS names.
func CompileHostRules(rules []HostRule) (*HostRoutes, error) {
	if len(rules) > MaxHostRules {
		return nil, fmt.Errorf("at most %d host rules are allowed", MaxHostRules)
	}
	compiled := make([]HostRule, 0, len(rules))
	for i, rule := range rules {
		host, ip := canonicalRouteHost(rule.Host)
		switch {
		case rule.Route != SSHRoute && rule.Route != DirectRoute:
			return nil, fmt.Errorf("host rule %d: unknown route %d", i+1, rule.Route)
		case rule.Match != ExactHost && rule.Match != HostSuffix:
			return nil, fmt.Errorf("host rule %d: unknown match %d", i+1, rule.Match)
		case host == "", ip && rule.Match == HostSuffix:
			return nil, fmt.Errorf("host rule %d: invalid host %q", i+1, rule.Host)
		}
		rule.Host = host
		compiled = append(compiled, rule)
	}
	return &HostRoutes{rules: compiled}, nil
}

func canonicalRouteHost(host string) (normalized string, isIP bool) {
	if strings.Contains(host, ":") || mayBeIPv4(host) {
		if ip, err := netip.ParseAddr(host); err == nil {
			return ip.String(), true
		}
	}
	host = strings.TrimSuffix(host, ".")
	if !validDNSHost(host) {
		return "", false
	}
	return strings.ToLower(host), false
}

func mayBeIPv4(host string) bool {
	if len(host) == 0 || len(host) > len("255.255.255.255") {
		return false
	}
	last := host[len(host)-1]
	return last >= '0' && last <= '9'
}

func validDNSHost(host string) bool {
	if len(host) == 0 || len(host) > maxDNSHostLength {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if len(label) == 0 || len(label) > maxDNSLabelLength || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !validDNSLabelChar(c) {
				return false
			}
		}
	}
	return true
}

func validDNSLabelChar(c rune) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-'
}

func (r *HostRoutes) selectRoute(target string) Route {
	if r == nil || len(r.rules) == 0 {
		return SSHRoute
	}
	host, _, err := net.SplitHostPort(target)
	if err != nil {
		host = target
	}
	host, ip := canonicalRouteHost(host)
	if host == "" {
		return SSHRoute
	}
	for _, rule := range r.rules {
		if host == rule.Host || !ip && rule.Match == HostSuffix && matchesHostSuffix(host, rule.Host) {
			return rule.Route
		}
	}
	return SSHRoute
}

func matchesHostSuffix(host, suffix string) bool {
	prefix, matched := strings.CutSuffix(host, suffix)
	return matched && strings.HasSuffix(prefix, ".")
}
