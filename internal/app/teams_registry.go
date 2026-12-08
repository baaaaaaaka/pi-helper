package app

import (
	"context"
	"path/filepath"
	"time"

	chteams "github.com/baaaaaaaka/pi-helper/internal/channel/teams"
	"github.com/baaaaaaaka/pi-helper/internal/core/delegate"
	"github.com/baaaaaaaka/pi-helper/internal/core/delegate/machineregistry"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
)

func (r teamsRuntime) configureRegistry(ctx context.Context, cfg *engine.Config, ch *chteams.Adapter) error {
	if !r.cfg.Registry {
		return nil
	}
	const registryStartLimit = 30 * time.Second
	ctx, cancel := context.WithTimeout(ctx, registryStartLimit)
	defer cancel()
	profile := chteams.AuthProfile()
	if profile == "default" {
		profile = ""
	}
	graph := delegate.NewGraph(ch, chteams.HTMLPart, registryMeeting)
	id, protocol, registry, err := delegate.Configure(ctx, cfg.Store, delegate.RegistryConfig{
		Channel: graph, TenantID: r.cfg.Full.TenantID, Label: r.cfg.Machine, Host: r.self.Host,
		Profile: profile, Version: r.version, CachePath: filepath.Join(r.cache, "registry", r.cfg.Domain+".sqlite"),
		Interval: cfg.Timing.Registry, Now: r.now,
	}, delegate.MachineIdentity{Host: r.self.Host})
	if err != nil {
		return err
	}
	cfg.Registry, cfg.InboxKey = true, id.InboxKey
	cfg.Registrar = teamsRegistrar{registry}
	cfg.Delegations = teamsDelegations{protocol}
	return nil
}

func registryMeeting(m chteams.Meeting) machineregistry.OnlineMeeting {
	return machineregistry.OnlineMeeting{
		ID: m.ID, ChatThreadID: m.ChatID, Subject: m.Subject, JoinWebURL: m.JoinURL,
		StartDateTime: m.Start.Format(time.RFC3339Nano), EndDateTime: m.End.Format(time.RFC3339Nano),
	}
}

type teamsRegistrar struct{ *delegate.Registry }

func (r teamsRegistrar) Publish(ctx context.Context, card engine.RegistryCard) error {
	return r.Registry.Publish(ctx, delegate.RegistryCard(card))
}

type teamsDelegations struct{ *delegate.Protocol }

func (p teamsDelegations) Decode(text string, now time.Time) (engine.DelegRecord, bool) {
	record, ok := p.Protocol.Decode(text, now)
	return engine.DelegRecord{
		ID: record.ID, Kind: record.Kind, Mine: record.Mine, Worker: record.Worker,
		Expired: record.Expired, Thread: record.Thread,
	}, ok
}

func (p teamsDelegations) Result(request, worker string, ok bool, body string, now time.Time) (string, error) {
	outcome := delegate.ResultBlocked
	if ok {
		outcome = delegate.ResultComplete
	}
	return p.Protocol.Result(request, worker, outcome, body, now)
}
