package provider

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/idna"
)

var ErrOrigin = errors.New("provider origin is not approved")

// Origin returns the HTTP origin used by Fetch and rejects ambiguous URL forms.
func Origin(addr string) (string, error) {
	u, err := url.Parse(addr)
	if err != nil || invalidProviderURL(u, addr) {
		return "", errors.New("invalid provider URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New("provider URL requires HTTP or HTTPS")
	}
	host, err := canonicalHost(u.Hostname())
	if err != nil {
		return "", err
	}
	authority, err := authorityOf(u, host)
	if err != nil {
		return "", err
	}
	return u.Scheme + "://" + authority, nil
}

func invalidProviderURL(u *url.URL, raw string) bool {
	return u.Opaque != "" || u.User != nil || u.Fragment != "" || strings.ContainsAny(raw, "\\ \t\r\n")
}

func authorityOf(u *url.URL, host string) (string, error) {
	port := u.Port()
	if port == "" || port == "80" && u.Scheme == "http" || port == "443" && u.Scheme == "https" {
		return host, nil
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 || strconv.FormatUint(n, 10) != port {
		return "", errors.New("invalid provider URL port")
	}
	return net.JoinHostPort(strings.Trim(host, "[]"), port), nil
}

func canonicalHost(host string) (string, error) {
	if ip, err := netip.ParseAddr(host); err == nil && ip.Zone() == "" {
		if ip.Is6() {
			return "[" + ip.String() + "]", nil
		}
		return ip.String(), nil
	}
	ascii, err := idna.Lookup.ToASCII(host)
	if err != nil || ascii == "" || strings.ContainsAny(ascii, ":%") {
		return "", errors.New("invalid provider hostname")
	}
	ascii = strings.ToLower(ascii)
	last := strings.TrimSuffix(ascii, ".")
	last = last[strings.LastIndex(last, ".")+1:]
	if _, err := strconv.ParseUint(last, 10, 64); err == nil || strings.HasPrefix(last, "0x") {
		return "", errors.New("ambiguous numeric hostname")
	}
	return ascii, nil
}

func checkOrigin(addr string, approved []string) error {
	origin, err := Origin(addr)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrOrigin, err)
	}
	if !slices.Contains(approved, origin) {
		return fmt.Errorf("%w: %s", ErrOrigin, origin)
	}
	return nil
}
