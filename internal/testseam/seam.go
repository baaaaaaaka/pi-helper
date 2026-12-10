// Package testseam provides the opt-in loopback transport and timing overrides for Teams E2E.
package testseam

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	Env                  = "PIH_TEST_ONLY_SEAM"
	HeaderOriginalHost   = "X-Pih-Test-Original-Host"
	HeaderOriginalScheme = "X-Pih-Test-Original-Scheme"
	HeaderInstance       = "X-Pih-Test-Instance"
	SilenceClockFile     = ".pih-test-silence-clock"
	SilenceInputFile     = ".pih-test-silence-input"
	maxValueBytes        = 4096
)

var ErrInvalid = errors.New(Env + " is set but invalid; unset it outside E2E")

type Seam struct {
	endpoint     *url.URL
	instance     string
	hostname     string
	silenceClock bool
	fast         time.Duration
	overrides    map[string]time.Duration
}

// Load returns nil for an unset switch. Callers propagate errors before starting Teams.
func Load(lookup func(string) (string, bool)) (*Seam, error) {
	raw, ok := lookup(Env)
	if !ok {
		return nil, nil
	}
	return Parse(raw)
}

func Parse(raw string) (*Seam, error) {
	if len(raw) > maxValueBytes {
		return nil, fmt.Errorf("%w: value exceeds %d bytes", ErrInvalid, maxValueBytes)
	}
	s := &Seam{overrides: map[string]time.Duration{}}
	seen := map[string]bool{}
	for _, item := range strings.Split(raw, ";") {
		if strings.TrimSpace(item) == "" {
			continue
		}
		key, val, found := strings.Cut(item, "=")
		key, val = strings.TrimSpace(key), strings.TrimSpace(val)
		if !found || val == "" || seen[key] || strings.IndexFunc(val, invalidValueRune) >= 0 {
			return nil, fmt.Errorf("%w: invalid or repeated key %q", ErrInvalid, key)
		}
		seen[key] = true
		if err := s.set(key, val); err != nil {
			return nil, fmt.Errorf("%w: %s: %v", ErrInvalid, key, err)
		}
	}
	if s.endpoint == nil {
		return nil, fmt.Errorf("%w: endpoint is required", ErrInvalid)
	}
	return s, nil
}

func (s *Seam) set(key, value string) error {
	switch key {
	case "endpoint":
		u, err := parseEndpoint(value)
		s.endpoint = u
		return err
	case "instance":
		s.instance = value
	case "hostname":
		if !validHostname(value) {
			return errors.New("want a host name")
		}
		s.hostname = value
	case "clock":
		if value != "silence" {
			return errors.New("want silence")
		}
		s.silenceClock = true
	case "timing":
		if value == "production" {
			return nil
		}
		d, ok := strings.CutPrefix(value, "fast:")
		if !ok {
			return errors.New("want production or fast:<duration>")
		}
		var err error
		s.fast, err = positiveDuration(d)
		return err
	default:
		name, ok := strings.CutPrefix(key, "timing.")
		if !ok || !knownKnob(name) {
			return errors.New("unknown key or knob")
		}
		d, err := positiveDuration(value)
		s.overrides[name] = d
		return err
	}
	return nil
}

func invalidValueRune(r rune) bool { return r < 32 || r == 127 }

func validHostname(value string) bool {
	const maxHostnameBytes = 253
	if len(value) > maxHostnameBytes || strings.HasPrefix(value, ".") {
		return false
	}
	return strings.IndexFunc(value, func(r rune) bool {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '.', r == '_':
			return false
		default:
			return true
		}
	}) < 0
}

func parseEndpoint(value string) (*url.URL, error) {
	u, err := url.Parse(value)
	if err != nil {
		return nil, err
	}
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	host := u.Hostname()
	if u.Scheme != "http" || u.User != nil || (u.EscapedPath() != "" && u.EscapedPath() != "/") ||
		u.ForceQuery || u.RawQuery != "" || strings.Contains(value, "#") || err != nil || port == 0 {
		return nil, errors.New("want http://<loopback>:<port>")
	}
	if strings.EqualFold(host, "localhost") {
		// A name lookup must never change the destination.
		u.Host = net.JoinHostPort("127.0.0.1", u.Port())
	} else if !net.ParseIP(host).IsLoopback() {
		return nil, errors.New("want a loopback endpoint")
	}
	u.Path = ""
	return u, nil
}

func positiveDuration(raw string) (time.Duration, error) {
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return 0, errors.New("want a positive duration")
	}
	return d, nil
}

func knownKnob(name string) bool {
	switch name {
	case "SilenceHint", "SilenceRepeat", "SilenceCancelHint", "SilenceStuck",
		"NativeQuietHint", "Maintenance", "DuplicateFor", "Heartbeat", "CapacityRetry",
		"CapacityBackoff", "RetryStatus", "ParkAfter", "RefusalRecheck", "Takeover":
		return true
	}
	return false
}

// String returns the notice a Teams process can print when the seam is active.
func (s *Seam) String() string {
	return fmt.Sprintf("%s is set: Microsoft endpoints are served by %s (test only)", Env, s.endpoint)
}

func (s *Seam) Hostname() string                   { return s.hostname }
func (s *Seam) FastInterval() time.Duration        { return s.fast }
func (s *Seam) Override(name string) time.Duration { return s.overrides[name] }

// SilenceClock takes an atomic time sample from a fixture in the scenario home.
// The delivery signal orders initial Pi activity before the first clock advance.
func (s *Seam) SilenceClock(home string) (now func() (time.Time, error), delivered func() error) {
	if s == nil || !s.silenceClock {
		return nil, nil
	}
	path := filepath.Join(home, SilenceClockFile)
	return func() (time.Time, error) {
			info, err := os.Stat(path)
			if err != nil {
				return time.Time{}, err
			}
			return info.ModTime(), nil
		}, func() error {
			return os.WriteFile(filepath.Join(home, SilenceInputFile), nil, 0o600)
		}
}

func (s *Seam) AccountReadRate() float64 {
	if s.fast == 0 {
		return 0
	}
	return 4 * float64(time.Second) / float64(s.fast)
}

// Client copies the Teams client's settings. Proxy routing is disabled for the loopback destination.
func (s *Seam) Client(client *http.Client) *http.Client {
	out := *client
	inner := out.Transport
	if inner == nil {
		inner = http.DefaultTransport
	}
	if tr, ok := inner.(*http.Transport); ok {
		direct := tr.Clone()
		direct.Proxy = nil
		inner = direct
	}
	out.Transport = seamTransport{s, inner}
	return &out
}

type seamTransport struct {
	seam  *Seam
	inner http.RoundTripper
}

func (t seamTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	out := req.Clone(req.Context())
	out.URL.Scheme, out.URL.Host = t.seam.endpoint.Scheme, t.seam.endpoint.Host
	out.Host = t.seam.endpoint.Host
	out.Header.Set(HeaderOriginalHost, strings.ToLower(req.URL.Hostname()))
	out.Header.Set(HeaderOriginalScheme, req.URL.Scheme)
	out.Header.Del(HeaderInstance)
	if t.seam.instance != "" {
		out.Header.Set(HeaderInstance, t.seam.instance)
	}
	return t.inner.RoundTrip(out)
}
