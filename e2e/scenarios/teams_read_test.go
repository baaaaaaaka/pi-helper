package scenarios

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/e2e/fakegraph"
	"github.com/baaaaaaaka/pi-helper/e2e/harness"
)

// cxp entry/teams_read_test.go
// These response views describe the public CLI JSON contract independently
// of product types. E2E tests reach the product only through its executable.
type teamsReadCLIResponse struct {
	Version  int `json:"version"`
	Messages []struct {
		Text        string `json:"text"`
		Attachments []struct {
			Ref string `json:"ref"`
		} `json:"attachments"`
	} `json:"messages"`
	Ranges []struct {
		NextCursor string `json:"next_cursor"`
	} `json:"ranges"`
	Usage struct {
		Requests int `json:"requests"`
	} `json:"usage"`
}
type teamsSearchCLIResponse struct {
	Version int `json:"version"`
	Hits    []struct {
		Ref string `json:"ref"`
	} `json:"hits"`
	NextCursor string `json:"next_cursor"`
}

func TestTeamsReadSearchFetchWithoutHelper(t *testing.T) {
	harness.Parallel(t)
	s := newScenario(t, "entry", "TEAMS-READ", harness.Options{Guarantees: []string{"UX:附录A/服务与运维"}, NoStart: true, Title: "read, search and fetch through the production CLI without acquiring helper state", Budget: 90 * time.Second, Golden: harness.GoldenOptions{Skip: "assert exact structured read results, file bytes and read-only network operations; no helper rendering is involved"}})
	fixture := seedTeamsRead(s)
	checkTeamsWindows(s, fixture)
	checkTeamsSearch(s)
	checkTeamsFetch(s, fixture)
	checkNoTeamsWrite(s)
}

type teamsReadFixture struct {
	chat, first, file, image string
}

func seedTeamsRead(s *scenario) teamsReadFixture {
	s.T.Helper()
	chat := s.Graph.SeedChat("19:read-test@thread.v2", "Existing discussion")
	first, err := s.Graph.PostHTMLAsUser(chat.ID, `<p>needle <a href="https://example.com/definition">任务说明</a></p>`)
	testOK(s.T, err)
	file, err := s.Graph.PostFileAsUser(chat.ID, "needle file", "a.txt", []byte("exact file bytes"))
	testOK(s.T, err)
	image, err := s.Graph.PostImageAsUser(chat.ID, "needle image", []byte("exact image bytes"))
	testOK(s.T, err)
	return teamsReadFixture{chat: chat.ID, first: first.ID, file: file.ID, image: image.ID}
}

func (f teamsReadFixture) link(id string) string {
	return "https://teams.microsoft.com/l/message/" + f.chat + "/" + id + "?context=%7B%22contextType%22%3A%22chat%22%7D"
}

func readTeamsCLI(s *scenario, args ...string) teamsReadCLIResponse {
	s.T.Helper()
	res := s.RunCLIAs(20*time.Second, harness.CLIAs{Poll: true}, append([]string{"teams", "read"}, args...)...)
	if res.Code != 0 {
		s.T.Fatalf("read failed: %s", res.Combined)
	}
	var out teamsReadCLIResponse
	if err := json.Unmarshal([]byte(res.Stdout), &out); err != nil || out.Version != 1 {
		s.T.Fatalf("invalid read JSON: %v %s", err, res.Combined)
	}
	return out
}

