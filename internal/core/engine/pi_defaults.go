package engine

import (
	"errors"

	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

func (e *Engine) commandDefaults() (d globalDefaults, err error) {
	if f := e.cfg.Defaults; f != nil {
		d.Model, d.Effort, err = f.ReadDefaults()
		return d, err
	}
	err = e.st.Read(func(tx *store.Tx) error {
		d, err = e.readGlobalDefaults(tx)
		return err
	})
	return d, err
}

func (e *Engine) saveDefaults(j cmdJob, previous, selected globalDefaults, text string) {
	if f := e.cfg.Defaults; f != nil && previous != selected {
		err := e.pinPiDefaults(previous)
		if err == nil {
			err = f.WriteDefaults(selected.Model, selected.Effort)
		}
		if err != nil {
			e.reply(j, "Could not save the global defaults: "+userError(err.Error()), nil)
			return
		}
	}
	e.reply(j, text, func(tx *store.Tx) error { return e.writeGlobalDefaults(tx, selected) })
}

// Existing bindings with inherited choices must keep the previous default
// when the native Pi settings change. Save them before publishing the file.
func (e *Engine) pinPiDefaults(previous globalDefaults) error {
	if previous == (globalDefaults{}) {
		return nil
	}
	const maxDefaultBindings = 100_000
	return e.update(func(tx *store.Tx) error {
		threads, err := tx.InheritedModelBindings(modelSrcGlobalDefault, effortSrcGlobalDefault, maxDefaultBindings+1)
		if err != nil {
			return err
		}
		if len(threads) > maxDefaultBindings {
			return errors.New("too many Teams bindings to preserve their current model defaults")
		}
		for _, th := range threads {
			if err := pinThreadDefaults(tx, th, previous); err != nil {
				return err
			}
		}
		return nil
	})
}

func pinThreadDefaults(tx *store.Tx, th store.Thread, previous globalDefaults) error {
	original := th
	if th.Model == "" && th.ModelSource == modelSrcGlobalDefault {
		th.Model = previous.Model
	}
	if th.Effort == "" && previous.Effort != "" {
		th.Effort, th.EffortSource = previous.Effort, effortSrcGlobalDefault
	}
	if th.Model == original.Model && th.Effort == original.Effort {
		return nil
	}
	return tx.Bind(th)
}
