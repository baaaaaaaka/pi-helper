//go:build linux || darwin

package attach

import (
	"context"
	"errors"
	"io"
	"os"
	"os/signal"
	"syscall"
	"time"

	"golang.org/x/term"
)

// RunTTY relays the controlling terminal and reattaches after job-control resume.
func RunTTY(parent context.Context, open func(context.Context, Size) (Link, error)) (_ Reason, err error) {
	ctx, cancel := signal.NotifyContext(parent, syscall.SIGHUP, syscall.SIGTERM, syscall.SIGINT)
	defer cancel()
	file, err := os.OpenFile("/dev/tty", os.O_RDWR|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	if err := file.SetDeadline(time.Time{}); err != nil {
		return "", err
	}
	console := tty{file: file, fd: int(file.Fd())}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGWINCH)
	defer signal.Stop(signals)
	sizes := make(chan struct{}, 1)
	go forwardResize(ctx, signals, sizes)
	for {
		why, err := console.run(ctx, sizes, open)
		if err != nil || why != Suspended {
			return why, err
		}
		if err := suspendUntilContinued(ctx); err != nil {
			return "", err
		}
	}
}

func suspendUntilContinued(ctx context.Context) error {
	continued := make(chan os.Signal, 1)
	signal.Notify(continued, syscall.SIGCONT)
	defer signal.Stop(continued)
	// A process-directed stop can begin on another thread after Kill returns.
	// Opening a link before continuation lets another client replace it during the stop.
	if err := syscall.Kill(os.Getpid(), syscall.SIGSTOP); err != nil {
		return err
	}
	select {
	case <-continued:
	case <-ctx.Done():
	}
	return ctx.Err()
}

func forwardResize(ctx context.Context, signals <-chan os.Signal, sizes chan<- struct{}) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-signals:
			select {
			case sizes <- struct{}{}:
			default:
			}
		}
	}
}

type tty struct {
	file *os.File
	fd   int
}

func (t tty) run(ctx context.Context, sizes <-chan struct{}, open func(context.Context, Size) (Link, error)) (_ Reason, err error) {
	size, err := t.Size()
	if err != nil {
		return "", err
	}
	conn, err := open(ctx, size)
	if err != nil {
		return "", err
	}
	saved, err := term.MakeRaw(t.fd)
	if err != nil {
		return "", errors.Join(err, conn.Close())
	}
	defer func() { err = errors.Join(err, term.Restore(t.fd, saved)) }()
	return conn.Relay(ctx, t, sizes)
}

func (t tty) Size() (Size, error) {
	columns, rows, err := term.GetSize(t.fd)
	return Size{Columns: columns, Rows: rows}, err
}

func (t tty) Read(ctx context.Context, data []byte) (int, error) {
	return terminalIO(ctx, t.file.SetReadDeadline, func() (int, error) { return t.file.Read(data) })
}

func (t tty) Write(ctx context.Context, data []byte) error {
	n, err := terminalIO(ctx, t.file.SetWriteDeadline, func() (int, error) { return t.file.Write(data) })
	if n != len(data) && err == nil {
		return io.ErrShortWrite
	}
	return err
}

func terminalIO(ctx context.Context, set func(time.Time) error, operation func() (int, error)) (int, error) {
	if err := set(time.Time{}); err != nil {
		return 0, err
	}
	done := make(chan error, 1)
	stop := context.AfterFunc(ctx, func() { done <- set(time.Unix(1, 0)) })
	n, err := operation()
	if !stop() {
		err = errors.Join(err, <-done, ctx.Err())
	}
	return n, err
}
