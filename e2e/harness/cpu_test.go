package harness

import (
	"strings"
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

func TestGenerationCPUBudgets(t *testing.T) {
	s := Scenario{Opts: Options{CPUScale: 2, Invariants: Invariants{GenerationCPUBudgets: []time.Duration{time.Second, 2 * time.Second}}}}
	instances := []InstanceRecord{{Tag: "pih-1", CPU: 2 * time.Second}, {Tag: "pih-2", CPU: 3 * time.Second}}
	for _, tc := range []struct {
		name      string
		instances []InstanceRecord
		failure   string
	}{
		{name: "exact boundary", instances: instances},
		{name: "one generation over despite spare aggregate CPU", instances: []InstanceRecord{
			{Tag: "pih-1", CPU: 2*time.Second + time.Nanosecond}, instances[1],
		}, failure: "pih-1 used"},
		{name: "unexpected extra generation", instances: append(instances, InstanceRecord{Tag: "pih-3"}), failure: "got 3 helper generations"},
		{name: "missing generation", instances: instances[:1], failure: "got 1 helper generations"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := &invResults{fail: map[string][]string{}}
			s.checkCPU(res, tc.instances)
			got := strings.Join(res.fail[InvCPUBudget], "\n")
			if tc.failure == "" && got != "" || tc.failure != "" && !strings.Contains(got, tc.failure) {
				t.Fatalf("failures = %q, want %q", got, tc.failure)
			}
		})
	}
}

func BenchmarkCheckCPU(b *testing.B) {
	for _, tc := range []struct {
		name       string
		invariants Invariants
	}{
		{name: "scenario"},
		{name: "generations", invariants: Invariants{GenerationCPUBudgets: []time.Duration{3 * time.Second, 3 * time.Second}}},
	} {
		b.Run(tc.name, func(b *testing.B) {
			s := Scenario{Opts: Options{CPUScale: 1.5, Invariants: tc.invariants}}
			res := &invResults{fail: map[string][]string{}}
			instances := []InstanceRecord{{CPU: 3 * time.Second}, {CPU: 2 * time.Second}}
			for b.Loop() {
				s.checkCPU(res, instances)
			}
		})
	}
}
