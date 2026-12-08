package fakegraph

import (
	"net/http"
	"net/url"
	"strings"
)

type routeMatch struct {
	name      string // "METHOD /template"
	path      string
	chatID    string
	messageID string
	meetingID string
	extra     string
}

func templatePath(p string) string {
	parts := strings.Split(p, "/")
	for i := 1; i < len(parts); i++ {
		switch parts[i-1] {
		case "chats":
			if i == 2 {
				parts[i] = "{chat}"
			}
		case "messages":
			if i == 4 && (parts[i] != "replyWithQuote" || len(parts) > 5) {
				parts[i] = "{message}"
			}
		case "onlineMeetings":
			if i == 3 && parts[i] != "createOrGet" {
				parts[i] = "{meeting}"
			}
		case "hostedContents", "items", "shares":
			if i == 6 || i == 4 || i == 2 {
				parts[i] = "{id}"
			}
		}
	}
	return strings.Join(parts, "/")
}

func matchGraphRoute(method, p string) routeMatch {
	m := routeMatch{path: p}
	if dm, ok := drivePathRoute(method, p, m); ok {
		return dm
	}
	path := "/" + strings.Trim(p, "/")
	if strings.HasPrefix(path, "/chats/") {
		return matchChatRoute(method, m, strings.Split(path, "/"))
	}
	route := method + " " + templatePath(path)
	if method != http.MethodPost && path == "/me/onlineMeetings/createOrGet" {
		route = method + " /me/onlineMeetings/{meeting}"
	}
	switch route {
	case "POST /$batch", "POST /search/query", "GET /me", "GET /me/chats",
		"POST /chats", "POST /me/onlineMeetings", "POST /me/onlineMeetings/createOrGet":
		m.name = route
	case "GET /me/onlineMeetings/{meeting}", "PATCH /me/onlineMeetings/{meeting}":
		m.name, m.meetingID = route, strings.Split(path, "/")[3]
	case "GET /me/drive/items/{id}", "GET /me/drive/items/{id}/content":
		m.name, m.extra = route, strings.Split(path, "/")[4]
	case "GET /shares/{id}/driveItem", "GET /shares/{id}/driveItem/content":
		m.name, m.extra = route, strings.Split(path, "/")[2]
	}
	return m
}

func matchChatRoute(method string, m routeMatch, parts []string) routeMatch {
	m.chatID = parts[2]
	route := method + " " + templatePath(strings.Join(parts, "/"))
	if method != http.MethodPost && route == method+" /chats/{chat}/messages/replyWithQuote" {
		route = method + " /chats/{chat}/messages/{message}"
	}
	switch route {
	case "GET /chats/{chat}", "PATCH /chats/{chat}", "GET /chats/{chat}/members",
		"POST /chats/{chat}/unhideForUser", "POST /chats/{chat}/markChatUnreadForUser",
		"GET /chats/{chat}/messages", "POST /chats/{chat}/messages", "POST /chats/{chat}/messages/replyWithQuote":
		m.name = route
	case "GET /chats/{chat}/messages/{message}", "PATCH /chats/{chat}/messages/{message}":
		m.name, m.messageID = route, parts[4]
	case "GET /chats/{chat}/messages/{message}/hostedContents/{id}/$value":
		m.name, m.messageID, m.extra = route, parts[4], parts[6]
	}
	return m
}

func matchLoginRoute(method, p string) routeMatch {
	m := routeMatch{path: p}
	parts := strings.Split(strings.Trim(p, "/"), "/")
	if len(parts) == 4 && parts[1] == "oauth2" && parts[2] == "v2.0" && method == http.MethodPost {
		m.extra = parts[0] // tenant
		switch parts[3] {
		case "token":
			m.name = "POST /{tenant}/oauth2/v2.0/token"
		case "devicecode":
			m.name = "POST /{tenant}/oauth2/v2.0/devicecode"
		}
	}
	return m
}

// ---------------------------------------------------------------------------
// Login

