package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const maxProcessMetadata = 1 << 20
const processObservationInterval = 100 * time.Millisecond
const maxProcEntries = 65_536

func procEntries() ([]os.DirEntry, error) {
	f, err := os.Open("/proc")
	if err != nil {
		return nil, err
	}
	entries, readErr := f.ReadDir(maxProcEntries)
	closeErr := f.Close()
	if readErr != nil {
		return nil, readErr
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if len(entries) == maxProcEntries {
		return nil, fmt.Errorf("process fixture limit reached")
	}
	return entries, nil
}

// scenarioProcesses lists the processes whose HOME is the scenario home
// (pih, its Pi hosts and shells), except this test process.
func (s *Scenario) scenarioProcesses() map[int]string {
	out := map[int]string{}
	ents, err := procEntries()
	if err != nil {
		if !os.IsNotExist(err) {
			s.T.Errorf("read process directory: %v", err)
		}
		return out
	}
	want := "HOME=" + s.Env.Home + "\x00"
	self := os.Getpid()
	for _, e := range ents {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == self {
			continue
		}
		env, err := readLimitedFile(filepath.Join("/proc", e.Name(), "environ"), maxProcessMetadata)
		if err != nil || !strings.Contains("\x00"+string(env), "\x00"+want) {
			continue
		}
		stat, _ := readLimitedFile(filepath.Join("/proc", e.Name(), "stat"), maxProcessMetadata)
		if i := strings.LastIndexByte(string(stat), ')'); i >= 0 {
			if f := strings.Fields(string(stat)[i+1:]); len(f) > 0 && f[0] == "Z" {
				continue // a zombie is gone, only not reaped yet
			}
		}
		cmd, _ := readLimitedFile(filepath.Join("/proc", e.Name(), "cmdline"), maxProcessMetadata)
		out[pid] = strings.TrimSpace(strings.ReplaceAll(string(cmd), "\x00", " "))
	}
	return out
}

func (s *Scenario) waitScenarioProcesses(d time.Duration) []string {
	deadline := s.now().Add(d)
	for {
		procs := s.scenarioProcesses()
		if len(procs) == 0 {
			return nil
		}
		if !s.now().Before(deadline) {
			var out []string
			for pid, cmd := range procs {
				n := s.newNormalizer()
				out = append(out, fmt.Sprintf("pid %d: %s", pid, n.norm(cmd)))
			}
			sort.Strings(out)
			return out
		}
		if !s.wait(processObservationInterval) {
			return []string{"process observation canceled"}
		}
	}
}

func (s *Scenario) killScenarioProcesses() {
	for pid := range s.scenarioProcesses() {
		killPID(pid)
	}
}
