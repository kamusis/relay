package main

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type stubActivityMonitor struct {
	sig atomic.Value // stores string
}

func newStubActivityMonitor(initial string) *stubActivityMonitor {
	m := &stubActivityMonitor{}
	m.sig.Store(initial)
	return m
}

func (m *stubActivityMonitor) Set(s string) {
	m.sig.Store(s)
}

func (m *stubActivityMonitor) ActivitySignature(_, _ string) (string, error) {
	v, _ := m.sig.Load().(string)
	return v, nil
}

func TestResolveDeliveryTimeout(t *testing.T) {
	env900 := func(k string) string {
		if k == "RELAY_DELIVERY_TIMEOUT" {
			return "900s"
		}
		return ""
	}

	got, err := resolveDeliveryTimeout(45*time.Second, true, env900)
	if err != nil || got != 45*time.Second {
		t.Fatalf("explicit flag should win: got (%v, %v)", got, err)
	}

	got, err = resolveDeliveryTimeout(0, false, env900)
	if err != nil || got != 900*time.Second {
		t.Fatalf("env should apply when flag unset: got (%v, %v)", got, err)
	}

	got, err = resolveDeliveryTimeout(0, false, func(string) string { return "" })
	if err != nil || got != defaultDeliveryTimeout {
		t.Fatalf("default should apply: got (%v, %v)", got, err)
	}

	if _, err := resolveDeliveryTimeout(0, true, env900); err == nil {
		t.Fatal("expected error for explicit --timeout 0")
	}
	if _, err := resolveDeliveryTimeout(-5*time.Second, true, env900); err == nil {
		t.Fatal("expected error for negative --timeout")
	}
}

func TestResolveIdleTimeout(t *testing.T) {
	env10m := func(k string) string {
		if k == "RELAY_IDLE_TIMEOUT" {
			return "10m"
		}
		return ""
	}

	// Explicit positive flag overrides env.
	got, err := resolveIdleTimeout(2*time.Minute, true, env10m)
	if err != nil || got != 2*time.Minute {
		t.Fatalf("explicit flag should win: got (%v, %v)", got, err)
	}

	// Explicit --idle-timeout 0 disables idle timeout even if env is set.
	got, err = resolveIdleTimeout(0, true, env10m)
	if err != nil || got != 0 {
		t.Fatalf("explicit --idle-timeout 0 should disable: got (%v, %v)", got, err)
	}

	// Negative flag rejected.
	if _, err := resolveIdleTimeout(-1*time.Second, true, env10m); err == nil {
		t.Fatal("expected error for negative --idle-timeout")
	}

	// Env positive duration applies when flag not set.
	got, err = resolveIdleTimeout(0, false, env10m)
	if err != nil || got != 10*time.Minute {
		t.Fatalf("env should apply: got (%v, %v)", got, err)
	}

	// Env disabling keywords.
	for _, kw := range []string{"0", "0s", "off", "OFF", "false", "none"} {
		got, err = resolveIdleTimeout(0, false, func(k string) string {
			if k == "RELAY_IDLE_TIMEOUT" {
				return kw
			}
			return ""
		})
		if err != nil || got != 0 {
			t.Fatalf("RELAY_IDLE_TIMEOUT=%q should disable, got (%v, %v)", kw, got, err)
		}
	}

	// Default 5m when unset.
	got, err = resolveIdleTimeout(0, false, func(string) string { return "" })
	if err != nil || got != defaultIdleTimeout {
		t.Fatalf("default idle timeout should be %v, got (%v, %v)", defaultIdleTimeout, got, err)
	}
}

func TestExecutionWatchdogIdleKillsStalledSession(t *testing.T) {
	mon := newStubActivityMonitor("baseline")
	w := startExecutionWatchdog(context.Background(), 2*time.Second, 70*time.Millisecond, 15*time.Millisecond, mon, "sess-1", "/tmp/ws")
	defer w.Stop()

	select {
	case <-w.Context().Done():
	case <-time.After(1 * time.Second):
		t.Fatal("expected idle watchdog to cancel stalled context before wall-clock")
	}

	err := w.TimeoutError()
	if err == nil {
		t.Fatal("expected non-nil TimeoutError")
	}
	if !strings.Contains(err.Error(), "of inactivity") || !strings.Contains(err.Error(), "wall-clock limit 2s") {
		t.Fatalf("unexpected idle timeout error: %v", err)
	}
}

