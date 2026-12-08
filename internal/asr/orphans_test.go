package asr

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fakeHelper is a helper process that transcribes one voice file, prints
// the llama-server PID, and then exits without Close (or keeps running with
// ASR_HELPER_HOLD), like a helper that is killed or crashes.
func fakeHelper() int {
	lifetime := terminateWithOwner
	if os.Getenv("ASR_HELPER_NO_PDEATHSIG") != "" {
		lifetime = allowOrphan
	}
	var mf Manifest
	if err := json.Unmarshal([]byte(os.Getenv("ASR_HELPER_MANIFEST")), &mf); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	m := NewManaged(ManagedConfig{CacheDir: os.Getenv("ASR_HELPER_CACHE"), Manifest: &mf, LoadTimeout: 30 * time.Second, lifetime: lifetime})
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := m.Transcribe(ctx, Request{Path: os.Getenv("ASR_HELPER_VOICE")}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println(m.srv.proc.cmd.Process.Pid, m.srv.url)
	if os.Getenv("ASR_HELPER_HOLD") != "" {
		select {}
	}
	return 0
}

type helperProc struct {
	cmd    *exec.Cmd
	server int
	socket net.Conn
	exited chan struct{}
}

func startFakeHelper(t *testing.T, f *fixture, hold, pdeathsig bool) *helperProc {
	t.Helper()
	bin := filepath.Join(f.dir, exeName("fake-helper"))
	if _, err := os.Stat(bin); err != nil {
		if err := os.WriteFile(bin, self(t), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	mf, _ := json.Marshal(f.manifest)
	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(), "ASR_HELPER_CACHE="+f.cache, "ASR_HELPER_MANIFEST="+string(mf),
		"ASR_HELPER_VOICE="+voiceFile(t, f.dir, "orphan.ogg", "orphan"))
	if hold {
		cmd.Env = append(cmd.Env, "ASR_HELPER_HOLD=1")
	}
	if !pdeathsig {
		cmd.Env = append(cmd.Env, "ASR_HELPER_NO_PDEATHSIG=1")
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	h := &helperProc{cmd: cmd, exited: make(chan struct{})}
	line, _ := bufio.NewReader(out).ReadString('\n')
	go func() { cmd.Wait(); close(h.exited) }()
	fields := strings.Fields(line)
	if len(fields) != 2 {
		cmd.Process.Kill()
		<-h.exited
		t.Fatalf("fake helper: %q\n%s", line, stderr.String())
	}
	h.server, err = strconv.Atoi(fields[0])
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(fields[1])
	if err != nil {
		t.Fatal(err)
	}
	h.socket, err = net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.socket.Close() })

	t.Cleanup(func() {
		cmd.Process.Kill()
		<-h.exited
		if id, ok := processID(h.server); ok {
			killIfMatches(h.server, id)
		}
	})
	return h
}

func (h *helperProc) kill(t *testing.T) {
	t.Helper()
	h.cmd.Process.Kill()
	<-h.exited
}

func alive(pid int) bool {
	_, ok := processID(pid)
	return ok
}

func (h *helperProc) waitGone(t *testing.T, what string) {
	t.Helper()
	if err := h.socket.SetReadDeadline(time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	var one [1]byte
	if _, err := h.socket.Read(one[:]); err == nil {
		t.Fatalf("%s (pid %d) is still running", what, h.server)
	} else if timeout, ok := err.(net.Error); ok && timeout.Timeout() {
		t.Fatalf("%s (pid %d) did not close its connection: %v", what, h.server, err)
	}
}

func runRecords(t *testing.T, root string) []serverRecord {
	t.Helper()
	db, err := openServerRecords(root)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.page(hostName(), 0)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// A helper that dies without Close must not leave llama-server running.
func TestOrphanedServer(t *testing.T) {
	if _, ok := processID(os.Getpid()); !ok {
		t.Skip("process identity is not implemented on " + runtime.GOOS)
	}

	t.Run("server of a dead helper is stopped by the next helper", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("the kill-on-close job object stops the server with the helper")
		}
		f := newFixture(t, nil)
		h := startFakeHelper(t, f, false, false)
		<-h.exited
		if !alive(h.server) {
			t.Fatal("precondition: without Pdeathsig the server must outlive its helper")
		}
		if n := len(runRecords(t, f.cache)); n != 1 {
			t.Fatalf("%d server records, want 1", n)
		}
		f.managed(t)
		h.waitGone(t, "orphaned llama-server")
		if n := len(runRecords(t, f.cache)); n != 0 {
			t.Fatalf("%d server records left", n)
		}
	})

	t.Run("server of a running helper is left alone", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("the kill-on-close job object stops the server with the helper")
		}
		f := newFixture(t, nil)
		h := startFakeHelper(t, f, true, false)
		m := f.managed(t)
		if _, err := transcribe(t, m, voiceFile(t, f.dir, "mine.ogg", "mine"), nil, time.Minute); err != nil {
			t.Fatal(err)
		}
		if !alive(h.server) {
			t.Fatal("another running helper's server was killed")
		}
		if n := len(runRecords(t, f.cache)); n != 2 {
			t.Fatalf("%d server records, want 2", n)
		}
		h.kill(t)
		m.Close() // stops its own server and removes its record
		f.managed(t)
		h.waitGone(t, "server of the killed helper")
		if n := len(runRecords(t, f.cache)); n != 0 {
			t.Fatalf("%d server records left", n)
		}
	})

	t.Run("recycled PID and other hosts are never killed", func(t *testing.T) {
		f := newFixture(t, nil)
		t.Setenv("ASR_FAKE_CMD", "sleep")
		bystander := exec.Command(fakeCmd(t))
		if err := bystander.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { bystander.Process.Kill(); bystander.Wait() })
		pid := bystander.Process.Pid
		realID, ok := processID(pid)
		if !ok {
			t.Fatal("cannot identify the bystander")
		}
		db, err := openServerRecords(f.cache)
		if err != nil {
			t.Fatal(err)
		}
		const deadOwner = 1 << 30
		for _, rec := range []serverRecord{
			{Host: hostName(), PID: pid, ID: "12345 /old/llama-server", OwnerPID: deadOwner, OwnerID: "x"},
			{Host: "some-other-host", PID: pid, ID: realID, OwnerPID: deadOwner, OwnerID: "x"},
		} {
			if err := db.put(rec); err != nil {
				t.Fatal(err)
			}
		}
		defer db.Close()
		f.managed(t)

		if !alive(pid) {
			t.Fatal("a process that reused a recorded PID was killed")
		}
		if records := runRecords(t, f.cache); len(records) != 0 {
			t.Fatal("stale native record was not removed")
		}
		records, err := db.page("some-other-host", 0)
		if err != nil || len(records) != 1 {
			t.Fatal("another host's native record was removed")
		}

	})

	t.Run("Linux kills the server together with the helper", func(t *testing.T) {
		if runtime.GOOS != "linux" {
			t.Skip("Pdeathsig is Linux-only")
		}
		f := newFixture(t, nil)
		h := startFakeHelper(t, f, true, true)
		h.kill(t)
		h.waitGone(t, "llama-server after its helper was killed")
	})
}
