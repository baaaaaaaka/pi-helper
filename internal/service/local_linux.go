package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/gofrs/flock"
)

const (
	localReadyTimeout   = 10 * time.Second
	localCommandTimeout = localShutdownTimeout + 5*time.Second
	supervisorReady     = 'R'
	supervisorStopped   = 'S'
)

func (m *Manager) socketPath() string {
	return filepath.Join(m.cfg.StateDir, "supervisor.sock")
}

func (m *Manager) startLocal(ctx context.Context, spec Spec) error {
	running, err := m.localStatus()
	if err != nil {
		return err
	}
	if running {
		return verifySupervisorSocket(m.socketPath())
	}
	ctx, cancel := context.WithTimeout(ctx, localReadyTimeout)
	defer cancel()
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	defer r.Close()
	cmd := exec.Command(spec.Executable, "teams", "service", "supervise", "--state-dir", m.cfg.StateDir, "--ready-fd=3")
	cmd.Dir = spec.WorkingDir
	cmd.Env = append(os.Environ(), environmentEntries(spec.Environment)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.ExtraFiles = []*os.File{w}
	startErr := cmd.Start()
	closeErr := w.Close()
	if startErr != nil {
		return errors.Join(startErr, closeErr)
	}
	if err := errors.Join(closeErr, readReadiness(ctx, r)); err != nil {
		killErr := cmd.Process.Kill()
		if errors.Is(killErr, os.ErrProcessDone) {
			killErr = nil
		}
		return errors.Join(err, killErr, cmd.Wait())
	}
	go cmd.Wait()
	return nil
}

func verifySupervisorSocket(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSocket == 0 {
		return errors.New("pih supervisor control path is not a socket")
	}
	return nil
}

func readReadiness(ctx context.Context, r *os.File) error {
	abort := context.AfterFunc(ctx, func() { _ = r.Close() })
	defer abort()
	var status [1]byte
	if _, err := io.ReadFull(r, status[:]); err != nil {
		return fmt.Errorf("pih local supervisor did not become ready: %w", errors.Join(err, ctx.Err()))
	}
	if status[0] != supervisorReady {
		return errors.New("invalid pih supervisor readiness response")
	}
	return nil
}

func (m *Manager) stopLocal(ctx context.Context) error {
	running, err := m.localStatus()
	if err != nil || !running {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, localCommandTimeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", m.socketPath())
	if err != nil {
		return err
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}
	abort := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer abort()
	var status [1]byte
	if _, err := io.ReadFull(conn, status[:]); err != nil {
		return fmt.Errorf("stop pih local supervisor: %w", err)
	}
	if status[0] != supervisorStopped {
		return errors.New("invalid pih supervisor stop response")
	}
	return nil
}

// Supervise is the local supervisor entry point. The CLI supplies a
// signal-aware context and the write end of the readiness pipe.
func (m *Manager) Supervise(ctx context.Context, ready io.Writer) (err error) {
	if m.cfg.GOOS != "linux" || ready == nil {
		return errors.New("pih local supervisor requires Linux and a readiness pipe")
	}
	lock := flock.New(m.supervisorLockPath())
	locked, err := lock.TryLock()
	if err != nil {
		return err
	}
	if !locked {
		return errors.New("pih local supervisor already running")
	}
	defer func() { err = errors.Join(err, lock.Unlock()) }()
	cfg, err := m.readLocal(ctx)
	if err != nil {
		return err
	}
	log, err := m.openLog()
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, log.file.Close()) }()
	return m.serveLocal(ctx, ready, lock, cfg, log)
}

func (m *Manager) serveLocal(ctx context.Context, ready io.Writer, lock *flock.Flock, cfg localConfig, log io.Writer) error {
	listener, err := listenLocal(m.socketPath())
	if err != nil {
		return err
	}
	if _, err := ready.Write([]byte{supervisorReady}); err != nil {
		return errors.Join(err, listener.Close())
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := make(chan stopRequest, 1)
	go acceptStop(listener, cancel, stop)
	run := func() error { return m.runLocalChild(ctx, cfg.spec, log) }
	runErr := runLocalLoop(ctx, run, log, time.Now, waitForRestart)
	closeErr := listener.Close()
	request := <-stop
	if request.conn == nil {
		return errors.Join(runErr, closeErr, request.err)
	}
	defer request.conn.Close()
	if err := errors.Join(runErr, closeErr, lock.Unlock()); err != nil {
		return err
	}
	if err := request.conn.SetWriteDeadline(time.Now().Add(localCommandTimeout)); err != nil {
		return err
	}
	_, err = request.conn.Write([]byte{supervisorStopped})
	return err
}

func listenLocal(path string) (*net.UnixListener, error) {
	if err := verifySupervisorSocket(path); err == nil {
		if err := removeConfig(path); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0600); err != nil {
		return nil, errors.Join(err, listener.Close())
	}
	return listener, nil
}

type stopRequest struct {
	conn *net.UnixConn
	err  error
}

func acceptStop(listener *net.UnixListener, cancel context.CancelFunc, stopped chan<- stopRequest) {
	conn, err := listener.AcceptUnix()
	if errors.Is(err, net.ErrClosed) {
		err = nil
	}
	stopped <- stopRequest{conn: conn, err: err}
	cancel()
}

func runDaemon(ctx context.Context, spec Spec, output io.Writer) error {
	// Linux sends the parent-death signal when the thread that starts the child exits.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cmd := exec.Command(spec.Executable, daemonArgs()...)
	cmd.Dir = spec.WorkingDir
	cmd.Env = append(append(os.Environ(), environmentEntries(spec.Environment)...), "PIH_SERVICE_MANAGED=1")
	cmd.Stdout, cmd.Stderr = output, output
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Pdeathsig: syscall.SIGKILL}
	cmd.WaitDelay = localShutdownTimeout
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return stopDaemon(cmd, done)
	}
}

func stopDaemon(cmd *exec.Cmd, done <-chan error) error {
	pid := cmd.Process.Pid
	signalErr := syscall.Kill(-pid, syscall.SIGTERM)
	if signalErr != nil && !errors.Is(signalErr, syscall.ESRCH) {
		return signalErr
	}
	timeout := time.NewTimer(localShutdownTimeout)
	defer timeout.Stop()
	select {
	case err := <-done:
		return stopExitError(err)
	case <-timeout.C:
		killErr := syscall.Kill(-pid, syscall.SIGKILL)
		if killErr != nil && !errors.Is(killErr, syscall.ESRCH) {
			return killErr
		}
		return stopExitError(<-done)
	}
}

func stopExitError(err error) error {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return nil
	}
	return err
}
