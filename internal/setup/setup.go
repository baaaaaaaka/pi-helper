// Package setup implements the foreground first-run dialogue.
package setup

import (
	"context"
	"errors"
	"slices"
	"strings"
)

const maxChoices = 20_000

var ErrDeclined = errors.New("provider package approval declined")

type LoginProvider struct {
	ID, Name string
	APIKey   bool
}

type Model struct {
	Provider, ID           string
	Levels                 []string
	Preferred              string
	Recommended, Suggested bool
}

type Inventory struct {
	Providers    []LoginProvider
	Models       []Model
	DefaultModel bool
}

type Flow struct {
	SelectProxy       func(context.Context) error
	PreparePi         func(context.Context) error
	Inspect           func(context.Context) (Inventory, error)
	Login             func(context.Context, LoginProvider) error
	AddProvider       func(context.Context, string) error
	SaveDefault       func(context.Context, Model, string) error
	RecommendedConfig func(context.Context, Terminal) error
}

func (f Flow) Run(ctx context.Context, t Terminal) error {
	if err := t.retry(ctx, "Proxy selection", "Check the SSH settings or choose direct mode.", f.SelectProxy); err != nil {
		return err
	}
	if err := t.retry(ctx, "Pi installation", "Check the network route and write access to the Pi installation directory.", f.PreparePi); err != nil {
		return err
	}
	inv, err := f.inspect(ctx, t)
	if err != nil {
		return err
	}
	if len(inv.Models) == 0 {
		inv, err = f.configureCredentials(ctx, t, inv.Providers)
		if err != nil {
			return err
		}
	}
	if err := f.setDefault(ctx, t, inv); err != nil {
		return err
	}
	if f.RecommendedConfig != nil {
		return t.retry(ctx, "Recommended configuration", "Check the package source and configuration directory.", func(ctx context.Context) error {
			return f.RecommendedConfig(ctx, t)
		})
	}
	return nil
}

func (f Flow) configureCredentials(ctx context.Context, t Terminal, providers []LoginProvider) (Inventory, error) {
	noModels := errors.New("Pi has no usable models after credential setup")
	for range maxStepAttempts {
		err := t.retry(ctx, "Pi credentials", "Check the credentials and proxy, or choose a different provider.", func(ctx context.Context) error {
			return f.credentials(ctx, t, providers)
		})
		if err != nil {
			return Inventory{}, err
		}
		inv, err := f.inspect(ctx, t)
		if err != nil || len(inv.Models) > 0 {
			return inv, err
		}
		if err := t.Print("%v. Choose a different provider or check your credentials.\n", noModels); err != nil {
			return inv, errors.Join(noModels, err)
		}
		yes, err := t.YesNo("Configure credentials again?", "y")
		if !yes || err != nil {
			return inv, errors.Join(noModels, err)
		}
	}
	return Inventory{}, noModels
}

func (f Flow) inspect(ctx context.Context, t Terminal) (Inventory, error) {
	var inv Inventory
	err := t.retry(ctx, "Pi model check", "Check the Pi settings and the selected network route.", func(ctx context.Context) error {
		var err error
		inv, err = f.Inspect(ctx)
		return err
	})
	return inv, err
}

func (f Flow) credentials(ctx context.Context, t Terminal, providers []LoginProvider) error {
	choice := 2
	if len(providers) > 0 {
		if err := t.Print("Pi credentials\n  1) pi auth login\n  2) pih provider add\n"); err != nil {
			return err
		}
		var err error
		choice, err = t.Number("Choose how to configure Pi credentials", 1, 1, 2)
		if err != nil {
			return err
		}
	}
	if choice == 1 {
		return f.login(ctx, t, providers)
	}
	return f.addProvider(ctx, t)
}

func (f Flow) login(ctx context.Context, t Terminal, providers []LoginProvider) error {
	if len(providers) > maxChoices {
		return errors.New("too many Pi providers")
	}
	if err := t.Print("Pi providers\n"); err != nil {
		return err
	}
	for i, p := range providers {
		if err := t.Print("  %d) %s (%s)\n", i+1, p.Name, p.ID); err != nil {
			return err
		}
	}
	n, err := t.Number("Choose a provider", 1, 1, len(providers))
	if err != nil {
		return err
	}
	return f.Login(ctx, providers[n-1])
}

// TeamsDefault is the final step of Teams setup. A skipped selection stays unset.
func (f Flow) TeamsDefault(ctx context.Context, t Terminal) error {
	inv, err := f.inspect(ctx, t)
	if err != nil {
		return err
	}
	return f.setDefault(ctx, t, inv)
}

func (f Flow) setDefault(ctx context.Context, t Terminal, inv Inventory) error {
	return t.retry(ctx, "Default Pi model", "Check that Pi can write its settings, then select a model and reasoning effort.", func(ctx context.Context) error {
		return f.chooseDefault(ctx, t, inv)
	})
}

func (f Flow) chooseDefault(ctx context.Context, t Terminal, inv Inventory) error {
	if inv.DefaultModel {
		return nil
	}
	if len(inv.Models) == 0 {
		return errors.New("Pi has no usable models. Run `pih setup` to configure credentials")
	}
	if len(inv.Models) > maxChoices {
		return errors.New("too many Pi models")
	}
	initial, err := modelMenu(t, inv.Models)
	if err != nil {
		return err
	}
	n, err := t.Number("Choose a default model", initial, 0, len(inv.Models))
	if err != nil || n == 0 {
		return err
	}
	m := inv.Models[n-1]
	level, err := thinkingLevel(t, m)
	if err != nil {
		return err
	}
	return f.SaveDefault(ctx, m, level)
}

func modelMenu(t Terminal, models []Model) (int, error) {
	if err := t.Print("Available Pi models\n  0) Skip\n"); err != nil {
		return 0, err
	}
	var choice, suggested int
	for i, m := range models {
		hint := ""
		if m.Recommended {
			hint = " (recommended)"
			if choice == 0 {
				choice = i + 1
			}
		}
		if suggested == 0 && m.Suggested {
			suggested = i + 1
		}
		if err := t.Print("  %d) %s/%s%s\n", i+1, m.Provider, m.ID, hint); err != nil {
			return 0, err
		}
	}
	if suggested != 0 {
		return suggested, nil
	}
	return max(choice, 1), nil
}

func thinkingLevel(t Terminal, m Model) (string, error) {
	if len(m.Levels) == 0 {
		return "", errors.New("Pi returned no thinking levels for this model")
	}
	initial := m.Preferred
	if !slices.Contains(m.Levels, initial) {
		initial = m.Levels[0]
	}
	if err := t.Print("Reasoning effort: %s\n", strings.Join(m.Levels, ", ")); err != nil {
		return "", err
	}
	for range maxAnswers {
		level, err := t.Ask("Choose a reasoning effort", initial)
		if err != nil || slices.Contains(m.Levels, level) {
			return level, err
		}
		if err := t.Print("Choose one of %s.\n", strings.Join(m.Levels, ", ")); err != nil {
			return "", err
		}
	}
	return "", errors.New("too many invalid answers for reasoning effort")
}
