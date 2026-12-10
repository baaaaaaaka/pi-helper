package harness

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/testseam"
)

// EnvSeam is pih's single test seam: one
// environment variable that sends pih's Microsoft traffic to the fake
// Graph, tags it with the instance, compresses the timing and may give the
// helper another host name. The suite reaches pih through nothing else
// that a user could not also use.
const EnvSeam = testseam.Env

// Seam is what a scenario may set through the seam besides the endpoint
// and the instance tag, which the harness always sets.
type Seam struct {
	// ProductionTiming runs pih with its production timing (cost
	// scenarios); otherwise the fast profile with the scenario interval.
	ProductionTiming bool
	// Knobs shorten named user-visible waits, e.g. "SilenceHint": "3s".
	// The names are the seam's (see internal/testseam).
	Knobs map[string]string
	// Hostname makes the helper believe it runs on this host (two helpers
	// sharing one home act as two hosts).
	Hostname string
	// ManualSilenceClock uses the scenario clock file for turn silence timing.
	ManualSilenceClock bool
}

// With returns s with the fields of o that are set.
func (s Seam) With(o Seam) Seam {
	out := Seam{ProductionTiming: s.ProductionTiming || o.ProductionTiming, Hostname: s.Hostname, Knobs: map[string]string{},
		ManualSilenceClock: s.ManualSilenceClock || o.ManualSilenceClock}
	for k, v := range s.Knobs {
		out.Knobs[k] = v
	}
	for k, v := range o.Knobs {
		out.Knobs[k] = v
	}
	if o.Hostname != "" {
		out.Hostname = o.Hostname
	}
	return out
}

// Value renders PIH_TEST_ONLY_SEAM for one instance.
func (s Seam) Value(endpoint, instance string, interval time.Duration) string {
	parts := []string{"endpoint=" + endpoint, "instance=" + instance}
	if s.ProductionTiming {
		parts = append(parts, "timing=production")
	} else {
		parts = append(parts, "timing=fast:"+interval.String())
	}
	if s.ManualSilenceClock {
		parts = append(parts, "clock=silence")
	}
	names := make([]string, 0, len(s.Knobs))
	for k := range s.Knobs {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		parts = append(parts, fmt.Sprintf("timing.%s=%s", k, s.Knobs[k]))
	}
	if s.Hostname != "" {
		parts = append(parts, "hostname="+s.Hostname)
	}
	return strings.Join(parts, ";")
}
