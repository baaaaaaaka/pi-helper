package localproxy

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
)

func (p *HTTPProxy) isSelfTarget(addr string) bool {
	return p.isSelfTargetContext(context.Background(), addr)
}

func (p *HTTPProxy) isSelfTargetContext(ctx context.Context, addr string) bool {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		return false
	}

	p.mu.Lock()
	listenAddr := p.addr
	listenHost := p.listenerHost
	p.mu.Unlock()
	if listenAddr == "" {
		return false
	}

	_, listenPort, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return false
	}
	targetHost, targetPort, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	if targetPort != listenPort {
		return false
	}
	if listenerOwnsTarget(listenHost, targetHost) {
		return true
	}
	if net.ParseIP(normalizeListenerHost(targetHost)) != nil || p.resolveHost == nil {
		return false
	}
	if ctx == nil {
		ctx = context.Background()
	}
	lookupCtx, cancel := context.WithTimeout(ctx, p.lookupTimeout)
	defer cancel()
	ips, err := p.resolveHost(lookupCtx, strings.TrimSuffix(targetHost, "."))
	if err != nil {
		return false
	}
	for _, ip := range ips {
		if ip != nil && listenerOwnsTarget(listenHost, ip.String()) {
			return true
		}
	}
	return false
}

func defaultHostResolver(ctx context.Context, host string) ([]net.IP, error) {
	addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	if err != nil {
		return nil, err
	}
	ips := make([]net.IP, 0, len(addrs))
	for _, addr := range addrs {
		ips = append(ips, addr.IP)
	}
	return ips, nil
}

func (p *HTTPProxy) nextProxyHeaders(ctx context.Context, incoming http.Header) (http.Header, error) {
	// GenerationRouter is the normal production dialer and does not implement
	// HeaderContextDialer. With no incoming chain metadata there is no
	// downstream hop to annotate, so keep the healthy single-proxy path
	// allocation-free. Incoming metadata is still parsed below so callers
	// cannot bypass hop-limit or cycle validation.
	if !p.forwardChainMeta && strings.TrimSpace(incoming.Get(ProxyHopHeader)) == "" && strings.TrimSpace(incoming.Get(ProxyChainHeader)) == "" {
		return nil, nil
	}
	hop := 0
	if raw := strings.TrimSpace(incoming.Get(ProxyHopHeader)); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 0 {
			return nil, fmt.Errorf("invalid %s header %q", ProxyHopHeader, raw)
		}
		hop = parsed
	}
	if hop >= p.maxProxyHops {
		return nil, fmt.Errorf("%w: hop=%d limit=%d", ErrProxyHopLimitExceeded, hop, p.maxProxyHops)
	}
	chain := splitProxyChain(incoming.Get(ProxyChainHeader))
	if p.proxyID != "" {
		for _, id := range chain {
			if id == p.proxyID {
				return nil, fmt.Errorf("%w: %s", ErrProxyChainLoop, p.proxyID)
			}
		}
		chain = append(chain, p.proxyID)
	}
	forward := make(http.Header)
	for key, values := range incoming {
		forward[key] = append([]string(nil), values...)
	}
	forward.Set(ProxyHopHeader, strconv.Itoa(hop+1))
	if len(chain) > 0 {
		forward.Set(ProxyChainHeader, strings.Join(chain, ","))
	} else {
		forward.Del(ProxyChainHeader)
	}
	return forward, nil
}

func splitProxyChain(raw string) []string {
	parts := strings.Split(raw, ",")
	chain := make([]string, 0, len(parts))
	for _, part := range parts {
		if id := strings.TrimSpace(part); id != "" {
			chain = append(chain, id)
		}
	}
	return chain
}

func proxyAdmissionStatus(err error) int {
	if errors.Is(err, ErrProxyHopLimitExceeded) || errors.Is(err, ErrProxyChainLoop) {
		return http.StatusLoopDetected
	}
	return http.StatusBadRequest
}

func normalizeListenerHost(host string) string {
	host = strings.TrimSpace(strings.Trim(host, "[]"))
	if host == "" {
		return ""
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.String()
	}
	return strings.TrimSuffix(strings.ToLower(host), ".")
}

func listenerOwnsTarget(listenerHost, targetHost string) bool {
	listenerHost = normalizeListenerHost(listenerHost)
	targetHost = normalizeListenerHost(targetHost)
	if listenerHost == "" || targetHost == "" {
		return false
	}
	if targetHost == "localhost" {
		return listenerHost == "localhost" || isLoopbackHost(listenerHost) || isWildcardHost(listenerHost)
	}
	listenerIP := net.ParseIP(listenerHost)
	targetIP := net.ParseIP(targetHost)
	if listenerIP != nil && targetIP != nil {
		if listenerIP.IsUnspecified() {
			// A wildcard listener owns all local addresses, but do not treat a
			// same-port public destination as a self-loop without a resolver
			// proving that it maps to this host.
			if listenerIP.To4() != nil {
				return targetIP.To4() != nil && targetIP.IsLoopback()
			}
			return targetIP.To4() == nil && targetIP.IsLoopback()
		}
		return listenerIP.Equal(targetIP)
	}
	return listenerHost == targetHost
}

func isWildcardHost(host string) bool {
	host = normalizeListenerHost(host)
	return host == "0.0.0.0" || host == "::"
}

func isLoopbackHost(host string) bool {
	host = strings.TrimSpace(strings.Trim(host, "[]"))
	host = strings.TrimSuffix(host, ".")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
