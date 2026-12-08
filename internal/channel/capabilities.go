package channel

import (
	"context"
	"unicode/utf8"
)

// IdentityModel identifies the author of an outbound message.
type IdentityModel uint8

const (
	IdentityOwner IdentityModel = iota
	IdentityBot
)

// OwnerBinding describes how the channel establishes the owner's identity.
type OwnerBinding uint8

const (
	OwnerSignedIn OwnerBinding = iota
	OwnerPaired
	OwnerAuthorized
)

// OwnerLookup returns the bound user and their display name. Existing
// delegated channels can use their signed-in account lookup.
type OwnerLookup interface {
	Owner(ctx context.Context) (id, name string, err error)
}

// ReceiveModel identifies the stream and how the adapter obtains updates.
type ReceiveModel uint8

const (
	ReceiveThreadPull ReceiveModel = iota
	ReceiveAccountUpdates
	ReceivePush
)

// PushAcker acknowledges a push delivery after its window has been admitted.
// A lost acknowledgement can result in re-delivery of the same messages.
type PushAcker interface {
	Ack(ctx context.Context, receipt string) error
}

// ThreadTopology describes where new threads are opened.
type ThreadTopology uint8

const (
	ThreadStandalone ThreadTopology = iota
	ThreadInSpace
)

// SizeUnit identifies how an adapter measures its rendered parts.
type SizeUnit uint8

const (
	SizeBytes SizeUnit = iota
	SizeCharacters
)

// Count measures visible or encoded text in the configured unit. Characters
// are Unicode code points.
func (u SizeUnit) Count(text string) int {
	if u == SizeCharacters {
		return utf8.RuneCountInString(text)
	}
	return len(text)
}

// PartLimit is the maximum Part.Size in the unit specified by Caps.SizeUnit.
func (c Caps) PartLimit() int {
	if c.SizeUnit == SizeCharacters {
		return c.MaxPartChars
	}
	return c.MaxPartBytes
}
