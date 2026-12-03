package redis

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func TestNilMatchesDriverSentinel(t *testing.T) {
	const sentinel = Nil
	if !errors.Is(fmt.Errorf("get: %w", redis.Nil), sentinel) {
		t.Fatal("Nil no longer matches the driver's no-result error")
	}
}

func TestNewRedisLazyStartsWhileServerUnreachable(t *testing.T) {
	client, err := NewRedisLazy(&Config{Addrs: []string{"127.0.0.1:1"}})
	if err != nil {
		t.Fatalf("lazy construction failed: %v", err)
	}
	if client == nil {
		t.Fatal("lazy construction returned no client")
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestNewRedisLazyRejectsMissingConfig(t *testing.T) {
	if _, err := NewRedisLazy(nil); err == nil {
		t.Fatal("missing configuration accepted")
	}
}

func TestRedisConstructorsRejectMissingAddresses(t *testing.T) {
	for _, addrs := range [][]string{nil, {}, {""}, {"127.0.0.1:1", " "}} {
		config := &Config{Addrs: addrs}
		if _, err := NewRedisLazy(config); err == nil || !strings.Contains(err.Error(), "Addrs") {
			t.Errorf("NewRedisLazy(%q) returned %v, want an Addrs error", addrs, err)
		}
		if _, err := NewRedis(t.Context(), config); err == nil || !strings.Contains(err.Error(), "Addrs") {
			t.Errorf("NewRedis(%q) returned %v, want an Addrs error", addrs, err)
		}
	}
}

func TestRedisConstructorsHonorSocketContextDeadline(t *testing.T) {
	for _, mode := range []string{"eager-read", "lazy-write"} {
		t.Run(mode, func(t *testing.T) {
			clientConn, peer := net.Pipe()
			defer clientConn.Close()
			defer peer.Close()
			if mode == "eager-read" {
				go func() { _, _ = io.Copy(io.Discard, peer) }()
			}
			config := &Config{
				Addrs: []string{"test:6379"},
				Dialer: func(context.Context, string, string) (net.Conn, error) {
					return clientConn, nil
				},
				MaxRetries:   -1,
				ReadTimeout:  5 * time.Second,
				WriteTimeout: 5 * time.Second,
			}
			start := time.Now()
			ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
			defer cancel()
			var err error
			if mode == "eager-read" {
				_, err = NewRedis(ctx, config)
			} else {
				client, buildErr := NewRedisLazy(config)
				if buildErr != nil {
					t.Fatal(buildErr)
				}
				defer client.Close()
				err = client.Ping(ctx).Err()
			}
			var timeout net.Error
			if !errors.Is(err, context.DeadlineExceeded) &&
				(!errors.As(err, &timeout) || !timeout.Timeout()) {
				t.Fatalf("expected context or socket deadline error, got %v", err)
			}
			if elapsed := time.Since(start); elapsed >= 2*time.Second {
				t.Fatalf("socket operation ignored the context deadline: %v", elapsed)
			}
			if config.ContextTimeoutEnabled {
				t.Fatal("constructor changed the caller's configuration")
			}
		})
	}
}
