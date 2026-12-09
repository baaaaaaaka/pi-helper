package app

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/local/attach"
	"github.com/gofrs/flock"
)

const (
	socketName       = "daemon.sock"
	capabilityName   = "attach.token"
	maxAttachClients = 64
	maxAttachFrame   = 64 << 10
	attachTimeout    = 35 * time.Second
)

type attachRequest struct {
	Token, Session string
	Kind           string `json:",omitempty"`
}

type attachReply struct {
	Endpoint attach.Endpoint
	Error    string
}

type endpointLease interface {
	Endpoint() attach.Endpoint
	Release()
}

type attachResolver func(context.Context, string) (endpointLease, error)

type broker struct {
	listener         *net.UnixListener
	lock             *flock.Flock
	token, tokenPath string
	resolve          attachResolver
	history          func(context.Context) []HistoryActivity
	drainPi          func(context.Context) (func(), error)
	log              *diagnostics
}

func listenAttach(dir string, resolve attachResolver, log *diagnostics) (_ *broker, err error) {
	if err := makePrivateDir(dir); err != nil {
		return nil, err
	}
	lock := flock.New(filepath.Join(dir, "daemon.lock"))
	locked, err := lock.TryLock()
	if err != nil || !locked {
		if err == nil {
			err = errors.New("pih daemon is already running on this host")
		}
		return nil, errors.Join(err, lock.Close())
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, lock.Close())
		}
	}()
	path := filepath.Join(dir, socketName)
	if err := removeSocket(path); err != nil {
		return nil, err
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		return nil, err
	}
	tokenPath, token := filepath.Join(dir, capabilityName), rand.Text()
	if err := atomicFile(tokenPath, []byte(token)); err != nil {
		return nil, errors.Join(err, listener.Close())
	}
	return &broker{listener: listener, lock: lock, tokenPath: tokenPath, token: token, resolve: resolve, log: log}, nil
}

func makePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.New("daemon runtime directory must be private")
	}
	return verifyPrivateDir(dir, info)
}

func removeSocket(path string) error {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil
	case err != nil:
		return err
	case info.Mode()&os.ModeSocket == 0:
		return errors.New("daemon socket path is occupied by another file")
	default:
		return os.Remove(path)
	}
}

func (b *broker) run(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	var clients sync.WaitGroup
	defer func() {
		cancel()
		clients.Wait()
	}()
	stop := context.AfterFunc(ctx, func() {
		if err := b.listener.SetDeadline(time.Now()); err != nil {
			b.log.failure("Attach listener wake")
		}
	})
	defer stop()
	slots := make(chan struct{}, maxAttachClients)
	for ctx.Err() == nil {
		conn, err := b.listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			return err
		}
		select {
		case slots <- struct{}{}:
			clients.Go(func() {
				defer func() { <-slots }()
				if err := b.serve(ctx, conn); err != nil && ctx.Err() == nil {
					b.log.failure("Attach request")
				}
			})
		default:
			if err := conn.Close(); err != nil {
				b.log.failure("Attach connection close")
			}
		}
	}
	return ctx.Err()
}

func (b *broker) close() error {
	return errors.Join(b.listener.Close(), os.Remove(b.tokenPath), b.lock.Close())
}

func readAttach(r io.Reader, value any) error {
	line, err := bufio.NewReaderSize(r, maxAttachFrame).ReadSlice('\n')
	if err != nil {
		return err
	}
	return json.Unmarshal(line, value)
}

func (b *broker) serve(parent context.Context, conn net.Conn) (err error) {
	defer func() { err = errors.Join(err, conn.Close()) }()
	stop := context.AfterFunc(parent, func() {
		if err := conn.SetDeadline(time.Now()); err != nil {
			b.log.failure("Attach connection wake")
		}
	})
	defer stop()
	ctx, cancel := context.WithTimeout(parent, attachTimeout)
	defer cancel()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return err
	}
	var request attachRequest
	if err := readAttach(conn, &request); err != nil {
		return err
	}
	if subtle.ConstantTimeCompare([]byte(request.Token), []byte(b.token)) != 1 {
		return errors.New("invalid attach capability")
	}
	switch request.Kind {
	case historyStatusQuery:
		if b.history == nil {
			return errors.New("history status is unavailable")
		}
		return json.NewEncoder(conn).Encode(b.history(ctx))
	case piUpgradeQuery:
		return b.servePiUpgrade(parent, conn)
	case "":
		return b.serveAttach(parent, ctx, conn, request.Session)
	default:
		return errors.New("unknown daemon request")
	}
}

func (b *broker) serveAttach(parent, ctx context.Context, conn net.Conn, session string) error {
	lease, err := b.resolve(ctx, session)
	if err != nil {
		return json.NewEncoder(conn).Encode(attachReply{Error: err.Error()})
	}
	defer lease.Release()
	if err := json.NewEncoder(conn).Encode(attachReply{Endpoint: lease.Endpoint()}); err != nil {
		return err
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return err
	}
	if err := parent.Err(); err != nil {
		return err
	}
	var unused [1]byte
	if _, err := conn.Read(unused[:]); !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

func OpenTerminal(ctx context.Context, dir, session string, size attach.Size) (attach.Link, error) {
	ctx, cancel := context.WithTimeout(ctx, attachTimeout)
	defer cancel()
	endpoint, conn, err := requestAttach(ctx, dir, session)
	if err != nil {
		return nil, err
	}
	link, err := attach.Open(ctx, endpoint, size)
	if err != nil {
		return nil, errors.Join(err, conn.Close())
	}
	return &liveTerminal{Link: link, broker: conn}, nil
}

func requestAttach(ctx context.Context, dir, session string) (_ attach.Endpoint, _ net.Conn, err error) {
	conn, err := requestBroker(ctx, dir, attachRequest{Session: session})
	if err != nil {
		return attach.Endpoint{}, nil, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, conn.Close())
		}
	}()
	var reply attachReply
	if err := readAttach(conn, &reply); err != nil {
		return attach.Endpoint{}, nil, err
	}
	if reply.Error != "" {
		return attach.Endpoint{}, nil, errors.New(reply.Error)
	}
	return reply.Endpoint, conn, nil
}

func requestBroker(ctx context.Context, dir string, request attachRequest) (_ net.Conn, err error) {
	token, err := readCapability(filepath.Join(dir, capabilityName))
	if err != nil {
		return nil, fmt.Errorf("read pih daemon attach capability: %w", err)
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "unix", filepath.Join(dir, socketName))
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, conn.Close())
		}
	}()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return nil, err
	}
	request.Token = string(token)
	if err := json.NewEncoder(conn).Encode(request); err != nil {
		return nil, err
	}
	return conn, nil
}

const maxCapabilityBytes = 128

func readCapability(path string) (_ []byte, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	token, err := io.ReadAll(io.LimitReader(f, maxCapabilityBytes+1))
	if err != nil {
		return nil, err
	}
	if len(token) == 0 || len(token) > maxCapabilityBytes {
		return nil, errors.New("invalid daemon attach capability")
	}
	return token, nil
}

type liveTerminal struct {
	attach.Link
	broker net.Conn
	once   sync.Once
	err    error
}

func (t *liveTerminal) Relay(ctx context.Context, c attach.Console, resized <-chan struct{}) (attach.Reason, error) {
	reason, err := t.Link.Relay(ctx, c, resized)
	return reason, errors.Join(err, t.closeBroker())
}

func (t *liveTerminal) Close() error {
	return errors.Join(t.Link.Close(), t.closeBroker())
}

func (t *liveTerminal) closeBroker() error {
	t.once.Do(func() { t.err = t.broker.Close() })
	return t.err
}