func (s *Server) handleLogin(route routeMatch, r *http.Request, body []byte) response {
	rec := &Request{}
	switch route.name {
	case "POST /{tenant}/oauth2/v2.0/token":
		form, err := url.ParseQuery(string(body))
		if err != nil {
			return violationResponse(rec, "graph-contract", "token request body is not form encoded")
		}
		if route.extra != TenantID {
			return response{status: http.StatusBadRequest, body: map[string]any{"error": "invalid_request", "error_description": "AADSTS90002: Tenant not found."}}
		}
		switch form.Get("grant_type") {
		case "refresh_token":
			s.mu.Lock()
			ok := s.refreshTokens[form.Get("refresh_token")]
			s.mu.Unlock()
			if !ok {
				return response{status: http.StatusBadRequest, body: map[string]any{"error": "invalid_grant", "error_description": "AADSTS70000: refresh token is invalid"}}
			}
			access, refresh := s.IssueTokens("refreshed")
			return response{status: http.StatusOK, body: map[string]any{
				"token_type":    "Bearer",
				"scope":         form.Get("scope"),
				"expires_in":    3600,
				"access_token":  access,
				"refresh_token": refresh,
			}}
		default:
			return response{status: http.StatusBadRequest, violation: &Violation{Kind: "unmodeled", Reason: "token grant_type " + form.Get("grant_type") + " (interactive login) is not supported in E2E"}, body: map[string]any{"error": "unsupported_grant_type"}}
		}
	case "POST /{tenant}/oauth2/v2.0/devicecode":
		return response{status: http.StatusBadRequest, violation: &Violation{Kind: "unmodeled", Reason: "device-code login attempted; E2E tokens must come from the cache"}, body: map[string]any{"error": "invalid_request"}}
	}
	return response{status: http.StatusNotFound, violation: &Violation{Kind: "unmodeled", Reason: "unknown login endpoint"}, body: map[string]any{"error": "not_found"}}
}

// ---------------------------------------------------------------------------
// Graph handlers

func (s *Server) handleGraph(route routeMatch, q url.Values, body []byte, rec *Request) response {
	switch {
	case strings.Contains(route.name, "/drive"), strings.Contains(route.name, "/shares"):
		return s.handleDrive(route, q, body, rec)
	case strings.Contains(route.name, "/onlineMeetings"):
		return s.handleMeetings(route, q, body, rec)
	case strings.Contains(route.name, "/messages"):
		return s.handleMessages(route, q, body, rec)
	case strings.Contains(route.name, "/chats") && route.name != "GET /me/chats":
		return s.handleChats(route, q, body, rec)
	case route.name == "POST /$batch":
		return s.readBatch(body, rec)
	case route.name == "POST /search/query":
		return s.searchMessages(body, rec)
	case route.name == "GET /me":
		if v := checkSelect(q, "id", "displayName", "userPrincipalName", "mail", "givenName", "surname", "jobTitle", "officeLocation"); v != "" {
			return violationResponse(rec, "graph-contract", v)
		}
		owner := s.opts.Owner
		return response{status: 200, body: map[string]any{
			"@odata.context":    "https://graph.microsoft.com/v1.0/$metadata#users/$entity",
			"id":                owner.ID,
			"displayName":       owner.DisplayName,
			"userPrincipalName": owner.UserPrincipalName,
		}}
	case route.name == "GET /me/chats":
		return s.listChats(q, rec)
	}
	return violationResponse(rec, "unmodeled", "route "+route.name+" not implemented")
}

func (s *Server) handleDrive(route routeMatch, q url.Values, body []byte, rec *Request) response {
	switch route.name {
	case "PUT /me/drive/root:/{path}:/content":
		return s.drivePutContent(route, q, body, rec)
	case "POST /me/drive/root:/{path}:/createUploadSession":
		return s.driveCreateUploadSession(route, q, body, rec)
	case "GET /me/drive/items/{id}":
		return s.driveGetItem(route.extra, false, q, rec)
	case "GET /me/drive/items/{id}/content":
		return s.driveGetItem(route.extra, true, q, rec)
	case "GET /shares/{id}/driveItem":
		if v := checkSelect(q, "id", "name", "size", "eTag", "webUrl", "webDavUrl", "file"); v != "" {
			return violationResponse(rec, "graph-contract", v)
		}
		return s.shareItem(route, false, rec)
	case "GET /shares/{id}/driveItem/content":
		return s.shareItem(route, true, rec)
	}
	return violationResponse(rec, "unmodeled", "route "+route.name+" not implemented")
}

