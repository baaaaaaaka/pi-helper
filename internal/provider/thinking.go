package provider

import (
	"fmt"
	"slices"
)

type Level string

const (
	Off     Level = "off"
	Minimal Level = "minimal"
	Low     Level = "low"
	Medium  Level = "medium"
	High    Level = "high"
	XHigh   Level = "xhigh"
	Max     Level = "max"
)

func levelOrder() []Level { return []Level{Off, Minimal, Low, Medium, High, XHigh, Max} }

func (l Level) valid() bool { return slices.Contains(levelOrder(), l) }

// AvailableLevels follows Pi's map and filters server rejections for this package version.
func AvailableLevels(model Model, rejected []Level) []Level {
	var out []Level
	for _, level := range levelOrder() {
		if levelAllowed(model, level) && !slices.Contains(rejected, level) {
			out = append(out, level)
		}
	}
	return out
}

func levelAllowed(model Model, level Level) bool {
	if !model.Reasoning {
		return level == Off
	}
	mapped, exists := model.ThinkingLevelMap[level]
	if exists {
		return mapped != nil
	}
	return level != XHigh && level != Max
}

func CheckLevel(requested Level, available []Level) error {
	if !slices.Contains(available, requested) {
		return fmt.Errorf("thinking level %q is unsupported (available: %v)", requested, available)
	}
	return nil
}

// NearestLevel chooses the shorter distance, preferring the higher level on a tie.
func NearestLevel(requested Level, available []Level) (Level, error) {
	order := levelOrder()
	index := slices.Index(order, requested)
	if index < 0 || len(available) == 0 {
		return "", fmt.Errorf("cannot resolve thinking level %q (available: %v)", requested, available)
	}
	for distance := 0; distance < len(order); distance++ {
		if upper := index + distance; upper < len(order) && slices.Contains(available, order[upper]) {
			return order[upper], nil
		}
		if lower := index - distance; lower >= 0 && slices.Contains(available, order[lower]) {
			return order[lower], nil
		}
	}
	return "", fmt.Errorf("no valid thinking level in %v", available)
}

// LevelLedger is implemented by the owner transaction in core/store.
type LevelLedger interface {
	UnsupportedLevel(model, version, level string) (bool, error)
	RecordUnsupportedLevel(model, version, level string) error
}

func SupportedLevels(ledger LevelLedger, provider, version string, model Model) ([]Level, error) {
	candidates := AvailableLevels(model, nil)
	available := candidates[:0]
	for _, level := range candidates {
		rejected, err := ledger.UnsupportedLevel(provider+"/"+model.ID, version, string(level))
		if err != nil {
			return nil, err
		}
		if !rejected {
			available = append(available, level)
		}
	}
	return available, nil
}

func RecordUnsupported(ledger LevelLedger, provider, version, model string, level Level) error {
	if !level.valid() {
		return fmt.Errorf("invalid thinking level %q", level)
	}
	return ledger.RecordUnsupportedLevel(provider+"/"+model, version, string(level))
}
