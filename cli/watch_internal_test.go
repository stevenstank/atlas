package cli

import (
	"bytes"
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// TestWatch: the first signal cancels the context; the second exits with
// ExitInterrupted.
func TestWatch(t *testing.T) {
	sig := make(chan os.Signal, 2)
	var stderr syncBuffer
	exited := make(chan int, 1)
	ctx := watch(context.Background(), sig, &stderr, func(code int) { exited <- code }, "prog")

	select {
	case <-ctx.Done():
		t.Fatal("canceled before any signal")
	case <-time.After(10 * time.Millisecond):
	}
	sig <- os.Interrupt
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("first signal did not cancel")
	}
	if !strings.Contains(stderr.String(), "prog: interrupted; stopping") {
		t.Errorf("stderr %q", stderr.String())
	}
	select {
	case code := <-exited:
		t.Fatalf("exited with %d after one signal", code)
	case <-time.After(10 * time.Millisecond):
	}
	sig <- os.Interrupt
	select {
	case code := <-exited:
		if code != ExitInterrupted {
			t.Errorf("exit code %d, want %d", code, ExitInterrupted)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("second signal did not exit")
	}
	if !strings.Contains(stderr.String(), "prog: interrupted again") {
		t.Errorf("stderr %q", stderr.String())
	}
}
