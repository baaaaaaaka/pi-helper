package harness

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// ServiceRestartDelay is how long ProcessSUT, acting as the SUT's service
// supervisor, waits before starting the replacement instance after an exit
// with ServiceRestartExitCode (like systemd's RestartSec).
const ServiceRestartDelay = 500 * time.Millisecond

// ProcessSpec describes a subprocess SUT for ProcessSUT.
type ProcessSpec struct {
	// Name is the adapter name; instance tags are "<Name>-<n>".
	Name string
	// Binary is the executable to run, with Args.
	Binary string
	Args   []string
	// Dir is the working directory (default: the scenario HOME).
	Dir string
	// Env returns the complete environment of the instance tagged tag.
	Env             func(tag string) []string
	Now             func() time.Time
	ScheduleRestart func(func())
	ObserveLine     func(string)
}

// ProcessSUT is the harness-side runner shared by subprocess adapters. It
// implements the SUT lifecycle for one executable:
//
//   - Start runs a new instance (tag "<Name>-<n>") in its own process group
//     and captures its combined output.
//   - Stop sends SIGTERM and waits for the exit; Crash sends SIGKILL to the
//     instance process only (its children see their pipes close).
//   - Restart is Stop + Start.
//   - Service restarts: an instance that exits on its own with
//     ServiceRestartExitCode is replaced, after ServiceRestartDelay, by a new
//     instance on the same state, unless the harness started, stopped or
//     crashed the SUT in the meantime. While the replacement is pending the
//     SUT counts as running, and that exit is not an ExitErr.
//
// Adapters embed it and add their own environment and extras.
type ProcessSUT struct {
	spec ProcessSpec

	mu         sync.Mutex
	out        lockedBuffer
	generation int
	intent     int // bumped by every harness Start/Stop/Crash
	pending    bool
	restarts   int
	cur        *procInstance
	all        []*procInstance
}

type procInstance struct {
	tag        string
	cmd        *exec.Cmd
	done       chan struct{}
	err        error
	started    time.Time
	exited     time.Time
	how        string      // "stop", "crash", "stacks" when ended by the harness
	signaled   atomic.Bool // stopped or killed by the harness on purpose
	supervised atomic.Bool // exited asking for a service restart
}

// InstanceRecord is the life of one SUT instance, for the invariants.
type InstanceRecord struct {
	Tag     string
	Pid     int
	Started time.Time
	// Exited is zero while the instance runs.
	Exited time.Time
	// How ended it: "stop" (SIGTERM by the harness), "crash" (SIGKILL),
	// "stacks" (SIGQUIT), "service-restart" (exit 75) or "self" (any other
	// exit of its own); "" while running.
	How string
	// ExitErr is the wait error ("" = exit status 0).
	ExitErr string
	CPU     time.Duration
}

// Instances returns every instance this runner started, in start order.
func (s *ProcessSUT) Instances() []InstanceRecord {
	s.mu.Lock()
	all := append([]*procInstance(nil), s.all...)
	hows := make([]string, len(all))
	for i, in := range all {
		hows[i] = in.how
	}
	s.mu.Unlock()
	out := make([]InstanceRecord, 0, len(all))
	for i, in := range all {
		r := InstanceRecord{Tag: in.tag, Started: in.started}
		if in.cmd.Process != nil {
			r.Pid = in.cmd.Process.Pid
		}
		select {
		case <-in.done:
			r.Exited, r.How = in.exited, hows[i]
			if r.How == "" {
				r.How = "self"
				if in.supervised.Load() {
					r.How = "service-restart"
				}
			}
			if in.err != nil {
				r.ExitErr = in.err.Error()
			}
			r.CPU = in.cmd.ProcessState.UserTime() + in.cmd.ProcessState.SystemTime()
		default:
			r.CPU = procCPUTime(r.Pid)
		}
		out = append(out, r)
	}
	return out
}

// NewProcessSUT returns a runner for spec.
func NewProcessSUT(cfg SUTConfig, spec ProcessSpec) *ProcessSUT {
	if spec.Dir == "" && cfg.Env != nil {
		spec.Dir = cfg.Env.Home
	}
	if spec.Now == nil {
		spec.Now = time.Now
	}
	if spec.ScheduleRestart == nil {
		spec.ScheduleRestart = func(restart func()) { time.AfterFunc(ServiceRestartDelay, restart) }
	}
	return &ProcessSUT{spec: spec}
}

// Name implements SUT.
func (s *ProcessSUT) Name() string { return s.spec.Name }

// Instance implements SUT.
func (s *ProcessSUT) Instance() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur == nil {
		return ""
	}
	return s.cur.tag
}

// Output implements SUT.
func (s *ProcessSUT) Output() string { return s.out.String() }

