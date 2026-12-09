package piagent

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
	"github.com/baaaaaaaka/pi-helper/internal/core/engine"
	"github.com/baaaaaaaka/pi-helper/internal/core/exchange"
)

func remoteSteerKey(key string) string { return "steer:" + key }

func (r *attempt) steerRemote(ctx context.Context, turn engine.TurnRequest, expected string) error {
	remote := r.remote.config
	turn.TurnKey = remoteSteerKey(turn.TurnKey)
	req, err := remote.request(turn, r.remote.request.Host, r.remote.request.SessionPath, r.target.ID)
	if err != nil {
		return &engine.InputRejected{Reason: err.Error()}
	}
	req.Operation, req.TargetInput = exchange.HostSteer, expected
	return remote.sendControl(ctx, req)
}

func (a *Adapter) applyRemoteSettings(ctx context.Context, id session.SessionID, host, path, model, effort string) error {
	ctx, cancel := context.WithTimeout(ctx, remoteHandoffMax)
	defer cancel()
	remote := a.cfg.Remote
	requestID := remote.RequestID
	if requestID == nil {
		requestID = rand.Text
	}
	return remote.sendControl(ctx, exchange.HostRequest{
		ID: "settings:" + requestID(), Host: host, SessionID: id.HeaderID, SessionPath: path,
		Operation: exchange.HostSettings, Model: model, Effort: effort,
	})
}

func (r *Remote) sendControl(ctx context.Context, req exchange.HostRequest) error {
	if err := r.Fence(); err != nil {
		return err
	}
	if err := r.Mailbox.EnsureHost(req); err != nil {
		return err
	}
	tick := time.NewTicker(remotePoll)
	defer tick.Stop()
	for ctx.Err() == nil {
		receipt, found, err := r.Mailbox.HostResult(req.ID)
		if err != nil {
			return err
		}
		if found {
			if done, err := controlReceipt(req.Operation, receipt); done {
				return err
			}
		}
		select {
		case <-ctx.Done():
		case <-tick.C:
		}
	}
	if err := r.Fence(); err != nil {
		return errors.Join(ctx.Err(), err)
	}
	_, err := r.Mailbox.WithdrawHost(req.Host, req.ID)
	return errors.Join(ctx.Err(), err)
}

func controlReceipt(operation exchange.HostOperation, receipt exchange.HostReceipt) (bool, error) {
	if receipt.State == exchange.HandoffUnknown {
		return true, errors.New("remote Pi operation did not produce a receipt")
	}
	if operation == exchange.HostSteer {
		switch {
		case receipt.Error == remoteSteerExpired || receipt.Error == remoteNoHost,
			receipt.Disposition == exchange.HostSteerExpired || receipt.Disposition == exchange.HostWrongTarget:
			return true, engine.ErrSteerExpired
		case receipt.Disposition == exchange.HostDelivered:
			return true, nil
		case receipt.Disposition == exchange.HostFailed:
			return true, errors.New("remote Pi could not confirm steering delivery")
		case receipt.Error == "":
			return false, nil
		}
	}
	if receipt.Error != "" {
		return true, errors.New(receipt.Error)
	}
	return true, nil
}
