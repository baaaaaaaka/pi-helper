package machineregistry

import (
	"encoding/base64"
	"encoding/json"
	"github.com/baaaaaaaka/pi-helper/internal/core/delegate/internal/teamshtml"
	"html"
	"strings"
)

func RegistryKey(tenantID string, userID string) string {
	return "pih-registry-" + shortHash("registry-key:"+strings.TrimSpace(tenantID)+":"+strings.TrimSpace(userID), 16)
}

func ExternalID(registryKey string) string {
	return "pih-registry-" + shortHash("registry-external-id:"+strings.TrimSpace(registryKey), 16)
}

func InboxExternalID(registryKey string, machineID string) string {
	return "pih-inbox-" + shortHash("inbox-external-id:"+strings.TrimSpace(registryKey)+":"+strings.TrimSpace(machineID), 16)
}

func RenderCardHTML(card MachineCard) string {
	if strings.TrimSpace(card.Kind) == "" {
		card.Kind = CardKind
	}
	raw, _ := json.Marshal(card)
	encoded := base64.RawURLEncoding.EncodeToString(raw)
	return "<p>" + CardMarker + " " + html.EscapeString(encoded) + "</p>"
}

func ParseCardMessage(content string) (MachineCard, bool) {
	text := teamshtml.PlainTextFromTeamsHTML(content)
	fields := strings.Fields(text)
	for i, field := range fields {
		if field != CardMarker || i+1 >= len(fields) {
			continue
		}
		raw, err := base64.RawURLEncoding.DecodeString(fields[i+1])
		if err != nil {
			continue
		}
		var card MachineCard
		if err := json.Unmarshal(raw, &card); err != nil || card.Kind != CardKind {
			continue
		}
		if ref := strings.TrimSpace(card.InboxRef); ref != "" && ref != InboxExternalID(card.RegistryKey, card.MachineID) {
			continue
		}
		return card, true
	}
	return MachineCard{}, false
}
