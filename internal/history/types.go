package history

import (
	"strings"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/agent/session"
)

type Project struct {
	Key      string
	Path     string
	Sessions []Session
}

type Session struct {
	SessionID       string
	ParentSessionID string
	ParentPath      string
	ThreadName      string
	Summary         string
	FirstPrompt     string
	MessageCount    int
	CreatedAt       time.Time
	ModifiedAt      time.Time
	ProjectPath     string
	FilePath        string
	FileSize        int64
	Children        []ChildSession
}

func (s Session) Identity() session.SessionID {
	return session.SessionID{Path: s.FilePath, HeaderID: s.SessionID}
}

type ChildSession Session

func (s ChildSession) AsSession(project string) Session {
	opened := Session(s)
	if opened.ProjectPath == "" {
		opened.ProjectPath = project
	}
	return opened
}

func (s Session) DisplayTitle() string {
	for _, title := range [...]string{s.ThreadName, s.Summary, s.FirstPrompt, s.SessionID} {
		if text := strings.Join(strings.Fields(title), " "); text != "" {
			return text
		}
	}
	return "untitled"
}
