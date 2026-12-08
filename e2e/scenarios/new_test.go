package scenarios

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp dashboard/new_test.go
func TestNewAndMkdir(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "dashboard", "NEW-MKDIR", harness.Options{
		Guarantees: []string{"F-CTL-4", "F-CTL-7"},
		Title:      "mkdir, the path hint, new with ~ and a missing directory, bare new in the opened workspace, new --model",
		Budget:     3 * time.Minute,
		NoStart:    true,
	})
	ws := s.Env.WorkDir(t, "opened")
	seedLocalSession(s, 1, ws, dashboardFixtureTime(), "Old work in the opened workspace", "Old work done")

	s.StartSUT()
	control := readyControlChat(s)
	mode := func(dir string) string {
		st, err := os.Stat(dir)
		if err != nil {
			return err.Error()
		}
		return fmt.Sprintf("%v %o", st.IsDir(), st.Mode().Perm())
	}

	made := filepath.Join(s.Env.Home, "made-by-mkdir")
	expectCommand(s, control.ID, "mkdir ~/made-by-mkdir", "Directory is ready: "+made)
	s.Check("`mkdir` creates the directory 0700", mode(made) == "true 700", "true 700", mode(made))
	expectCommand(s, control.ID, "./some/project", "📁 Detected path: ./some/project Choose one: new ./some/project - create a 💬 Work chat there mkdir ./some/project - only create the directory")
	expectCommand(s, control.ID, "new", "usage: new <directory>; after opening a workspace from projects, you can also send new")

	fresh := filepath.Join(s.Env.Home, "fresh-proj")
	before := knownChats(s)
	expectCommand(s, control.ID, "new ~/fresh-proj", "✅ Work chat created: s001")
	chat1 := waitNewWorkChat(s, before, "the chat in the missing directory")
	s.Check("`new` creates the missing directory 0700", mode(fresh) == "true 700", "true 700", mode(fresh))
	_, ok := s.WaitSUTMessage(chat1.ID, "Working directory: "+fresh, commandLimit)
	s.Check("its chat works in that directory", ok, fresh, strings.Join(s.Transcript(chat1.ID, 3), " | "))

	expectCommand(s, control.ID, "p", "📁 Workspaces Reply with a number to open a workspace.")
	expectCommand(s, control.ID, "1", "Reply with a number to continue a session in Teams.")
	before = knownChats(s)
	expectCommand(s, control.ID, "new", "✅ Work chat created: s002")
	chat2 := waitNewWorkChat(s, before, "the chat in the opened workspace")
	_, ok = s.WaitSUTMessage(chat2.ID, "Working directory: "+ws, commandLimit)
	s.Check("bare `new` uses the opened workspace", ok, ws, strings.Join(s.Transcript(chat2.ID, 3), " | "))

	pinned := s.Env.WorkDir(t, "pinned")
	expectCommand(s, control.ID, "new "+pinned+" --model no-such-model", "unknown model")
	before = knownChats(s)
	expectCommand(s, control.ID, "new "+pinned+" --model fake/probe -- Pinned chat", "✅ Work chat created: s003")
	chat3 := waitNewWorkChat(s, before, "the pinned chat")
	s.Check("`-- <title>` titles the chat", strings.Contains(chat3.Topic, "Pinned chat"), "Pinned chat", chat3.Topic)
	expectCommand(s, control.ID, "d s003", "Model profile: fake/probe")
}

func dashboardFixtureTime() time.Time {
	return time.Date(2026, 10, 1, 9, 0, 0, 0, time.UTC)
}
