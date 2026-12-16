package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// syncBuffer is a bytes.Buffer safe for use from the server goroutine and the test.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func TestRunVersion(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"-version"}, &out, &errOut); code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr: %s)", code, errOut.String())
	}
	if !strings.HasPrefix(out.String(), "flowshelf ") {
		t.Fatalf("unexpected output %q", out.String())
	}
}

func TestRunUnknownFlag(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"-nope"}, &out, &errOut); code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
}

func TestRunUnknownCommand(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"dance"}, &out, &errOut); code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
}

func TestRunRejectsInvalidConfig(t *testing.T) {
	t.Setenv("FLOWSHELF_ACCESS_MODE", "bogus")
	var out, errOut bytes.Buffer
	if code := run(context.Background(), nil, &out, &errOut); code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(errOut.String(), "access_mode") {
		t.Fatalf("stderr should explain the problem, got %q", errOut.String())
	}
}

// freeAddr returns a loopback address with a currently unused port.
func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

func waitForServer(t *testing.T, addr string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get("http://" + addr + "/healthz")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("server did not become healthy in time")
}

// Starts the real server, uses it, checks the healthcheck command against it
// and verifies a clean shutdown on context cancellation.
func TestServeHealthcheckAndShutdown(t *testing.T) {
	addr := freeAddr(t)
	t.Setenv("FLOWSHELF_DATA_DIR", t.TempDir())
	t.Setenv("FLOWSHELF_LISTEN_ADDR", addr)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var logs syncBuffer
	exit := make(chan int, 1)
	go func() { exit <- run(ctx, nil, io.Discard, &logs) }()

	waitForServer(t, addr)

	resp, err := http.Get("http://" + addr + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "FlowShelf") {
		t.Fatalf("GET / = %d, body %q", resp.StatusCode, body)
	}

	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"healthcheck"}, &out, &errOut); code != 0 {
		t.Fatalf("healthcheck exit = %d (stderr: %s)", code, errOut.String())
	}

	cancel()
	select {
	case code := <-exit:
		if code != 0 {
			t.Fatalf("server exit code = %d, logs:\n%s", code, logs.String())
		}
	case <-time.After(20 * time.Second):
		t.Fatal("server did not shut down")
	}
	if strings.Contains(logs.String(), "secret") {
		t.Errorf("logs must not mention secrets:\n%s", logs.String())
	}

	// With the server gone the healthcheck must fail.
	if code := run(context.Background(), []string{"healthcheck"}, &out, &errOut); code != 1 {
		t.Fatalf("healthcheck against stopped server: exit = %d, want 1", code)
	}
}
