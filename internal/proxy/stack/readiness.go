package stack

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/baaaaaaaka/pi-helper/internal/proxy/localproxy"
)

func waitForTCP(addr string, timeout time.Duration) error {
	return waitForTCPTunnel(addr, timeout, nil)
}

func waitForTCPTunnel(addr string, timeout time.Duration, tun tunnelProcess) error {
	return waitForTCPTunnelContext(context.Background(), addr, timeout, tun)
}

func waitForTCPTunnelContext(ctx context.Context, addr string, timeout time.Duration, tun tunnelProcess) error {
	if ctx == nil {
		ctx = context.Background()
	}
	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if tun != nil {
			select {
			case <-tun.Done():
				return fmt.Errorf("ssh tunnel exited before SOCKS ready: %w", tun.Wait())
			default:
			}
		}

		c, err := net.DialTimeout("tcp", addr, 200*time.Millisecond)
		if err == nil {
			_ = c.Close()
			return nil
		}
		lastErr = err
		delay := 100 * time.Millisecond
		if remaining := time.Until(deadline); remaining < delay {
			delay = remaining
		}
		if delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
	if lastErr != nil {
		return fmt.Errorf("timeout waiting for %s: %w", addr, lastErr)
	}
	return fmt.Errorf("timeout waiting for %s", addr)
}

func waitForSOCKS5(addr string, timeout time.Duration, tun tunnelProcess) error {
	return waitForSOCKS5Context(context.Background(), addr, timeout, tun)
}

func waitForSOCKS5Context(ctx context.Context, addr string, timeout time.Duration, tun tunnelProcess) error {
	if ctx == nil {
		ctx = context.Background()
	}
	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		if tun != nil {
			select {
			case <-tun.Done():
				return fmt.Errorf("ssh tunnel exited before SOCKS5 handshake: %w", tun.Wait())
			default:
			}
		}
		remaining := time.Until(deadline)
		if remaining > 200*time.Millisecond {
			remaining = 200 * time.Millisecond
		}
		probeCtx, cancel := context.WithTimeout(ctx, remaining)
		if err := localproxy.ProbeSOCKS5(probeCtx, addr, remaining); err == nil {
			cancel()
			return nil
		} else {
			cancel()
			lastErr = err
		}
		delay := 50 * time.Millisecond
		if left := time.Until(deadline); left < delay {
			delay = left
		}
		if delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
	if lastErr != nil {
		return fmt.Errorf("timeout waiting for SOCKS5 handshake on %s: %w", addr, lastErr)
	}
	return fmt.Errorf("timeout waiting for SOCKS5 handshake on %s", addr)
}