func (s *Server) handleMeetings(route routeMatch, q url.Values, body []byte, rec *Request) response {
	switch route.name {
	case "POST /me/onlineMeetings":
		if len(q) > 0 {
			return violationResponse(rec, "graph-contract", "POST /me/onlineMeetings takes no query options")
		}
		return s.createMeeting(body, rec, false)
	case "POST /me/onlineMeetings/createOrGet":
		if len(q) > 0 {
			return violationResponse(rec, "graph-contract", "createOrGet takes no query options")
		}
		return s.createMeeting(body, rec, true)
	case "GET /me/onlineMeetings/{meeting}":
		if v := checkSelect(q, "id", "subject", "joinWebUrl", "startDateTime", "endDateTime", "expiryDateTime", "chatInfo", "externalId", "participants", "creationDateTime"); v != "" {
			return violationResponse(rec, "graph-contract", v)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		mt := s.meetings[route.meetingID]
		if mt == nil {
			return response{status: 404, body: graphError("NotFound", "meeting not found")}
		}
		return response{status: 200, body: mt.toGraph()}
	case "PATCH /me/onlineMeetings/{meeting}":
		if len(q) > 0 {
			return violationResponse(rec, "graph-contract", "PATCH onlineMeeting takes no query options")
		}
		return s.patchMeeting(route.meetingID, body, rec)
	}
	return violationResponse(rec, "unmodeled", "route "+route.name+" not implemented")
}

func (s *Server) handleChats(route routeMatch, q url.Values, body []byte, rec *Request) response {
	switch route.name {
	case "POST /chats":
		if len(q) > 0 {
			return violationResponse(rec, "graph-contract", "POST /chats takes no query options")
		}
		return s.createGroupChat(body, rec)
	case "GET /chats/{chat}":
		if v := checkSelect(q, "id", "topic", "chatType", "webUrl", "createdDateTime", "lastUpdatedDateTime", "tenantId", "onlineMeetingInfo", "viewpoint"); v != "" {
			return violationResponse(rec, "graph-contract", v)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		c, resp := s.memberChatLocked(route.chatID)
		if c == nil {
			return resp
		}
		return response{status: 200, body: c.toGraph(TenantID)}
	case "PATCH /chats/{chat}":
		if len(q) > 0 {
			return violationResponse(rec, "graph-contract", "PATCH chat takes no query options")
		}
		return s.patchChat(route.chatID, body, rec)
	case "GET /chats/{chat}/members":
		if len(q) > 0 {
			return violationResponse(rec, "unmodeled", "query options on chat members are not modelled")
		}
		return s.listMembers(route.chatID)
	case "POST /chats/{chat}/unhideForUser", "POST /chats/{chat}/markChatUnreadForUser":
		if len(q) > 0 {
			return violationResponse(rec, "graph-contract", "chat actions take no query options")
		}
		return s.chatUserAction(route, body, rec)
	}
	return violationResponse(rec, "unmodeled", "route "+route.name+" not implemented")
}

func (s *Server) handleMessages(route routeMatch, q url.Values, body []byte, rec *Request) response {
	switch route.name {
	case "GET /chats/{chat}/messages":
		return s.listMessages(route.chatID, q, rec)
	case "POST /chats/{chat}/messages":
		if len(q) > 0 {
			return violationResponse(rec, "graph-contract", "POST message takes no query options")
		}
		return s.postMessage(route.chatID, body, rec, false)
	case "POST /chats/{chat}/messages/replyWithQuote":
		if len(q) > 0 {
			return violationResponse(rec, "graph-contract", "replyWithQuote takes no query options")
		}
		return s.postMessage(route.chatID, body, rec, true)
	case "GET /chats/{chat}/messages/{message}":
		if len(q) > 0 {
			return violationResponse(rec, "graph-contract", "GET message: unsupported query options "+keys(q))
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		c, resp := s.memberChatLocked(route.chatID)
		if c == nil {
			return resp
		}
		for _, m := range c.Messages {
			if m.ID == route.messageID {
				return response{status: 200, body: m.toGraph()}
			}
		}
		return response{status: 404, body: graphError("NotFound", "message not found")}
	case "PATCH /chats/{chat}/messages/{message}":
		if len(q) > 0 {
			return violationResponse(rec, "graph-contract", "PATCH message takes no query options")
		}
		return s.patchMessage(route.chatID, route.messageID, body, rec)
	case "GET /chats/{chat}/messages/{message}/hostedContents/{id}/$value":
		return s.hostedContent(route)
	}
	return violationResponse(rec, "unmodeled", "route "+route.name+" not implemented")
}