// PID is the process id of the running helper (0 when none).
func (s *ProcessSUT) PID() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur == nil || s.cur.cmd == nil || s.cur.cmd.Process == nil {
		return 0
	}
	return s.cur.cmd.Process.Pid
}

// ServiceRestarts is the number of service restarts the runner performed.
func (s *ProcessSUT) ServiceRestarts() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.restarts
}

// Running implements SUT. A pending service restart counts as running.
func (s *ProcessSUT) Running() bool {
	s.mu.Lock()
	cur, pending := s.cur, s.pending
	s.mu.Unlock()
	if pending {
		return true
	}
	if cur == nil {
		return false
	}
	select {
	case <-cur.done:
		return false
	default:
		return true
	}
}

// ExitErr implements SUT. Exits caused by Stop or Crash, and service-restart
// exits, are not errors.
func (s *ProcessSUT) ExitErr() error {
	s.mu.Lock()
	cur := s.cur
	s.mu.Unlock()
	if cur == nil {
		return nil
	}
	select {
	case <-cur.done:
		if cur.signaled.Load() || cur.supervised.Load() {
			return nil
		}
		return cur.err
	default:
		return nil
	}
}

// Pid is the current instance's process id (0 when not running).
func (s *ProcessSUT) Pid() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cur == nil || s.cur.cmd.Process == nil {
		return 0
	}
	select {
	case <-s.cur.done:
		return 0
	default:
		return s.cur.cmd.Process.Pid
	}
}

// TotalCPUTime is the user+system CPU time of every instance so far.
func (s *ProcessSUT) TotalCPUTime() time.Duration {
	var d time.Duration
	for _, r := range s.Instances() {
		d += r.CPU
	}
	return d
}

// CPUTime is the user+system CPU time of the current instance: read from
// /proc while it runs (Linux), from its exit status once it exited.
func (s *ProcessSUT) CPUTime() time.Duration {
	s.mu.Lock()
	cur := s.cur
	s.mu.Unlock()
	if cur == nil || cur.cmd.Process == nil {
		return 0
	}
	select {
	case <-cur.done:
		return cur.cmd.ProcessState.UserTime() + cur.cmd.ProcessState.SystemTime()
	default:
	}
	return procCPUTime(cur.cmd.Process.Pid)
}

// procCPUTime reads utime+stime from /proc/<pid>/stat (USER_HZ = 100 on
// every Linux the suite runs on).
func procCPUTime(pid int) time.Duration {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0
	}
	// Fields after the parenthesised command name; utime and stime are
	// fields 14 and 15 overall, i.e. 12 and 13 after the name.
	rest := string(data)
	if i := strings.LastIndexByte(rest, ')'); i >= 0 {
		rest = rest[i+1:]
	}
	f := strings.Fields(rest)
	if len(f) < 13 {
		return 0
	}
	ut, _ := strconv.ParseInt(f[11], 10, 64)
	st, _ := strconv.ParseInt(f[12], 10, 64)
	return time.Duration(ut+st) * 10 * time.Millisecond
}

// Start implements SUT.
func (s *ProcessSUT) Start(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	s.intent++
	s.pending = false
	defer s.mu.Unlock()
	return s.startLocked()
}

func (s *ProcessSUT) startLocked() error {
	if cur := s.cur; cur != nil {
		select {
		case <-cur.done:
		default:
			return fmt.Errorf("%s: already running", s.spec.Name)
		}
	}
	if s.generation == maxProcessInstances {
		return errors.New("SUT instance limit reached")
	}
	s.generation++
	tag := fmt.Sprintf("%s-%d", s.spec.Name, s.generation)
	fmt.Fprintf(&s.out, "=== e2e: starting %s ===\n", tag)

	cmd := exec.Command(s.spec.Binary, s.spec.Args...)
	// Shared native backends survive a helper crash until the next helper
	// reconciles their PID records. They can still hold inherited log pipes;
	// do not wait for their EOF before allowing that recovery to start.
	cmd.WaitDelay = time.Second
	if s.spec.Env != nil {
		cmd.Env = s.spec.Env(tag)
	}
	cmd.Dir = s.spec.Dir
	setProcessGroup(cmd)
	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = pw
	if err := cmd.Start(); err != nil {
		_ = pw.Close()
		return fmt.Errorf("start %s: %w", s.spec.Binary, err)
	}
	inst := &procInstance{tag: tag, cmd: cmd, done: make(chan struct{}), started: s.spec.Now()}
	s.cur = inst
	s.all = append(s.all, inst)
	scanned := make(chan struct{})
	go func() {
		defer close(scanned)
		s.scan(pr)
	}()
	go s.waitInstance(inst, pw, scanned)
	return nil
}

const maxProcessInstances = 1024

