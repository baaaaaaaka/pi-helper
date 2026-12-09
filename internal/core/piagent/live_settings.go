package piagent

import (
	"context"
	"errors"
	"strings"
)

func (a *Adapter) ApplyLiveSettings(ctx context.Context, thread, model, effort string) (bool, error) {
	id, err := ParseThreadID(thread)
	if err != nil {
		return false, err
	}
	id, err = a.resolveSession(id)
	if err != nil {
		return false, err
	}
	remote, path, err := a.remoteRoute(id)
	if err != nil {
		return false, err
	}
	if remote != "" {
		return true, a.applyRemoteSettings(ctx, id, remote, path, model, effort)
	}
	ctx, cancel := context.WithTimeout(ctx, hostStatusTimeout)
	defer cancel()
	host, found, err := a.cfg.Hosts.Find(ctx, id)
	if !found || err != nil {
		return false, err
	}
	defer host.Release()
	w, t, err := dial(ctx, host.Endpoint())
	if err != nil {
		return false, err
	}
	defer w.close()
	if t.session() != id {
		return false, errors.New("Pi host session changed before setting the model")
	}
	return true, verifyLiveSettings(w, t, model, effort)
}

func verifyLiveSettings(w *wire, t target, model, effort string) error {
	var reply struct{ Provider, Model, Thinking string }
	if model != "" {
		provider, name, ok := strings.Cut(model, "/")
		if !ok || provider == "" || name == "" {
			return errors.New("Pi model must use provider/model")
		}
		err := w.call(request{Type: "set_model", Target: &t, Provider: provider, Model: name}, &reply, nil)
		if err != nil {
			return err
		}
		if reply.Provider != provider || reply.Model != name {
			return errors.New("Pi did not confirm the selected model")
		}
	}
	if effort == "" || reply.Thinking == effort {
		return nil
	}
	reply.Thinking = ""
	if err := w.call(request{Type: "set_thinking", Target: &t, Level: effort}, &reply, nil); err != nil {
		return err
	}
	if reply.Thinking != effort {
		return errors.New("Pi did not confirm the selected thinking level")
	}
	return nil
}
