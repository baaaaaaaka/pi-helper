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

func keys(q url.Values) string {
	out := make([]string, 0, len(q))
	for k := range q {
		out = append(out, k)
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

// checkSelect validates an optional $select list and rejects every other
// query option.
func checkSelect(q url.Values, allowed ...string) string {
	for k := range q {
		if k != "$select" {
			return "unsupported query option " + k
		}
	}
	vals := q["$select"]
	if len(vals) == 0 {
		return ""
	}
	if len(vals) > 1 {
		return "$select given more than once"
	}
	ok := map[string]bool{}
	for _, a := range allowed {
		ok[a] = true
	}
	for _, f := range strings.Split(vals[0], ",") {
		if !ok[strings.TrimSpace(f)] {
			return "unknown $select property " + strings.TrimSpace(f)
		}
	}
	return ""
}

func (s *Server) memberChatLocked(chatID string) (*Chat, response) {
	c := s.chats[chatID]
	if c == nil {
		return nil, response{status: 404, body: graphError("NotFound", "chat not found")}
	}
	member := false
	for _, id := range c.Members {
		if id == s.opts.Owner.ID {
			member = true
		}
	}
	if !member {
		return nil, response{status: 403, body: graphError("Forbidden", "caller is not a member of the chat")}
	}
	return c, response{}
}

func (s *Server) nextStampLocked() time.Time {
	now := s.opts.Now().UTC().Truncate(time.Millisecond)
	if !now.After(s.lastStamp) {
		now = s.lastStamp.Add(time.Millisecond)
	}
	s.lastStamp = now
	return now
}

func (s *Server) newChatIDLocked(kind string) string {
	s.idCounter++
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s-%d-%d", kind, s.idCounter, s.opts.Now().UnixNano())))
	// Letters and digits only, as in real meeting IDs (base64 of a GUID's
	// text). A '_' in the ID can turn into Markdown emphasis where a reply
	// quotes it (rename failures), and the transcript then misses the
	// <chat:N> mask: a golden that fails about one run in a few hundred.
	enc := strings.Map(func(r rune) rune {
		switch r {
		case '-':
			return 'x'
		case '_':
			return 'y'
		}
		return r
	}, base64.RawURLEncoding.EncodeToString(sum[:]))[:32]
	if kind == "meeting" {
		return "19:meeting_" + enc + "@thread.v2"
	}
	return "19:" + hex.EncodeToString(sum[:16]) + "@thread.v2"
}

func (s *Server) addChatLocked(kind, topic string, members []string) *Chat {
	c := &Chat{
		ID:       s.newChatIDLocked(kind),
		Topic:    topic,
		ChatType: kind,
		Created:  s.nextStampLocked(),
		Members:  members,
	}
	s.chats[c.ID] = c
	s.chatOrder = append(s.chatOrder, c.ID)
	return c
}

type chatQuery struct {
	expand, orderByPreview bool
	offset, top            int
}

type queryError struct{ kind, reason string }

func invalidQuery(kind, reason string) *queryError { return &queryError{kind, reason} }

func parseChatQuery(q url.Values) (chatQuery, *queryError) {
	expand, orderByPreview := false, false
	for k := range q {
		switch k {
		case "$top", "$skiptoken":
		case "$expand":
			if q.Get(k) != "lastMessagePreview" {
				return chatQuery{}, invalidQuery("graph-contract", "/me/chats $expand supports only lastMessagePreview, got "+q.Get(k))
			}
			expand = true
		case "$orderby":
			if q.Get(k) != "lastMessagePreview/createdDateTime desc" {
				return chatQuery{}, invalidQuery("graph-contract", "/me/chats $orderby supports only lastMessagePreview/createdDateTime desc, got "+q.Get(k))
			}
			orderByPreview = true
		case "$filter":
			return chatQuery{}, invalidQuery("unmodeled", "/me/chats $filter is not modelled")
		default:
			return chatQuery{}, invalidQuery("graph-contract", "/me/chats unsupported query option "+k)
		}
	}
	top, offset, err := chatPageBounds(q)
	if err != nil {
		return chatQuery{}, err
	}
	return chatQuery{expand, orderByPreview, offset, top}, nil
}

func chatPageBounds(q url.Values) (int, int, *queryError) {
	top := maxGraphPageSize
	if v := q.Get("$top"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 || n > maxGraphPageSize {
			return 0, 0, invalidQuery("graph-contract", "/me/chats $top must be 1..50, got "+v)
		}
		top = n
	}
	offset := 0
	if tok := q.Get("$skiptoken"); tok != "" {
		n, err := strconv.Atoi(strings.TrimPrefix(tok, "chats-"))
		if err != nil || n < 0 || !strings.HasPrefix(tok, "chats-") {
			return 0, 0, invalidQuery("graph-contract", "invalid $skiptoken")
		}
		offset = n
	}
	return top, offset, nil
}

type listed struct {
	chat    *Chat
	preview *Message
}

func (s *Server) listChats(q url.Values, rec *Request) response {
	query, err := parseChatQuery(q)
	if err != nil {
		return violationResponse(rec, err.kind, err.reason)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.chatPage(query, s.listedChatsLocked(query.orderByPreview))
}

func (s *Server) listedChatsLocked(orderByPreview bool) []listed {
	// Stamps are strictly monotonic and may run a few ms ahead of the wall
	// clock, so "no lag" must mean "every stored message", not "<= now".
	visibleBefore := s.opts.Now().Add(-s.opts.PreviewLag)
	if s.opts.PreviewLag <= 0 {
		visibleBefore = time.Unix(1<<40, 0)
	}
	var all []listed
	for i := len(s.chatOrder) - 1; i >= 0; i-- {
		c := s.chats[s.chatOrder[i]]
		for _, m := range c.Members {
			if m == s.opts.Owner.ID {
				all = append(all, listed{chat: c, preview: c.previewLocked(visibleBefore)})
				break
			}
		}
	}
	if orderByPreview {
		// Chats without a (visible) last message sort after every chat that
		// has one; ties keep the newest-created-first order.
		sort.SliceStable(all, func(i, j int) bool {
			pi, pj := all[i].preview, all[j].preview
			switch {
			case pi == nil:
				return false
			case pj == nil:
				return true
			default:
				return pi.Created.After(pj.Created)
			}
		})
	}
	return all
}

func (s *Server) chatPage(query chatQuery, all []listed) response {
	offset, top := query.offset, query.top
	expand, orderByPreview := query.expand, query.orderByPreview
	var page []any
	for i := offset; i < len(all) && len(page) < top; i++ {
		g := all[i].chat.toGraph(TenantID)
		if expand {
			g["lastMessagePreview@odata.context"] = "https://graph.microsoft.com/v1.0/$metadata#users('" + s.opts.Owner.ID + "')/chats('" + all[i].chat.ID + "')/lastMessagePreview/$entity"
			if p := all[i].preview; p != nil {
				g["lastMessagePreview"] = p.previewGraph()
			} else {
				g["lastMessagePreview"] = nil
			}
		}
		page = append(page, g)
	}
	out := map[string]any{"value": nonNil(page)}
	if offset < len(all)-top {
		next := url.Values{}
		if expand {
			next.Set("$expand", "lastMessagePreview")
		}
		if orderByPreview {
			next.Set("$orderby", "lastMessagePreview/createdDateTime desc")
		}
		next.Set("$top", strconv.Itoa(top))
		next.Set("$skiptoken", fmt.Sprintf("chats-%d", offset+top))
		out["@odata.nextLink"] = "https://graph.microsoft.com/v1.0/me/chats?" + next.Encode()
	}
	return response{status: 200, body: out}
}

func nonNil(v []any) []any {
	if v == nil {
		return []any{}
	}
	return v
}

func (s *Server) createGroupChat(body []byte, rec *Request) response {
	var payload struct {
		ChatType string `json:"chatType"`
		Topic    string `json:"topic"`
		Members  []struct {
			Type     string   `json:"@odata.type"`
			Roles    []string `json:"roles"`
			UserBind string   `json:"user@odata.bind"`
		} `json:"members"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return violationResponse(rec, "graph-contract", "POST /chats body is not JSON")
	}
	if payload.ChatType != "group" && payload.ChatType != "oneOnOne" {
		return violationResponse(rec, "graph-contract", "chatType must be group or oneOnOne")
	}
	var members []string
	for _, m := range payload.Members {
		bind := m.UserBind
		i := strings.Index(bind, "users('")
		if i < 0 {
			return violationResponse(rec, "graph-contract", "member user@odata.bind is malformed")
		}
		id := strings.TrimSuffix(bind[i+len("users('"):], "')")
		members = append(members, id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.addChatLocked("group", payload.Topic, members)
	return response{status: 201, body: c.toGraph(TenantID)}
}

func (s *Server) createMeeting(body []byte, rec *Request, createOrGet bool) response {
	var payload struct {
		Subject       string `json:"subject"`
		ExternalID    string `json:"externalId"`
		StartDateTime string `json:"startDateTime"`
		EndDateTime   string `json:"endDateTime"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return violationResponse(rec, "graph-contract", "meeting body is not JSON")
	}
	start, err1 := time.Parse(time.RFC3339, payload.StartDateTime)
	end, err2 := time.Parse(time.RFC3339, payload.EndDateTime)
	if err1 != nil || err2 != nil || !end.After(start) {
		return violationResponse(rec, "graph-contract", "meeting startDateTime/endDateTime invalid")
	}
	if createOrGet && strings.TrimSpace(payload.ExternalID) == "" {
		return violationResponse(rec, "graph-contract", "createOrGet requires externalId")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if createOrGet {
		if id, ok := s.meetingByExt[payload.ExternalID]; ok {
			return response{status: 200, body: s.meetings[id].toGraph()}
		}
	}
	c := s.addChatLocked("meeting", payload.Subject, []string{s.opts.Owner.ID})
	s.idCounter++
	mt := &Meeting{
		ID:         fmt.Sprintf("MSo%08d_e2e_meeting", s.idCounter),
		Subject:    payload.Subject,
		ExternalID: payload.ExternalID,
		Start:      start,
		End:        end,
		ChatID:     c.ID,
		OwnerID:    s.opts.Owner.ID,
	}
	c.MeetingID = mt.ID
	c.ExternalID = payload.ExternalID
	s.meetings[mt.ID] = mt
	if payload.ExternalID != "" {
		s.meetingByExt[payload.ExternalID] = mt.ID
	}
	return response{status: 201, body: mt.toGraph()}
}

func (s *Server) patchMeeting(id string, body []byte, rec *Request) response {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		return violationResponse(rec, "graph-contract", "PATCH meeting body is not JSON")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	mt := s.meetings[id]
	if mt == nil {
		return response{status: 404, body: graphError("NotFound", "meeting not found")}
	}
	parse := func(key string, dst *time.Time) bool {
		raw, ok := payload[key]
		if !ok {
			return true
		}
		var v string
		if json.Unmarshal(raw, &v) != nil {
			return false
		}
		t, err := time.Parse(time.RFC3339, v)
		if err != nil {
			return false
		}
		*dst = t
		return true
	}
	start, end := mt.Start, mt.End
	if !parse("startDateTime", &start) || !parse("endDateTime", &end) || !end.After(start) {
		return violationResponse(rec, "graph-contract", "PATCH meeting has invalid window")
	}
	mt.Start, mt.End = start, end
	if raw, ok := payload["subject"]; ok {
		_ = json.Unmarshal(raw, &mt.Subject)
	}
	return response{status: 200, body: mt.toGraph()}
}

func (s *Server) patchChat(chatID string, body []byte, rec *Request) response {
	var payload map[string]json.RawMessage
	if err := json.Unmarshal(body, &payload); err != nil {
		return violationResponse(rec, "graph-contract", "PATCH chat body is not JSON")
	}
	for k := range payload {
		if k != "topic" {
			return violationResponse(rec, "graph-contract", "PATCH chat: only topic is updatable, got "+k)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, resp := s.memberChatLocked(chatID)
	if c == nil {
		return resp
	}
	var topic string
	_ = json.Unmarshal(payload["topic"], &topic)
	c.Topic = topic
	c.TopicLog = append(c.TopicLog, topic)
	return response{status: 204}
}

func (s *Server) listMembers(chatID string) response {
	s.mu.Lock()
	defer s.mu.Unlock()
	c, resp := s.memberChatLocked(chatID)
	if c == nil {
		return resp
	}
	var out []any
	for _, id := range c.Members {
		u := s.users[id]
		out = append(out, map[string]any{
			"@odata.type":                 "#microsoft.graph.aadUserConversationMember",
			"id":                          "member-" + id,
			"roles":                       []string{"owner"},
			"displayName":                 u.DisplayName,
			"visibleHistoryStartDateTime": "0001-01-01T00:00:00Z",
			"userId":                      u.ID,
			"email":                       u.UserPrincipalName,
			"tenantId":                    TenantID,
		})
	}
	return response{status: 200, body: map[string]any{"@odata.count": len(out), "value": nonNil(out)}}
}

func (s *Server) chatUserAction(route routeMatch, body []byte, rec *Request) response {
	var payload struct {
		User struct {
			ID       string `json:"id"`
			TenantID string `json:"tenantId"`
		} `json:"user"`
		LastMessageReadDateTime string `json:"lastMessageReadDateTime"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || payload.User.ID == "" {
		return violationResponse(rec, "graph-contract", "chat user action requires user.id")
	}
	if payload.User.ID != s.opts.Owner.ID {
		return response{status: 403, body: graphError("Forbidden", "can only act for the signed-in user")}
	}
	if payload.LastMessageReadDateTime != "" {
		if _, err := time.Parse(time.RFC3339Nano, payload.LastMessageReadDateTime); err != nil {
			return violationResponse(rec, "graph-contract", "lastMessageReadDateTime is not ISO 8601")
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, resp := s.memberChatLocked(route.chatID)
	if c == nil {
		return resp
	}
	if strings.HasSuffix(route.name, "unhideForUser") {
		c.Hidden = false
	} else {
		c.UnreadMark++
	}
	return response{status: 204}
}

// ---------------------------------------------------------------------------
// Messages
