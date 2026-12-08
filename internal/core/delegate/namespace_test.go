package delegate

import (
	"context"
	"strings"
	"testing"
	"time"

	chteams "github.com/baaaaaaaka/pi-helper/internal/channel/teams"
	"github.com/baaaaaaaka/pi-helper/internal/core/delegate/delegation"
	"github.com/baaaaaaaka/pi-helper/internal/core/delegate/machineregistry"
)

func TestPIHRegistryAndInboxIsolation(t *testing.T) {
	ctx := context.Background()
	ch, publisher, card, now := rig(t)
	if err := publisher.Publish(ctx, card); err != nil {
		t.Fatal(err)
	}
	second := "machine:second"
	cfg := RegistryConfig{Channel: NewGraph(ch, chteams.HTMLPart, testMeeting), TenantID: testTenant,
		Now: func() time.Time { return *now }}
	identity, worker, other, err := Configure(ctx, openMachineStore(t), cfg, MachineIdentity{Override: second})
	if err != nil {
		t.Fatal(err)
	}
	key := identity.InboxKey
	const title = "PIH Machine Inbox second"
	inbox, _, err := ch.CreateMeetingChat(ctx, title, key, *now, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	_, request := requestText(t, second, *now)
	if record, ok := worker.Decode(request, *now); !ok || !record.Mine {
		t.Fatalf("configured worker decoded %+v, ok=%v", record, ok)
	}
	t.Cleanup(func() { other.Close() })
	if err := other.Publish(ctx, RegistryCard{InboxChat: inbox.ID, InboxTitle: title}); err != nil {
		t.Fatal(err)
	}

	registryKey := machineregistry.RegistryKey(testTenant, "owner-1")
	externalID := machineregistry.ExternalID(registryKey)
	if !strings.HasPrefix(registryKey, "pih-registry-") || !strings.HasPrefix(externalID, "pih-registry-") || !strings.HasPrefix(key, "pih-inbox-") {
		t.Fatalf("registry key %q, external ID %q, inbox key %q", registryKey, externalID, key)
	}
	cards := ch.cards(t, registryChat(ch))
	if len(cards) != 2 {
		t.Fatalf("registry has %d cards, want two", len(cards))
	}
	messages := make([]machineregistry.ChatMessage, 0, 5)
	for _, card := range cards {
		messages = append(messages, registryMessage(machineregistry.RenderCardHTML(card)))
	}
	messages = append(messages, foreignRegistryMessages(cards[0])...)
	got := machineregistry.ObserveMessages(messages, registryKey, *now)
	if len(got) != 2 || got[0].MachineID != testMachine || got[1].MachineID != second || got[1].InboxRef != key || !got[1].Accepting {
		t.Fatalf("pih discovery = %+v", got)
	}
}

func registryMessage(body string) machineregistry.ChatMessage {
	return machineregistry.ChatMessage{Body: machineregistry.ChatMessageBody{Content: body}}
}

func foreignRegistryMessages(card machineregistry.MachineCard) []machineregistry.ChatMessage {
	card.MachineID = "foreign"
	card.InboxRef = machineregistry.InboxExternalID(card.RegistryKey, card.MachineID)
	oldMarker := strings.Replace(machineregistry.RenderCardHTML(card), machineregistry.CardMarker, "CXP_REGISTRY_CARD_V1", 1)
	oldInbox := card
	oldInbox.InboxRef = "cxp-inbox-foreign"
	card.Kind = "cxp.machine-card.v1"
	return []machineregistry.ChatMessage{
		registryMessage(oldMarker),
		registryMessage(machineregistry.RenderCardHTML(oldInbox)),
		registryMessage(machineregistry.RenderCardHTML(card)),
	}
}

func TestPIHProtocolRejectsCXPRecords(t *testing.T) {
	now := time.Unix(1800000000, 0).UTC()
	worker := New(testMachine)
	req, _ := requestText(t, testMachine, now)
	req.InboxRef = InboxKey(testTenant, "owner-1", testMachine)
	body := delegation.RenderRecordHTML(req)
	if decoded, ok := worker.Decode(body, now); !ok || !decoded.Mine {
		t.Fatalf("worker did not recognize its own pih request: %v, %v", decoded, ok)
	}

	oldKind := req
	oldKind.Kind = "cxp.delegation.request.v1"
	oldInbox := req
	oldInbox.InboxRef = "cxp-inbox-foreign"
	for name, input := range map[string]string{
		"marker": strings.Replace(body, delegation.RecordMarker, "CXP_DELEGATION_RECORD_V1", 1),
		"kind":   delegation.RenderRecordHTML(oldKind),
		"inbox":  delegation.RenderRecordHTML(oldInbox),
	} {
		t.Run(name, func(t *testing.T) {
			if _, ok := worker.Decode(input, now); ok {
				t.Fatal("worker accepted a cxp request")
			}
			if _, ok := delegation.ParseRecordMessage(input); ok {
				t.Fatal("requester accepted a cxp record")
			}
		})
	}
}
