package fakegraph

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

type listOrder string

const (
	orderLastModified listOrder = "lastModifiedDateTime"
	orderCreated      listOrder = "createdDateTime"
)

type pageToken struct {
	Order   listOrder `json:"o"`
	GT      int64     `json:"gt,omitempty"`
	LT      int64     `json:"lt,omitempty"`
	AfterTS int64     `json:"ts"`
	AfterID string    `json:"id"`
	Top     int       `json:"top"`
	ChatID  string    `json:"c"`
}

type queryReason string

func (s *Server) parseMessageQuery(chatID string, q url.Values) (pageToken, queryReason) {
	if reason := checkMessageQueryFields(q); reason != "" {
		return pageToken{}, reason
	}
	top := s.opts.DefaultPageSize
	if v := q.Get("$top"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 || n > maxGraphPageSize {
			return pageToken{}, queryReason("list chat messages $top must be 1..50, got " + v)
		}
		top = n
	}
	var tok pageToken
	if raw := q.Get("$skiptoken"); raw != "" {
		data, err := base64.RawURLEncoding.DecodeString(raw)
		if err != nil || json.Unmarshal(data, &tok) != nil || tok.ChatID != chatID {
			return pageToken{}, queryReason("invalid $skiptoken")
		}
		if q.Get("$top") == "" {
			top = tok.Top
		}
		if top < 1 || top > maxGraphPageSize {
			return pageToken{}, queryReason("invalid $skiptoken")
		}
	} else if err := messageOrder(&tok, q, chatID); err != "" {
		return pageToken{}, err
	}
	tok.Top = top
	return tok, ""
}

func checkMessageQueryFields(q url.Values) queryReason {
	for k, v := range q {
		switch k {
		case "$top", "$orderby", "$filter", "$skiptoken":
			if len(v) != 1 {
				return queryReason(k + " given more than once")
			}
		default:
			return queryReason("list chat messages does not support query option " + k)
		}
	}
	return ""
}

func messageOrder(tok *pageToken, q url.Values, chatID string) queryReason {
	tok.Order = orderLastModified
	if ob := q.Get("$orderby"); ob != "" {
		switch ob {
		case "lastModifiedDateTime desc":
			tok.Order = orderLastModified
		case "createdDateTime desc":
			tok.Order = orderCreated
		default:
			return queryReason("list chat messages $orderby supports only 'lastModifiedDateTime desc' or 'createdDateTime desc', got '" + ob + "'")
		}
	}
	if f := q.Get("$filter"); f != "" {
		gt, lt, prop, reason := parseMessageFilter(f)
		if reason != "" {
			return queryReason(reason)
		}
		if q.Get("$orderby") == "" || listOrder(prop) != tok.Order {
			return queryReason("$filter on " + prop + " requires $orderby=" + prop + " desc")
		}
		if prop == string(orderCreated) && gt != 0 {
			return queryReason("createdDateTime filter supports only lt")
		}
		tok.GT, tok.LT = gt, lt
	}
	tok.ChatID = chatID
	return ""
}

