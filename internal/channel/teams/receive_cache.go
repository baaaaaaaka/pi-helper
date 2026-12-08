package teams

import (
	"container/list"
	"encoding/json"
	"slices"
	"sync"

	"github.com/baaaaaaaka/pi-helper/internal/channel"
)

const (
	receiveCacheEntries      = 1024
	receiveCacheBytes        = 4 << 20
	receiveCacheMessageBytes = 32 << 10
)

type receiveCacheKey struct {
	chat, owner, raw string
}

type cachedReceive struct {
	key     receiveCacheKey
	message channel.InboundMsg
}

type receiveCache struct {
	mu      sync.Mutex
	entries map[string]*list.Element
	order   list.List
	bytes   int
}

func (a *Adapter) decodeReceived(chat, owner string, raw json.RawMessage) (channel.InboundMsg, error) {
	if len(chat)+len(owner)+len(raw) > receiveCacheMessageBytes {
		return a.convertReceived(chat, owner, raw)
	}
	// Compare the complete JSON so edits with the same timestamp are visible.
	c := &a.receiveCache
	if m, ok := c.get(chat, owner, raw); ok {
		return m, nil
	}
	m, err := a.convertReceived(chat, owner, raw)
	if err == nil && m.ID != "" {
		c.put(receiveCacheKey{chat, owner, string(raw)}, m)
	}
	return m, err
}

func (a *Adapter) convertReceived(chat, owner string, raw json.RawMessage) (channel.InboundMsg, error) {
	var gm graphMessage
	if err := json.Unmarshal(raw, &gm); err != nil {
		return channel.InboundMsg{}, err
	}
	return a.convert(chat, gm, owner), nil
}

func (c *receiveCache) get(chat, owner string, raw []byte) (channel.InboundMsg, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry := c.entries[string(raw)]
	if entry == nil {
		return channel.InboundMsg{}, false
	}
	cached := entry.Value.(cachedReceive)
	if cached.key.chat != chat || cached.key.owner != owner {
		return channel.InboundMsg{}, false
	}
	c.order.MoveToFront(entry)
	return copyReceived(cached.message), true
}

func (c *receiveCache) put(key receiveCacheKey, m channel.InboundMsg) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[string]*list.Element)
	}
	if entry := c.entries[key.raw]; entry != nil {
		old := entry.Value.(cachedReceive)
		if old.key == key {
			c.order.MoveToFront(entry)
			return
		}
		c.remove(entry)
	}
	size := key.size()
	for range receiveCacheEntries {
		if c.order.Len() < receiveCacheEntries && c.bytes+size <= receiveCacheBytes {
			break
		}
		c.remove(c.order.Back())
	}
	c.entries[key.raw] = c.order.PushFront(cachedReceive{key, copyReceived(m)})
	c.bytes += size
}

func (c *receiveCache) remove(entry *list.Element) {
	old := entry.Value.(cachedReceive)
	delete(c.entries, old.key.raw)
	c.order.Remove(entry)
	c.bytes -= old.key.size()
}

func (k receiveCacheKey) size() int {
	return len(k.chat) + len(k.owner) + len(k.raw)
}

func copyReceived(m channel.InboundMsg) channel.InboundMsg {
	m.Files = slices.Clone(m.Files)
	m.Quotes = slices.Clone(m.Quotes)
	m.Attachments = slices.Clone(m.Attachments)
	m.Links = slices.Clone(m.Links)
	return m
}
