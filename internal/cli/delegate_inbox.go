package cli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	chteams "github.com/baaaaaaaka/pi-helper/internal/channel/teams"
	coredelegate "github.com/baaaaaaaka/pi-helper/internal/core/delegate"
	"github.com/baaaaaaaka/pi-helper/internal/core/delegate/delegation"
	"github.com/baaaaaaaka/pi-helper/internal/core/delegate/machineregistry"
)

type delegateRegistryRecordGraph interface {
	SendHTML(ctx context.Context, chatID string, html string) (machineregistry.ChatMessage, error)
	ListMessages(ctx context.Context, chatID string, top int) ([]machineregistry.ChatMessage, error)
	CreateOrGetMeetingChatWindow(ctx context.Context, topic string, externalID string, start time.Time, end time.Time) (machineregistry.Chat, machineregistry.OnlineMeeting, error)
}

type delegateRegistrySession struct {
	graph  delegateRegistryRecordGraph
	store  machineregistry.Store
	cache  machineregistry.Cache
	chatID string
	close  func(context.Context) error
}

func openDelegateRegistry(opts *delegateOptions) (*delegateRegistrySession, error) {
	if opts.openRegistry != nil {
		return opts.openRegistry(opts)
	}
	if opts.http == nil {
		return nil, errors.New("delegation requires a Teams connection")
	}
	adapter, cfg, err := delegateTeamsAdapter(opts.http)
	if err != nil {
		return nil, err
	}
	session, err := ensureDelegateRegistry(opts, adapter, cfg.TenantID)
	if err != nil {
		return nil, errors.Join(err, adapter.Close())
	}
	return session, nil
}

func delegateTeamsAdapter(client *http.Client) (*chteams.Adapter, chteams.AuthConfig, error) {
	cfg, err := chteams.ResolveAuthConfig("")
	if err != nil {
		return nil, cfg, err
	}
	read, err := chteams.ResolveReadAuthConfig("")
	if err != nil {
		return nil, cfg, err
	}
	auth := chteams.NewDelegatedAuth(cfg, client)
	config := chteams.Config{HTTP: client, Tokens: auth, TenantID: cfg.TenantID}
	if read.ClientID != cfg.ClientID {
		config.ReadTokens = chteams.NewDelegatedAuth(read, client)
		config.ReadFallback = true
	}
	ch, err := chteams.New(config)
	if err != nil {
		return nil, cfg, errors.Join(err, auth.Close())
	}
	return ch, cfg, nil
}

func ensureDelegateRegistry(opts *delegateOptions, ch *chteams.Adapter, tenant string) (*delegateRegistrySession, error) {
	ctx := opts.context()
	owner, _, err := ch.Owner(ctx)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(owner) == "" {
		return nil, errors.New("Teams Graph /me did not include a user id")
	}
	path, err := delegateRegistryCachePath(opts.registryCache)
	if err != nil {
		return nil, err
	}
	db, err := machineregistry.OpenCacheDB(path)
	if err != nil {
		return nil, err
	}
	graph := coredelegate.NewGraph(ch, chteams.HTMLPart, delegateRegistryMeeting)
	store := machineregistry.Store{Graph: graph, CachePath: path, CacheDatabase: db, Now: opts.now}
	ensured, err := store.Ensure(ctx, tenant, owner)
	if err != nil {
		return nil, errors.Join(err, db.Close())
	}
	return &delegateRegistrySession{
		graph: graph, store: store, cache: ensured.Cache, chatID: ensured.Cache.RegistryChatID,
		close: func(context.Context) error { return errors.Join(ch.Close(), db.Close()) },
	}, nil
}

func delegateRegistryMeeting(meeting chteams.Meeting) machineregistry.OnlineMeeting {
	return machineregistry.OnlineMeeting{
		ID: meeting.ID, Subject: meeting.Subject, JoinWebURL: meeting.JoinURL, ChatThreadID: meeting.ChatID,
		StartDateTime: meeting.Start.Format(time.RFC3339Nano), EndDateTime: meeting.End.Format(time.RFC3339Nano),
	}
}