func (s *Server) listMessages(chatID string, q url.Values, rec *Request) response {
	tok, err := s.parseMessageQuery(chatID, q)
	if err != "" {
		return violationResponse(rec, "graph-contract", string(err))
	}
	if limit := s.opts.MessagePageLimit; limit > 0 && tok.GT != 0 {
		tok.Top = min(tok.Top, limit)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, resp := s.memberChatLocked(chatID)
	if c == nil {
		return resp
	}
	return messagePage(tok, selectMessages(c.Messages, tok))
}

func (tok pageToken) key(m *Message) int64 {
	if tok.Order == orderCreated {
		return m.Created.UnixMilli()
	}
	return m.Modified.UnixMilli()
}

func selectMessages(messages []*Message, tok pageToken) []*Message {
	var matched []*Message
	for _, m := range messages {
		k := tok.key(m)
		if tok.GT != 0 && k <= tok.GT {
			continue
		}
		if tok.LT != 0 && k >= tok.LT {
			continue
		}
		if tok.AfterID != "" && (k > tok.AfterTS || (k == tok.AfterTS && m.ID >= tok.AfterID)) {
			continue
		}
		matched = append(matched, m)
	}
	sort.SliceStable(matched, func(i, j int) bool {
		ki, kj := tok.key(matched[i]), tok.key(matched[j])
		if ki != kj {
			return ki > kj
		}
		return matched[i].ID > matched[j].ID
	})
	return matched
}

func messagePage(tok pageToken, matched []*Message) response {
	page := make([]any, 0, min(tok.Top, len(matched)))
	for _, message := range matched[:min(tok.Top, len(matched))] {
		page = append(page, message.toGraph())
	}
	out := map[string]any{
		"@odata.context": "https://graph.microsoft.com/v1.0/$metadata#chats('" + tok.ChatID + "')/messages",
		"@odata.count":   len(page),
		"value":          page,
	}
	if len(matched) > tok.Top {
		last := matched[tok.Top-1]
		tok.AfterTS, tok.AfterID = tok.key(last), last.ID
		data, err := json.Marshal(tok)
		if err != nil {
			panic(err)
		}
		out["@odata.nextLink"] = "https://graph.microsoft.com/v1.0/chats/" + url.PathEscape(tok.ChatID) + "/messages?$top=" + strconv.Itoa(tok.Top) + "&$skiptoken=" + base64.RawURLEncoding.EncodeToString(data)
	}
	return response{status: 200, body: out}
}

// parseMessageFilter accepts exactly what Graph documents for chat messages:
// lastModifiedDateTime with gt and/or lt, or createdDateTime with lt.
func parseMessageFilter(f string) (gt int64, lt int64, prop string, reason string) {
	clauses := strings.Split(f, " and ")
	if len(clauses) > 2 {
		return 0, 0, "", "list chat messages $filter supports at most two range clauses"
	}
	for _, c := range clauses {
		fields := strings.Fields(c)
		if len(fields) != 3 {
			return 0, 0, "", "malformed $filter clause '" + c + "'"
		}
		p, op, val := fields[0], fields[1], fields[2]
		if p != string(orderLastModified) && p != string(orderCreated) {
			return 0, 0, "", "list chat messages $filter does not support property " + p
		}
		if prop != "" && prop != p {
			return 0, 0, "", "list chat messages $filter cannot mix properties"
		}
		prop = p
		t, err := time.Parse(time.RFC3339Nano, val)
		if err != nil {
			return 0, 0, "", "$filter value is not an unquoted ISO 8601 timestamp: " + val
		}
		switch op {
		case "gt":
			gt = t.UnixMilli()
			if t.Sub(time.UnixMilli(gt)) > 0 {
				// Sub-millisecond bound: everything in that millisecond is gt.
				gt = t.Truncate(time.Millisecond).UnixMilli()
			}
		case "lt":
			lt = t.UnixMilli()
			if t.Sub(time.UnixMilli(lt)) > 0 {
				lt++
			}
		default:
			return 0, 0, "", "list chat messages $filter supports only gt/lt, got '" + op + "' (" + p + ")"
		}
	}
	if gt == 0 && lt == 0 {
		return 0, 0, "", "empty $filter"
	}
	return gt, lt, prop, ""
}

type postedMessage struct {
	Body struct {
		ContentType string `json:"contentType"`
		Content     string `json:"content"`
	} `json:"body"`
	Attachments    []json.RawMessage `json:"attachments"`
	Mentions       []json.RawMessage `json:"mentions"`
	HostedContents []json.RawMessage `json:"hostedContents"`
}

func (s *Server) postMessage(chatID string, body []byte, rec *Request, quote bool) response {
	var pm postedMessage
	var quoted []string
	if quote {
		var payload struct {
			MessageIDs   []string        `json:"messageIds"`
			ReplyMessage json.RawMessage `json:"replyMessage"`
		}
		if err := json.Unmarshal(body, &payload); err != nil || len(payload.MessageIDs) == 0 || len(payload.ReplyMessage) == 0 {
			return violationResponse(rec, "graph-contract", "replyWithQuote requires messageIds and replyMessage")
		}
		if err := json.Unmarshal(payload.ReplyMessage, &pm); err != nil {
			return violationResponse(rec, "graph-contract", "replyMessage is not a chatMessage")
		}
		quoted = payload.MessageIDs
	} else if err := json.Unmarshal(body, &pm); err != nil {
		return violationResponse(rec, "graph-contract", "POST message body is not a chatMessage JSON object")
	}
	if reason := validateMessagePayload(pm, true); reason != "" {
		return violationResponse(rec, "graph-contract", reason)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, resp := s.memberChatLocked(chatID)
	if c == nil {
		return resp
	}
	if reason := s.checkReferenceAttachmentsLocked(pm.Attachments); reason != "" {
		return violationResponse(rec, "graph-contract", reason)
	}
	for _, id := range quoted {
		found := false
		for _, m := range c.Messages {
			if m.ID == id {
				found = true
			}
		}
		if !found {
			return response{status: 404, body: graphError("NotFound", "quoted message not found")}
		}
	}
	m := s.appendMessageLocked(c, OriginSUT, s.opts.Owner, pm.Body.ContentType, pm.Body.Content)
	m.Attachments = pm.Attachments
	m.Mentions = pm.Mentions
	m.Hosted = len(pm.HostedContents)
	m.HostedHashes = hostedHashes(pm.HostedContents)
	m.QuotedIDs = quoted
	m.Instance = rec.Instance
	m.RequestSeq = rec.Seq
	return response{status: 201, body: m.toGraph()}
}

func atTagID(content string) []string {
	var ids []string
	rest := content
	for {
		i := strings.Index(rest, "<at id=")
		if i < 0 {
			return ids
		}
		rest = rest[i+len("<at id="):]
		q := byte('"')
		if len(rest) > 0 && (rest[0] == '"' || rest[0] == '\'') {
			q = rest[0]
			rest = rest[1:]
		}
		j := strings.IndexByte(rest, q)
		if j < 0 {
			return ids
		}
		ids = append(ids, rest[:j])
	}
}

// hostedHashes returns "sha256:<hex>" of each posted hosted content's
// contentBytes ("sha256:invalid" when it is not base64).
func hostedHashes(items []json.RawMessage) []string {
	var out []string
	for _, raw := range items {
		var hc struct {
			ContentBytes string `json:"contentBytes"`
		}
		_ = json.Unmarshal(raw, &hc)
		data, err := base64.StdEncoding.DecodeString(hc.ContentBytes)
		if err != nil {
			out = append(out, "sha256:invalid")
			continue
		}
		out = append(out, HashBytes(data))
	}
	return out
}

// HashBytes is the "sha256:<hex>" form used for hosted contents and files.
func HashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func validateMessagePayload(pm postedMessage, requireBody bool) string {
	ct := pm.Body.ContentType
	if ct == "" {
		ct = "text"
	}
	if ct != "html" && ct != "text" {
		return "body.contentType must be html or text, got " + ct
	}
	if requireBody && strings.TrimSpace(pm.Body.Content) == "" && len(pm.Attachments) == 0 {
		return "message body content is empty"
	}
	if len(pm.Body.Content) > maxMessageContentBytes {
		return fmt.Sprintf("message body is %d bytes, over the Teams limit of %d", len(pm.Body.Content), maxMessageContentBytes)
	}
	if reason := validateMentions(pm); reason != "" {
		return reason
	}
	return validateAttachments(pm)
}

func validateMentions(pm postedMessage) string {
	tagIDs := atTagID(pm.Body.Content)
	mentionIDs := map[string]bool{}
	for _, raw := range pm.Mentions {
		var mention struct {
			ID          json.Number `json:"id"`
			MentionText string      `json:"mentionText"`
			Mentioned   struct {
				User *struct {
					ID string `json:"id"`
				} `json:"user"`
			} `json:"mentioned"`
		}
		if err := json.Unmarshal(raw, &mention); err != nil {
			return "mention is malformed: " + err.Error()
		}
		if mention.Mentioned.User == nil || mention.Mentioned.User.ID == "" {
			return "mention.mentioned.user.id is required"
		}
		mentionIDs[mention.ID.String()] = true
	}
	tagSet := map[string]bool{}
	for _, id := range tagIDs {
		tagSet[id] = true
		if !mentionIDs[id] {
			return "content has <at id=\"" + id + "\"> without a matching mentions[] entry"
		}
	}
	for id := range mentionIDs {
		if !tagSet[id] {
			return "mentions[] entry " + id + " has no matching <at> tag in content"
		}
	}
	return ""
}

func validateAttachments(pm postedMessage) string {
	for _, raw := range pm.Attachments {
		var att struct {
			ID          string `json:"id"`
			ContentType string `json:"contentType"`
		}
		if err := json.Unmarshal(raw, &att); err != nil || att.ID == "" {
			return "attachment requires id"
		}
		if !strings.Contains(pm.Body.Content, `<attachment id="`+att.ID+`"`) {
			return "attachment " + att.ID + " is not referenced by an <attachment> tag in content"
		}
	}
	return ""
}

func (s *Server) appendMessageLocked(c *Chat, origin Origin, from User, contentType, content string) *Message {
	if contentType == "" {
		contentType = "text"
	}
	if s.opts.StripHTMLComments && contentType == "html" {
		content = stripComments(content)
	}
	stamp := s.nextStampLocked()
	m := &Message{
		ID:          strconv.FormatInt(stamp.UnixMilli(), 10),
		ChatID:      c.ID,
		Created:     stamp,
		Modified:    stamp,
		MessageType: "message",
		FromUserID:  from.ID,
		FromName:    from.DisplayName,
		ContentType: contentType,
		Content:     content,
		Origin:      origin,
	}
	c.Messages = append(c.Messages, m)
	return m
}

func stripComments(s string) string {
	for {
		i := strings.Index(s, "<!--")
		if i < 0 {
			return s
		}
		j := strings.Index(s[i:], "-->")
		if j < 0 {
			return s[:i]
		}
		s = s[:i] + s[i+j+3:]
	}
}

func (s *Server) patchMessage(chatID, messageID string, body []byte, rec *Request) response {
	var pm postedMessage
	if err := json.Unmarshal(body, &pm); err != nil {
		return violationResponse(rec, "graph-contract", "PATCH message body is not JSON")
	}
	var raw map[string]json.RawMessage
	_ = json.Unmarshal(body, &raw)
	for k := range raw {
		switch k {
		case "body", "attachments", "mentions", "hostedContents", "subject", "importance", "reactions", "policyViolation":
		default:
			return violationResponse(rec, "graph-contract", "PATCH message: property "+k+" is not updatable")
		}
	}
	if _, ok := raw["body"]; ok {
		if reason := validateMessagePayload(pm, false); reason != "" {
			return violationResponse(rec, "graph-contract", reason)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, resp := s.memberChatLocked(chatID)
	if c == nil {
		return resp
	}
	for _, m := range c.Messages {
		if m.ID != messageID {
			continue
		}
		if m.FromUserID != s.opts.Owner.ID {
			return response{status: 403, body: graphError("Forbidden", "only the sender can edit a message")}
		}
		s.applyMessagePatch(m, pm, raw)
		return response{status: 204}
	}
	return response{status: 404, body: graphError("NotFound", "message not found")}
}

func (s *Server) applyMessagePatch(m *Message, pm postedMessage, raw map[string]json.RawMessage) {
	if _, ok := raw["body"]; ok {
		m.PatchHistory = append(m.PatchHistory, m.Content)
		ct := pm.Body.ContentType
		if ct == "" {
			ct = "text"
		}
		content := pm.Body.Content
		if s.opts.StripHTMLComments && ct == "html" {
			content = stripComments(content)
		}
		m.ContentType = ct
		m.Content = content
	}
	if _, ok := raw["attachments"]; ok {
		m.Attachments = pm.Attachments
	}
	if _, ok := raw["mentions"]; ok {
		m.Mentions = pm.Mentions
	}
	m.PatchCount++
	m.Modified = s.nextStampLocked()
}