func TestExecutionWatchdogActiveSessionSurvivesIdleTimeout(t *testing.T) {
	mon := newStubActivityMonitor("step-0")
	w := startExecutionWatchdog(context.Background(), 2*time.Second, 80*time.Millisecond, 15*time.Millisecond, mon, "sess-1", "/tmp/ws")
	defer w.Stop()

	// Continuously emit activity for 220ms (> 2.5x idleTimeout) and ensure context stays alive.
	for i := 1; i <= 9; i++ {
		time.Sleep(25 * time.Millisecond)
		mon.Set(strings.Repeat("x", i))
		if w.Context().Err() != nil {
			t.Fatalf("active session was prematurely cancelled at step %d: %v", i, w.TimeoutError())
		}
	}

	if err := w.TimeoutError(); err != nil {
		t.Fatalf("expected nil TimeoutError for active session, got %v", err)
	}
}

func TestExecutionWatchdogWallClockReportsRecentActivity(t *testing.T) {
	mon := newStubActivityMonitor("step-0")
	w := startExecutionWatchdog(context.Background(), 150*time.Millisecond, 80*time.Millisecond, 15*time.Millisecond, mon, "sess-1", "/tmp/ws")
	defer w.Stop()

	stopUpdates := make(chan struct{})
	go func() {
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		n := 1
		for {
			select {
			case <-stopUpdates:
				return
			case <-ticker.C:
				mon.Set(strings.Repeat("a", n))
				n++
			}
		}
	}()
	defer close(stopUpdates)

	select {
	case <-w.Context().Done():
	case <-time.After(1 * time.Second):
		t.Fatal("expected wall-clock deadline to fire")
	}

	err := w.TimeoutError()
	if err == nil {
		t.Fatal("expected wall-clock TimeoutError")
	}
	if !strings.Contains(err.Error(), "wall-clock limit") || !strings.Contains(err.Error(), "session was still active") {
		t.Fatalf("expected wall-clock error with active-session hint, got: %v", err)
	}
}

func TestExecutionWatchdogDisabledIdleAndNilMonitor(t *testing.T) {
	// 1. idleTimeout == 0 disables idle check even with a stagnant monitor.
	mon := newStubActivityMonitor("stagnant")
	w1 := startExecutionWatchdog(context.Background(), 100*time.Millisecond, 0, 10*time.Millisecond, mon, "sess-1", "/tmp/ws")
	defer w1.Stop()

	<-w1.Context().Done()
	err1 := w1.TimeoutError()
	if err1 == nil || !strings.Contains(err1.Error(), "wall-clock limit") || strings.Contains(err1.Error(), "inactivity") {
		t.Fatalf("expected pure wall-clock timeout when idle disabled, got %v", err1)
	}

	// 2. Nil monitor falls back to wall-clock even when idleTimeout > 0.
	w2 := startExecutionWatchdog(context.Background(), 100*time.Millisecond, 30*time.Millisecond, 10*time.Millisecond, nil, "sess-1", "/tmp/ws")
	defer w2.Stop()

	<-w2.Context().Done()
	err2 := w2.TimeoutError()
	if err2 == nil || !strings.Contains(err2.Error(), "wall-clock limit") || strings.Contains(err2.Error(), "inactivity") {
		t.Fatalf("expected wall-clock fallback when monitor is nil, got %v", err2)
	}

	// 3. External parent cancellation is not misreported as a watchdog timeout.
	parent, cancel := context.WithCancel(context.Background())
	w3 := startExecutionWatchdog(parent, 2*time.Second, 2*time.Second, 15*time.Millisecond, mon, "sess-1", "/tmp/ws")
	defer w3.Stop()
	cancel()
	<-w3.Context().Done()
	if err3 := w3.TimeoutError(); err3 != nil {
		t.Fatalf("expected nil TimeoutError on parent cancel, got %v", err3)
	}
}