func runDelegateStartInbox(opts *delegateOptions, token delegation.CandidateTokenPayload, record delegation.Record, now time.Time) (delegateStartResult, error) {
	if strings.TrimSpace(token.InboxRef) == "" {
		return delegateStartResult{}, fmt.Errorf("candidate token missing inbox_ref; run delegate resolve again with an active machine registry")
	}
	if !strings.HasPrefix(token.InboxRef, "pih-inbox-") {
		return delegateStartResult{}, fmt.Errorf("candidate token has a non-Pi inbox; run delegate resolve again")
	}
	session, err := openDelegateRegistry(opts)
	if err != nil {
		return delegateStartResult{}, err
	}
	defer session.close(opts.context())
	if err := validateDelegateCandidateToken(opts, session, token); err != nil {
		return delegateStartResult{}, err
	}
	chatID, err := openDelegateInboxRef(opts, session, token.InboxRef)
	if err != nil {
		return delegateStartResult{}, err
	}
	records, err := readDelegateInboxRecords(opts, session, chatID)
	if err != nil {
		return delegateStartResult{}, err
	}
	idempotent := false
	for _, existing := range records {
		if existing.Kind == delegation.RequestKind && existing.SourceKey == record.SourceKey {
			record = existing
			idempotent = true
			break
		}
	}
	if !idempotent {
		var nextRecords []delegation.Record
		nextRecords, err = appendDelegateInboxRecordWithOutbox(opts, session, chatID, token.InboxRef, record)
		if err != nil {
			return delegateStartResult{}, err
		}
		records = nextRecords
	}
	if err := saveStartedDelegateInbox(opts, token, record, now); err != nil {
		return delegateStartResult{}, err
	}
	state := delegation.Reduce(delegation.RecordsForID(records, record.DelegationID), now)
	return delegateStartResult{
		DelegationID:   record.DelegationID,
		Status:         state.Status,
		MachineID:      record.MachineID,
		RemoteThreadID: record.RemoteThreadID,
		ThreadPolicy:   record.ThreadPolicy,
		Idempotent:     idempotent,
		State:          state,
		Transport:      "inbox",
	}, nil
}

func saveStartedDelegateInbox(opts *delegateOptions, token delegation.CandidateTokenPayload, record delegation.Record, now time.Time) error {
	if err := saveDelegateRoute(opts, delegation.Route{
		DelegationID:     record.DelegationID,
		SourceKey:        record.SourceKey,
		MachineID:        record.MachineID,
		InboxRef:         token.InboxRef,
		InboxGeneration:  token.InboxGeneration,
		RemoteThreadID:   record.RemoteThreadID,
		ThreadPolicy:     record.ThreadPolicy,
		ThreadGeneration: record.ThreadGeneration,
		CreatedAt:        record.CreatedAt,
		UpdatedAt:        now.UTC().Format(time.RFC3339Nano),
	}); err != nil {
		return err
	}
	if strings.TrimSpace(record.RemoteThreadID) != "" {
		if err := saveDelegateStartedRemoteThread(opts, record, now); err != nil {
			return err
		}
	}
	return nil
}

func validateDelegateCandidateToken(opts *delegateOptions, session *delegateRegistrySession, token delegation.CandidateTokenPayload) error {
	if session == nil || session.store.Graph == nil {
		return nil
	}
	statuses, err := session.store.Observe(opts.context(), session.cache, delegateRegistryPageLimit*delegatePageSize(opts.top), opts.now().UTC())
	if err != nil {
		return err
	}
	for _, status := range statuses {
		if strings.TrimSpace(status.MachineID) != strings.TrimSpace(token.MachineID) {
			continue
		}
		if status.State != "online" || !status.Accepting {
			return fmt.Errorf("candidate machine %s is no longer online and accepting; run delegate resolve again", token.MachineID)
		}
		if strings.TrimSpace(token.InboxGeneration) != "" && strings.TrimSpace(status.InboxGeneration) != strings.TrimSpace(token.InboxGeneration) {
			return fmt.Errorf("candidate machine %s inbox generation changed from %q to %q; run delegate resolve again", token.MachineID, token.InboxGeneration, status.InboxGeneration)
		}
		if strings.TrimSpace(token.CapabilityFingerprint) != "" && strings.TrimSpace(status.CapabilityFingerprint) != strings.TrimSpace(token.CapabilityFingerprint) {
			return fmt.Errorf("candidate machine %s capabilities changed; run delegate resolve again", token.MachineID)
		}
		if token.CardRevision != 0 && status.Revision != 0 && status.Revision < token.CardRevision {
			return fmt.Errorf("candidate machine %s registry card moved backwards; run delegate resolve again", token.MachineID)
		}
		return nil
	}
	return fmt.Errorf("candidate machine %s is no longer present in the registry; run delegate resolve again", token.MachineID)
}

