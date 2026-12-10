package harness

import (
	"fmt"
	"time"
)

func (iv Invariants) validateCPUBudget() error {
	if len(iv.GenerationCPUBudgets) != 0 && iv.CPUBudget != 0 {
		return fmt.Errorf("invariants: declare either a scenario CPU budget or generation CPU budgets")
	}
	if len(iv.GenerationCPUBudgets) > maxProcessInstances {
		return fmt.Errorf("invariants: too many generation CPU budgets")
	}
	for _, budget := range iv.GenerationCPUBudgets {
		if budget <= 0 {
			return fmt.Errorf("invariants: every generation CPU budget must be positive")
		}
	}
	return nil
}

func (s *Scenario) checkCPU(res *invResults, instances []InstanceRecord) time.Duration {
	// 4. CPU budget.
	var cpu time.Duration
	for _, in := range instances {
		cpu += in.CPU
	}
	if budgets := s.Opts.Invariants.GenerationCPUBudgets; len(budgets) != 0 {
		s.checkGenerationCPU(res, instances, budgets)
		return cpu
	}
	budget := s.Opts.Invariants.CPUBudget
	if budget <= 0 {
		budget = DefaultCPUBudget
	}
	s.checkReferenceCPU(res, "helpers", cpu, budget)
	return cpu
}

func (s *Scenario) checkGenerationCPU(res *invResults, instances []InstanceRecord, budgets []time.Duration) {
	if len(instances) != len(budgets) {
		res.add(InvCPUBudget, "got %d helper generations, budget declares %d", len(instances), len(budgets))
	}
	for i, in := range instances[:min(len(instances), len(budgets))] {
		s.checkReferenceCPU(res, in.Tag, in.CPU, budgets[i])
	}
}

func (s *Scenario) checkReferenceCPU(res *invResults, name string, cpu, budget time.Duration) {
	scale := s.Opts.CPUScale
	if cpu.Seconds() > budget.Seconds()*scale {
		res.add(InvCPUBudget, "%s used %.3fs CPU (scale %.6f, %.3fs reference CPU, budget %v reference CPU)",
			name, cpu.Seconds(), scale, cpu.Seconds()/scale, budget)
	}
}