func (s *ProcessSUT) waitInstance(inst *procInstance, pw *io.PipeWriter, scanned <-chan struct{}) {
	err := inst.cmd.Wait()
	inst.exited = s.spec.Now()
	if closeErr := pw.Close(); closeErr != nil {
		fmt.Fprintf(&s.out, "close %s log: %v\n", inst.tag, closeErr)
	}
	<-scanned
	inst.err = err
	var exitErr *exec.ExitError
	s.mu.Lock()
	restart := s.cur == inst && !inst.signaled.Load() && errors.As(err, &exitErr) && exitErr.ExitCode() == ServiceRestartExitCode
	want := s.intent
	if restart {
		inst.supervised.Store(true)
		s.pending = true
	}
	fmt.Fprintf(&s.out, "=== e2e: %s exited: %v ===\n", inst.tag, err)
	close(inst.done)
	s.mu.Unlock()
	if restart {
		s.spec.ScheduleRestart(func() { s.serviceRestart(want, inst.tag) })
	}
}

func (s *ProcessSUT) serviceRestart(intent int, tag string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.intent != intent || !s.pending {
		return
	}
	s.pending = false
	s.restarts++
	if err := s.startLocked(); err != nil {
		fmt.Fprintf(&s.out, "=== e2e: service restart after %s failed: %v ===\n", tag, err)
	}
}

func (s *ProcessSUT) scan(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		line := sc.Text()
		fmt.Fprintln(&s.out, line)
		if s.spec.ObserveLine != nil {
			s.spec.ObserveLine(line)
		}
	}
	_, _ = io.Copy(io.Discard, r)
}

// Stop implements SUT.
func (s *ProcessSUT) Stop(ctx context.Context) error { return s.signal(ctx, syscall.SIGTERM) }

// Crash implements SUT.
func (s *ProcessSUT) Crash(ctx context.Context) error { return s.signal(ctx, syscall.SIGKILL) }

func (s *ProcessSUT) signal(ctx context.Context, sig syscall.Signal) error {
	s.mu.Lock()
	s.intent++ // cancels a pending service restart
	s.pending = false
	inst := s.cur
	if inst == nil {
		s.mu.Unlock()
		return nil
	}
	select {
	case <-inst.done:
		s.mu.Unlock()
		return nil
	default:
	}
	inst.signaled.Store(true)
	s.mu.Unlock()
	verb, how := "stopping", "stop"
	switch sig {
	case syscall.SIGKILL:
		verb, how = "crashing (SIGKILL)", "crash"
	case syscall.SIGQUIT:
		verb, how = "dumping stacks (SIGQUIT)", "stacks"
	}
	s.mu.Lock()
	inst.how = how
	s.mu.Unlock()
	fmt.Fprintf(&s.out, "=== e2e: %s %s ===\n", verb, inst.tag)
	if err := inst.cmd.Process.Signal(sig); err != nil && !errors.Is(err, os.ErrProcessDone) {
		return err
	}
	select {
	case <-inst.done:
	case <-ctx.Done():
		_ = inst.cmd.Process.Kill()
		<-inst.done
		return fmt.Errorf("%s: %s did not exit after %v: %w", s.spec.Name, inst.tag, sig, ctx.Err())
	}
	return nil
}

// DumpStacks makes the instance print every goroutine (SIGQUIT) and exit,
// and returns what it wrote from then on. It is a debugging aid: the SUT is
// gone afterwards.
func (s *ProcessSUT) DumpStacks(ctx context.Context) string {
	mark := s.out.mark()
	if err := s.signal(ctx, syscall.SIGQUIT); err != nil {
		return err.Error()
	}
	return s.out.after(mark)
}

// Restart implements SUT.
func (s *ProcessSUT) Restart(ctx context.Context) error {
	if err := s.Stop(ctx); err != nil {
		return err
	}
	return s.Start(ctx)
}

const maxProcessOutputBytes = 4 << 20

type lockedBuffer struct {
	total int64
	mu    sync.Mutex
	buf   bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	b.total += int64(n)
	if n >= maxProcessOutputBytes {
		b.buf.Reset()
		p = p[n-maxProcessOutputBytes:]
	}
	if drop := b.buf.Len() + len(p) - maxProcessOutputBytes; drop > 0 {
		b.buf.Next(drop)
	}
	_, err := b.buf.Write(p)
	return n, err
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.total > int64(b.buf.Len()) {
		return "…(process output truncated)\n" + b.buf.String()
	}
	return b.buf.String()
}

func (b *lockedBuffer) mark() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.total
}

func (b *lockedBuffer) after(mark int64) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	offset := max(0, mark-(b.total-int64(b.buf.Len())))
	return string(b.buf.Bytes()[offset:])
}
