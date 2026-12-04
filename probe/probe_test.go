package probe

import (
	"errors"
	"testing"
	"time"

	"pulse/status"
)

var errFail = errors.New("request timeout")

func TestStateMachineTransitions(t *testing.T) {
	start := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	m := NewStateMachine("a", "h", 0)

	// First successful probe: unknown -> up, no event.
	st, ev := m.Result(start, nil)
	if st.State != status.StateUp || ev != nil {
		t.Fatalf("first success: got status %v, event %v", st, ev)
	}

	// Two failures then a success: no transition, no event.
	for i := 0; i < 2; i++ {
		if _, ev = m.Result(start.Add(time.Duration(i)*time.Second), errFail); ev != nil {
			t.Fatalf("failure below threshold: unexpected event %v", ev)
		}
	}
	if _, ev = m.Result(start.Add(2*time.Second), nil); ev != nil {
		t.Fatalf("recovery below threshold: unexpected event %v", ev)
	}

	// Three consecutive failures: down on the third, one event.
	if _, ev = m.Result(start.Add(10*time.Second), errFail); ev != nil {
		t.Fatalf("failure 1: unexpected event %v", ev)
	}
	if _, ev = m.Result(start.Add(11*time.Second), errFail); ev != nil {
		t.Fatalf("failure 2: unexpected event %v", ev)
	}
	st, ev = m.Result(start.Add(12*time.Second), errFail)
	if ev == nil {
		t.Fatal("failure 3: expected a down event")
	}
	if ev.To != status.StateDown || ev.From != status.StateUp || ev.Port != 0 {
		t.Errorf("down event: %+v", ev)
	}
	if ev.Err == "" {
		t.Error("down event should carry the last probe error")
	}
	if st.State != status.StateDown || st.DownSince != start.Add(12*time.Second) {
		t.Errorf("down status: %+v", st)
	}

	// More failures while down: no repeated events, and the recorded
	// DownSince must survive (the whole status gets overwritten by
	// every probe).
	st, ev = m.Result(start.Add(13*time.Second), errFail)
	if ev != nil {
		t.Fatalf("still down: unexpected event %v", ev)
	}
	if st.State != status.StateDown {
		t.Errorf("still down: state %v", st.State)
	}
	if !st.DownSince.Equal(start.Add(12 * time.Second)) {
		t.Errorf("DownSince = %v, want %v (must survive further failures)", st.DownSince, start.Add(12*time.Second))
	}

	// Recovery: up event with the accumulated downtime.
	upAt := start.Add(5 * time.Minute)
	st, ev = m.Result(upAt, nil)
	if ev == nil {
		t.Fatal("recovery: expected an up event")
	}
	if ev.To != status.StateUp {
		t.Errorf("up event state: %v", ev.To)
	}
	if want := upAt.Sub(start.Add(12 * time.Second)); ev.Downtime != want {
		t.Errorf("downtime = %v, want %v", ev.Downtime, want)
	}
	if st.State != status.StateUp || st.LastErr != "" {
		t.Errorf("up status: %+v", st)
	}

	// A single failure right after recovery: no event (threshold
	// reset) and no stale DownSince.
	st, ev = m.Result(upAt.Add(time.Second), errFail)
	if ev != nil {
		t.Fatalf("failure after recovery: unexpected event %v", ev)
	}
	if !st.DownSince.IsZero() {
		t.Errorf("DownSince must be cleared after recovery, got %v", st.DownSince)
	}
}

func TestStateMachineDownFromUnknown(t *testing.T) {
	m := NewStateMachine("a", "h", 443)
	now := time.Now()

	// Server never answered: three failures take it unknown -> down.
	for i := 0; i < FailThreshold-1; i++ {
		if _, ev := m.Result(now, errFail); ev != nil {
			t.Fatalf("failure %d: unexpected event %v", i+1, ev)
		}
	}
	_, ev := m.Result(now, errFail)
	if ev == nil || ev.From != status.StateUnknown || ev.To != status.StateDown {
		t.Fatalf("expected unknown -> down event, got %v", ev)
	}
	if ev.Port != 443 {
		t.Errorf("event port = %d, want 443", ev.Port)
	}
}