func readDelegateInboxRecordsForID(opts *delegateOptions, delegationID string) ([]delegation.Record, error) {
	session, route, chatID, err := openDelegateInboxForID(opts, delegationID)
	if err != nil {
		return nil, err
	}
	defer session.close(opts.context())
	records, err := readDelegateInboxRecords(opts, session, chatID)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(route.InboxGeneration) != "" {
		for _, record := range records {
			if record.DelegationID == delegationID && strings.TrimSpace(record.InboxGeneration) != "" && record.InboxGeneration != route.InboxGeneration {
				return nil, fmt.Errorf("delegation %s uses stale inbox generation %q, current route is %q", delegationID, record.InboxGeneration, route.InboxGeneration)
			}
		}
	}
	return delegation.RecordsForID(records, delegationID), nil
}

func appendDelegateInboxRecordWithOutbox(opts *delegateOptions, session *delegateRegistrySession, chatID string, inboxRef string, record delegation.Record) ([]delegation.Record, error) {
	record.InboxRef = firstDelegateValue(record.InboxRef, inboxRef)
	path, err := delegateRouteStorePath(opts)
	if err != nil {
		return nil, err
	}
	db, closeDB, err := opts.openStore(path)
	if err != nil {
		return nil, err
	}
	defer closeDB()
	existing, reserved, err := db.ReserveOutbox(opts.context(), record, chatID, opts.now().UTC())
	if err != nil {
		return nil, err
	}
	if !reserved {
		return observeReservedDelegatePost(opts, session, record, existing)
	}
	// A durable reservation covers a crash before the Graph call or a lost response.
	msg, sendErr := session.graph.SendHTML(opts.context(), chatID, delegation.RenderRecordHTML(record))
	return observeDelegatePost(opts, session, record, chatID, msg.ID, sendErr)
}

func observeReservedDelegatePost(opts *delegateOptions, session *delegateRegistrySession, record delegation.Record, existing delegation.OutboxRecord) ([]delegation.Record, error) {
	records, err := readDelegateInboxRecords(opts, session, existing.ChatID)
	if err != nil {
		return nil, fmt.Errorf("delegation record %s already has durable POST witness (%s); visibility check failed: %w", record.RecordID, existing.Status, err)
	}
	if !containsDelegateRecordID(records, record.RecordID) {
		return nil, fmt.Errorf("delegation record %s already has durable POST witness (%s); refusing automatic replay", record.RecordID, existing.Status)
	}
	return records, saveDelegateOutbox(opts, record, delegation.OutboxVisible, existing.ChatID, record.InboxRef, existing.MessageID, "")
}

func observeDelegatePost(opts *delegateOptions, session *delegateRegistrySession, record delegation.Record, chatID, messageID string, sendErr error) ([]delegation.Record, error) {
	records, readErr := readDelegateInboxRecords(opts, session, chatID)
	if readErr == nil && containsDelegateRecordID(records, record.RecordID) {
		return records, saveDelegateOutbox(opts, record, delegation.OutboxVisible, chatID, record.InboxRef, messageID, "")
	}
	if sendErr != nil {
		// A transport error gives no proof that Graph rejected the POST.
		writeErr := saveDelegateOutbox(opts, record, delegation.OutboxUnknown, chatID, record.InboxRef, "", sendErr.Error())
		return nil, errors.Join(sendErr, readErr, writeErr)
	}
	if readErr != nil {
		return nil, errors.Join(readErr, saveDelegateOutbox(opts, record, delegation.OutboxSent, chatID, record.InboxRef, messageID, ""))
	}
	err := fmt.Errorf("delegation record %s sent as message %s but was not visible in inbox reread", record.RecordID, messageID)
	return nil, errors.Join(err, saveDelegateOutbox(opts, record, delegation.OutboxSent, chatID, record.InboxRef, messageID, err.Error()))
}

