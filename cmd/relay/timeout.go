package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/kamusis/relay/pkg/adapter"
)

const (
	defaultDeliveryTimeout      = 600 * time.Second
	defaultIdleTimeout          = 5 * time.Minute
	defaultActivityPollInterval = 2 * time.Second
	minActivityPollInterval     = 10 * time.Millisecond
)

var errIdleTimeout = errors.New("idle activity timeout")

// resolveDeliveryTimeout resolves the maximum wall-clock execution timeout.
// Precedence: explicit --timeout flag > RELAY_DELIVERY_TIMEOUT env > defaultDeliveryTimeout (600s).
func resolveDeliveryTimeout(flagVal time.Duration, flagChanged bool, getenv func(string) string) (time.Duration, error) {
	if flagChanged {
		if flagVal <= 0 {
			return 0, fmt.Errorf("--timeout must be greater than 0 (got %v)", flagVal)
		}
		return flagVal, nil
	}
	if flagVal > 0 {
		return flagVal, nil
	}
	if getenv != nil {
		if custom := strings.TrimSpace(getenv("RELAY_DELIVERY_TIMEOUT")); custom != "" {
			if d, err := time.ParseDuration(custom); err == nil && d > 0 {
				return d, nil
			}
		}
	}
	return defaultDeliveryTimeout, nil
}

// resolveIdleTimeout resolves the inactivity watchdog timeout.
// Precedence: explicit --idle-timeout flag > RELAY_IDLE_TIMEOUT env > defaultIdleTimeout (5m).
// A value of 0 (or env "0"/"off"/"false"/"none") disables idle monitoring.
func resolveIdleTimeout(flagVal time.Duration, flagChanged bool, getenv func(string) string) (time.Duration, error) {
	if flagChanged {
		if flagVal < 0 {
			return 0, fmt.Errorf("--idle-timeout must be >= 0 (got %v; use 0 to disable)", flagVal)
		}
		return flagVal, nil
	}
	if flagVal > 0 {
		return flagVal, nil
	}
	if getenv != nil {
		if raw := strings.TrimSpace(getenv("RELAY_IDLE_TIMEOUT")); raw != "" {
			norm := strings.ToLower(raw)
			switch norm {
			case "0", "off", "false", "none":
				return 0, nil
			}
			if d, err := time.ParseDuration(raw); err == nil && d >= 0 {
				return d, nil
			}
		}
	}
	return defaultIdleTimeout, nil
}

// executionWatchdog combines a hard wall-clock ceiling with optional on-disk session
// activity monitoring so active long-running reviews are allowed to finish up to the
// wall-clock limit while genuinely stalled agents are terminated after idleTimeout.
type executionWatchdog struct {
	parent    context.Context
	ctx       context.Context
	wallLimit time.Duration
	idleLimit time.Duration
	startedAt time.Time

	stopOnce    sync.Once
	done        chan struct{}
	wg          sync.WaitGroup
	causeCancel context.CancelCauseFunc
	wallCancel  context.CancelFunc

	mu             sync.Mutex
	lastActivityAt time.Time
	hasObservedAct bool
}

// startExecutionWatchdog starts wall-clock and (when idleTimeout > 0 and monitor != nil)
// activity-polling timers, returning a watchdog whose Context should be passed to Deliver/Ask.
// Callers must invoke Stop() when execution finishes to release timers and goroutines.
func startExecutionWatchdog(
	parent context.Context,
	wallTimeout, idleTimeout, pollInterval time.Duration,
	monitor adapter.ActivityMonitor,
	sessionID, workspace string,
) *executionWatchdog {
	if wallTimeout <= 0 {
		wallTimeout = defaultDeliveryTimeout
	}
	startedAt := time.Now()
	wallCtx, wallCancel := context.WithTimeout(parent, wallTimeout)
	runCtx, causeCancel := context.WithCancelCause(wallCtx)

	w := &executionWatchdog{
		parent:         parent,
		ctx:            runCtx,
		wallLimit:      wallTimeout,
		idleLimit:      idleTimeout,
		startedAt:      startedAt,
		done:           make(chan struct{}),
		causeCancel:    causeCancel,
		wallCancel:     wallCancel,
		lastActivityAt: startedAt,
	}

	if idleTimeout <= 0 || monitor == nil {
		return w
	}

	if pollInterval <= 0 {
		pollInterval = defaultActivityPollInterval
	}
	if quarter := idleTimeout / 4; quarter > 0 && quarter < pollInterval {
		pollInterval = quarter
	}
	if pollInterval < minActivityPollInterval {
		pollInterval = minActivityPollInterval
	}

	// Capture baseline synchronously before the target CLI launches so any new writes
	// produced by the turn are reliably detected as activity.
	lastSig, _ := monitor.ActivitySignature(sessionID, workspace)
	lastActivity := startedAt

	w.wg.Add(1)
	go func() {
		ticker := time.NewTicker(pollInterval)
		defer func() {
			ticker.Stop()
			w.wg.Done()
		}()

		for {
			select {
			case <-w.done:
				return
			case <-runCtx.Done():
				return
			case now := <-ticker.C:
				sig, err := monitor.ActivitySignature(sessionID, workspace)
				if err == nil && sig != lastSig {
					lastSig = sig
					lastActivity = now
					w.mu.Lock()
					w.lastActivityAt = now
					w.hasObservedAct = true
					w.mu.Unlock()
					continue
				}
				if now.Sub(lastActivity) >= idleTimeout {
					causeCancel(errIdleTimeout)
					return
				}
			}
		}
	}()

	return w
}

// Context returns the watchdog-managed context for target execution.
func (w *executionWatchdog) Context() context.Context {
	return w.ctx
}

// Stop stops the activity poller, cancels child contexts, and waits for cleanup.
func (w *executionWatchdog) Stop() {
	w.stopOnce.Do(func() {
		close(w.done)
		w.causeCancel(nil)
		w.wallCancel()
		w.wg.Wait()
	})
}

// TimeoutError returns a descriptive timeout error if this watchdog triggered either
// an idle cutoff or the wall-clock deadline, or nil otherwise.
// Must be called before Stop().
func (w *executionWatchdog) TimeoutError() error {
	if w.parent != nil && w.parent.Err() != nil {
		return nil
	}
	if errors.Is(context.Cause(w.ctx), errIdleTimeout) {
		elapsed := formatDisplayDuration(time.Since(w.startedAt))
		return fmt.Errorf(
			"execution timed out after %v of inactivity (no session progress; elapsed %v, wall-clock limit %v)",
			w.idleLimit, elapsed, w.wallLimit,
		)
	}
	if errors.Is(w.ctx.Err(), context.DeadlineExceeded) {
		w.mu.Lock()
		observed := w.hasObservedAct
		lastAct := w.lastActivityAt
		w.mu.Unlock()
		if observed {
			ago := formatDisplayDuration(time.Since(lastAct))
			return fmt.Errorf(
				"execution timed out after %v (wall-clock limit; session was still active %v ago — increase --timeout for large reviews)",
				w.wallLimit, ago,
			)
		}
		return fmt.Errorf("execution timed out after %v (wall-clock limit)", w.wallLimit)
	}
	return nil
}

func formatDisplayDuration(d time.Duration) time.Duration {
	if d < 0 {
		return 0
	}
	if d >= time.Second {
		return d.Round(time.Second)
	}
	return d.Round(time.Millisecond)
}
