package stack

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/config"
	"github.com/baaaaaaaka/pi-helper/internal/proxy/localproxy"
)

func TestMonitorCandidateFailureKeepsLiveActiveTunnel(t *testing.T) {
	port, err := pickFreePort()
	if err != nil {
		t.Fatalf("pickFreePort: %v", err)
	}
	initial := newProbeTestTunnel(port, nil)
	if err := initial.Start(); err != nil {
		t.Fatalf("start initial tunnel: %v", err)
	}

	attempted := make(chan struct{}, 1)
	factory := func(config.Profile, int) (tunnelProcess, error) {
		attempted <- struct{}{}
		return nil, errors.New("candidate unavailable")
	}

	router, err := localproxy.NewGenerationRouter(stackTestDialer{})
	if err != nil {
		t.Fatalf("NewGenerationRouter: %v", err)
	}
	defer router.Close(context.Background())
	s := &Stack{
		Profile: config.Profile{
			Host:            "example.com",
			Port:            22,
			User:            "alice",
			RouteTargetHost: "api.example.com",
			RouteTargetPort: 443,
		},
		SocksPort: port,
		tunnel:    initial,
		router:    router,
		fatalCh:   make(chan error, 1),
		stopCh:    make(chan struct{}),
		probeCh:   make(chan struct{}, 1),
	}
	go s.monitor(Options{newTunnel: factory,
		MaxRestarts:       1,
		RestartBackoff:    time.Millisecond,
		TunnelStopGrace:   100 * time.Millisecond,
		SocksReadyTimeout: 500 * time.Millisecond,
		ProbeInterval:     time.Hour,
		RouteProbe: func(context.Context, string, string, int, time.Duration) error {
			return errors.New("remote route unavailable")
		},
	})

	s.NotifyNetworkResume()
	select {
	case <-attempted:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for candidate attempt")
	}
	if s.currentTunnel() != initial {
		t.Fatal("candidate failure replaced the active tunnel")
	}
	if got := s.CurrentSocksPort(); got != port {
		t.Fatalf("active SOCKS port changed after failed candidate: got %d want %d", got, port)
	}
	select {
	case fatal := <-s.fatalCh:
		t.Fatalf("candidate failure killed the active tunnel: %v", fatal)
	default:
	}
	if err := s.Close(context.Background()); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

type stackTestDialer struct{}

func (stackTestDialer) Dial(string, string) (net.Conn, error) {
	client, peer := net.Pipe()
	_ = peer.Close()
	return client, nil
}

type probeTestTunnel struct {
	port    int
	waitErr error
	done    chan struct{}
	started chan struct{}

	mu        sync.Mutex
	listener  net.Listener
	startOnce sync.Once
	stopOnce  sync.Once
}

func newProbeTestTunnel(port int, waitErr error) *probeTestTunnel {
	return &probeTestTunnel{
		port:    port,
		waitErr: waitErr,
		done:    make(chan struct{}),
		started: make(chan struct{}),
	}
}

func (t *probeTestTunnel) Start() error {
	var startErr error
	t.startOnce.Do(func() {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", t.port))
		if err != nil {
			startErr = err
			close(t.started)
			return
		}
		t.mu.Lock()
		t.listener = ln
		t.mu.Unlock()
		close(t.started)
		go func() {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				go func(conn net.Conn) {
					defer conn.Close()
					greeting := make([]byte, 3)
					if _, err := io.ReadFull(conn, greeting); err == nil {
						_, _ = conn.Write([]byte{5, 0})
					}
				}(conn)
			}
		}()
	})
	return startErr
}

func (t *probeTestTunnel) Stop(time.Duration) error {
	t.stopOnce.Do(func() {
		t.mu.Lock()
		ln := t.listener
		t.listener = nil
		t.mu.Unlock()
		if ln != nil {
			_ = ln.Close()
		}
		select {
		case <-t.done:
		default:
			close(t.done)
		}
	})
	return t.waitErr
}

func (t *probeTestTunnel) Done() <-chan struct{} { return t.done }

func (t *probeTestTunnel) Wait() error {
	<-t.done
	return t.waitErr
}

func intToString(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [16]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + (n % 10))
		n /= 10
	}
	return string(buf[i:])
}
