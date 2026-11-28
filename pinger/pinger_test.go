package pinger

import (
	"errors"
	"testing"
	"time"

	"pulse/status"
)

var errFail = errors.New("request timeout")

func TestStateMachineTransitions(t *testing.T) {
	start := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	m := newStateMachine("a", "h")

	// First successful probe: unknown -> up, no event.
	st, ev := m.result(start, nil)
	if st.State != status.StateUp || ev != nil {
		t.Fatalf("first success: got status %v, event %v", st, ev)
	}

	// Two failures then a success: no transition, no event.
	for i := 0; i < 2; i++ {
		if _, ev = m.result(start.Add(time.Duration(i)*time.Second), errFail); ev != nil {
			t.Fatalf("failure below threshold: unexpected event %v", ev)
		}
	}
	if _, ev = m.result(start.Add(2*time.Second), nil); ev != nil {
		t.Fatalf("recovery below threshold: unexpected event %v", ev)
	}

	// Three consecutive failures: down on the third, one event.
	if _, ev = m.result(start.Add(10*time.Second), errFail); ev != nil {
		t.Fatalf("failure 1: unexpected event %v", ev)
	}
	if _, ev = m.result(start.Add(11*time.Second), errFail); ev != nil {
		t.Fatalf("failure 2: unexpected event %v", ev)
	}
	st, ev = m.result(start.Add(12*time.Second), errFail)
	if ev == nil {
		t.Fatal("failure 3: expected a down event")
	}
	if ev.To != status.StateDown || ev.From != status.StateUp {
		t.Errorf("down event transition: %v -> %v", ev.From, ev.To)
	}
	if ev.Err == "" {
		t.Error("down event should carry the last probe error")
	}
	if st.State != status.StateDown || st.DownSince != start.Add(12*time.Second) {
		t.Errorf("down status: %+v", st)
	}

	// More failures while down: no repeated events.
	st, ev = m.result(start.Add(13*time.Second), errFail)
	if ev != nil {
		t.Fatalf("still down: unexpected event %v", ev)
	}
	if st.State != status.StateDown {
		t.Errorf("still down: state %v", st.State)
	}

	// Recovery: up event with the accumulated downtime.
	upAt := start.Add(5 * time.Minute)
	st, ev = m.result(upAt, nil)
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

	// A single failure right after recovery: no event (threshold reset).
	if _, ev = m.result(upAt.Add(time.Second), errFail); ev != nil {
		t.Fatalf("failure after recovery: unexpected event %v", ev)
	}
}

func TestStateMachineDownFromUnknown(t *testing.T) {
	m := newStateMachine("a", "h")
	now := time.Now()

	// Server never answered: three failures take it unknown -> down.
	for i := 0; i < failThreshold-1; i++ {
		if _, ev := m.result(now, errFail); ev != nil {
			t.Fatalf("failure %d: unexpected event %v", i+1, ev)
		}
	}
	_, ev := m.result(now, errFail)
	if ev == nil || ev.From != status.StateUnknown || ev.To != status.StateDown {
		t.Fatalf("expected unknown -> down event, got %v", ev)
	}
}