func saveDelegateOutbox(opts *delegateOptions, record delegation.Record, status, chatID, inboxRef, messageID, errText string) error {
	path, err := delegateRouteStorePath(opts)
	if err != nil {
		return err
	}
	db, closeDB, err := opts.openStore(path)
	if err != nil {
		return err
	}
	defer closeDB()
	return db.UpsertOutbox(opts.context(), record, status, chatID, inboxRef, messageID, errText, opts.now().UTC(), delegation.DefaultStoreRetention)
}

func containsDelegateRecordID(records []delegation.Record, recordID string) bool {
	recordID = strings.TrimSpace(recordID)
	for _, record := range records {
		if strings.TrimSpace(record.RecordID) == recordID {
			return true
		}
	}
	return false
}

func readDelegateInboxRecords(opts *delegateOptions, session *delegateRegistrySession, chatID string) ([]delegation.Record, error) {
	messages, err := session.graph.ListMessages(opts.context(), chatID, delegateRegistryPageLimit*delegatePageSize(opts.top))
	if err != nil {
		return nil, err
	}
	return delegation.ObserveRecords(delegateMessages(messages)), nil
}

func openDelegateInboxForID(opts *delegateOptions, delegationID string) (*delegateRegistrySession, delegation.Route, string, error) {
	route, err := loadDelegateRoute(opts, delegationID)
	if err != nil {
		return nil, delegation.Route{}, "", err
	}
	if strings.TrimSpace(route.InboxRef) == "" {
		return nil, delegation.Route{}, "", fmt.Errorf("delegation %s has no inbox route; start it again with an inbox-backed candidate token", delegationID)
	}
	session, err := openDelegateRegistry(opts)
	if err != nil {
		return nil, delegation.Route{}, "", err
	}
	chatID, err := openDelegateInboxRef(opts, session, route.InboxRef)
	if err != nil {
		_ = session.close(context.Background())
		return nil, delegation.Route{}, "", err
	}
	return session, route, chatID, nil
}

func openDelegateInboxRef(opts *delegateOptions, session *delegateRegistrySession, inboxRef string) (string, error) {
	now := opts.now().UTC()
	chat, _, err := session.graph.CreateOrGetMeetingChatWindow(opts.context(), "PIH Machine Inbox", strings.TrimSpace(inboxRef), now.Add(-5*time.Minute), now.Add(machineregistry.DefaultWindowDuration))
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(chat.ID) == "" {
		return "", fmt.Errorf("delegation inbox chat id is empty")
	}
	return strings.TrimSpace(chat.ID), nil
}

func loadDelegateRoute(opts *delegateOptions, delegationID string) (delegation.Route, error) {
	path, err := delegateRouteStorePath(opts)
	if err != nil {
		return delegation.Route{}, err
	}
	db, closeDB, err := opts.openStore(path)
	if err != nil {
		return delegation.Route{}, err
	}
	defer closeDB()
	route, ok, err := db.Route(opts.context(), delegationID)
	if err != nil {
		return delegation.Route{}, err
	}
	if !ok {
		return delegation.Route{}, fmt.Errorf("delegation %s route not found in %s", delegationID, path)
	}
	return route, nil
}

func saveDelegateRoute(opts *delegateOptions, route delegation.Route) error {
	path, err := delegateRouteStorePath(opts)
	if err != nil {
		return err
	}
	db, closeDB, err := opts.openStore(path)
	if err != nil {
		return err
	}
	defer closeDB()
	return db.UpsertRoute(opts.context(), route)
}

func delegateRouteStorePath(opts *delegateOptions) (string, error) {
	if opts != nil && strings.TrimSpace(opts.routeStorePath) != "" {
		return delegateStorePath(opts.routeStorePath)
	}
	if opts != nil && strings.TrimSpace(opts.storePath) != "" {
		return delegateStorePath(opts.storePath)
	}
	return delegateStorePath("")
}

func delegateMessages(messages []machineregistry.ChatMessage) []delegation.ChatMessage {
	out := make([]delegation.ChatMessage, 0, len(messages))
	for _, msg := range messages {
		out = append(out, delegation.ChatMessage{
			ID: msg.ID,
			Body: delegation.ChatMessageBody{
				Content: msg.Body.Content,
			},
		})
	}
	return out
}
