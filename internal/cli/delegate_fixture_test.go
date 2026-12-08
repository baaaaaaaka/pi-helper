package cli

import (
	"context"

	"github.com/baaaaaaaka/pi-helper/internal/core/delegate/delegation"
)

type delegateSQLiteFixture struct {
	routes  []delegation.Route
	threads []delegation.RemoteThread
}

func (f *delegateSQLiteFixture) UpsertRoute(route delegation.Route) {
	f.routes = append(f.routes, route)
}

func (f *delegateSQLiteFixture) UpsertRemoteThread(thread delegation.RemoteThread) {
	f.threads = append(f.threads, thread)
}

func saveDelegateSQLiteFixture(path string, fixture delegateSQLiteFixture) (bool, error) {
	db, err := delegation.OpenWorkerDB(path)
	if err != nil {
		return false, err
	}
	defer db.Close()
	ctx := context.Background()
	for _, route := range fixture.routes {
		if err := db.UpsertRoute(ctx, route); err != nil {
			return false, err
		}
	}
	for _, thread := range fixture.threads {
		if err := db.UpsertRemoteThread(ctx, thread); err != nil {
			return false, err
		}
	}
	return true, nil
}

func readDelegateTestThread(path, id string) (delegation.RemoteThread, bool, error) {
	db, err := delegation.OpenWorkerDB(path)
	if err != nil {
		return delegation.RemoteThread{}, false, err
	}
	defer db.Close()
	return db.RemoteThread(context.Background(), id)
}

func readDelegateTestOutbox(path, id string) (delegation.OutboxRecord, bool, error) {
	db, err := delegation.OpenWorkerDB(path)
	if err != nil {
		return delegation.OutboxRecord{}, false, err
	}
	defer db.Close()
	return db.Outbox(context.Background(), id)
}