func checkTeamsWindows(s *scenario, f teamsReadFixture) {
	s.T.Helper()
	direct := readTeamsCLI(s, f.link(f.first), "--json")
	s.Check("named link is visible in the linked message", len(direct.Messages) == 1 && strings.Contains(direct.Messages[0].Text, "任务说明: https://example.com/definition"), "one message with its named URL", fmt.Sprint(len(direct.Messages)))
	windows := readTeamsCLI(s, f.link(f.file), "--before", "1", "--latest", "3", "--json")
	s.Check("explicit overlapping windows share messages", len(windows.Messages) == 3 && len(windows.Ranges) == 3, "3 unique messages in 3 explicit ranges", fmt.Sprintf("%d messages, %d ranges", len(windows.Messages), len(windows.Ranges)))
	paged := readTeamsCLI(s, "https://teams.microsoft.com/l/chat/"+f.chat+"/0", "--latest", "3", "--max-messages", "1", "--json")
	if len(paged.Ranges) != 1 || paged.Ranges[0].NextCursor == "" {
		s.T.Fatalf("no range cursor %+v", paged)
	}
	rest := readTeamsCLI(s, "--cursor", paged.Ranges[0].NextCursor, "--json")
	s.Check("page budget resumes without losing messages", len(paged.Messages) == 1 && len(rest.Messages) == 2, "1 then 2 messages", fmt.Sprintf("%d then %d", len(paged.Messages), len(rest.Messages)))
}

func checkTeamsSearch(s *scenario) {
	s.T.Helper()
	found := s.RunCLIAs(20*time.Second, harness.CLIAs{Poll: true}, "teams", "search", "needle", "--limit", "2", "--json")
	var search teamsSearchCLIResponse
	if found.Code != 0 || json.Unmarshal([]byte(found.Stdout), &search) != nil || search.Version != 1 || len(search.Hits) != 2 {
		s.T.Fatalf("search failed %s", found.Combined)
	}
	precise := readTeamsCLI(s, search.Hits[0].Ref, search.Hits[1].Ref, "--json")
	s.Check("search candidates return to original messages in one batch", len(precise.Messages) == 2 && precise.Usage.Requests == 2, "2 messages; 2 logical requests", fmt.Sprintf("%d messages; %d requests", len(precise.Messages), precise.Usage.Requests))
	more := s.RunCLIAs(20*time.Second, harness.CLIAs{Poll: true}, "teams", "search", "--cursor", search.NextCursor, "--json")
	var last teamsSearchCLIResponse
	if more.Code != 0 || json.Unmarshal([]byte(more.Stdout), &last) != nil || last.Version != 1 || len(last.Hits) != 1 {
		s.T.Fatalf("search paging failed %s", more.Combined)
	}
}

func checkTeamsFetch(s *scenario, f teamsReadFixture) {
	s.T.Helper()
	for _, item := range []struct{ id, body string }{{f.file, "exact file bytes"}, {f.image, "exact image bytes"}} {
		original := readTeamsCLI(s, f.link(item.id), "--json")
		if len(original.Messages) != 1 || len(original.Messages[0].Attachments) != 1 {
			s.T.Fatalf("missing attachment %+v", original)
		}
		dst := filepath.Join(s.Env.Home, item.id+".download")
		args := []string{"teams", "fetch", original.Messages[0].Attachments[0].Ref, "--output", dst, "--json"}
		res := s.RunCLIAs(20*time.Second, harness.CLIAs{Poll: true}, args...)
		got, e := readDocument(dst)
		s.Check("download exact bytes "+item.id, res.Code == 0 && e == nil && got == item.body, "successful exact bytes", fmt.Sprintf("exit %d; bytes %d; %v", res.Code, len(got), e))
		if res.Code != 0 {
			s.T.Fatal(res.Combined)
		}
		again := s.RunCLIAs(20*time.Second, harness.CLIAs{Poll: true}, args...)
		if again.Code == 0 {
			s.T.Fatal("fetch overwrote an existing target")
		}
	}
}

func checkNoTeamsWrite(s *scenario) {
	var mutations []string
	for _, req := range s.Graph.Requests(fakegraph.RequestFilter{}) {
		if req.Host == "graph.microsoft.com" && req.Method != "GET" && req.Route != "POST /search/query" && req.Route != "POST /$batch" {
			mutations = append(mutations, req.Route)
		}
	}
	s.Check("CLI reads never send Teams mutations", len(mutations) == 0, "no message/chat/file mutations", fmt.Sprint(mutations))
	s.Check("no helper process needed", !s.SUT.Running(), "helper never started", fmt.Sprint(s.SUT.Running()))
}
