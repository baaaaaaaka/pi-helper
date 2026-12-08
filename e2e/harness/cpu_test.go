package harness

import (
	"testing"
	"time"
)

func TestCPUBudgetInReferenceSeconds(t *testing.T) {
	for _, tc := range []struct {
		name   string
		scale  float64
		budget time.Duration
		cpu    time.Duration
		fail   bool
	}{
		{name: "reference", scale: 1, cpu: 5 * time.Second},
		{name: "reference over", scale: 1, cpu: 5*time.Second + time.Nanosecond, fail: true},
		{name: "slower", scale: 1.5, cpu: 7500 * time.Millisecond},
		{name: "slower over", scale: 1.5, cpu: 7500*time.Millisecond + time.Nanosecond, fail: true},
		{name: "custom budget", scale: 2, budget: 3 * time.Second, cpu: 6 * time.Second},
		{name: "custom over", scale: 2, budget: 3 * time.Second, cpu: 6*time.Second + time.Nanosecond, fail: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := Scenario{Opts: Options{CPUScale: tc.scale, Invariants: Invariants{CPUBudget: tc.budget}}}
			res := &invResults{fail: map[string][]string{}}
			instances := []InstanceRecord{{CPU: time.Second}, {CPU: tc.cpu - time.Second}}
			if got := s.checkCPU(res, instances); got != tc.cpu {
				t.Errorf("raw CPU = %v, want %v", got, tc.cpu)
			}
			if got := res.fail[InvCPUBudget]; (len(got) > 0) != tc.fail {
				t.Errorf("failures = %v, want failure %t", got, tc.fail)
			}
		})
	}
}

func BenchmarkCheckCPU(b *testing.B) {
	s := Scenario{Opts: Options{CPUScale: 1.5}}
	res := &invResults{fail: map[string][]string{}}
	instances := []InstanceRecord{{CPU: 3 * time.Second}, {CPU: 2 * time.Second}}
	for b.Loop() {
		s.checkCPU(res, instances)
	}
}
