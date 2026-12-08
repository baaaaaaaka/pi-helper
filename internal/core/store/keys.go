package store

// ChatStreamKey is the streams.key of the receive stream of one chat.
func ChatStreamKey(channel, chatID string) string { return channel + ":chat:" + chatID }

// AccountReadGate and AccountWriteGate are the gates.key of the
// account-wide read and write throttling gates of a channel.
func AccountReadGate(channel string) string  { return channel + ":account-read" }
func AccountWriteGate(channel string) string { return channel + ":account-write" }

// ChatGate is the gates.key of a per-chat throttling gate.
func ChatGate(channel, chatID string) string { return channel + ":chat-gate:" + chatID }
