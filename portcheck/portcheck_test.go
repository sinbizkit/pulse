package portcheck

import (
	"context"
	"net"
	"strconv"
	"testing"
	"time"

	"pulse/probe"
	"pulse/status"
)

// waitFor polls the port registry until alias reaches want, failing
// the test on the deadline instead.
func waitFor(t *testing.T, r *status.Registry, alias string, want status.State) status.Status {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if st := r.PortSnapshot()[alias]; st.State == want {
			return st
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s did not reach state %v within the deadline", alias, want)
	return status.Status{}
}

// expectEvent fails the test unless an event with the given state
// arrives within a second.
func expectEvent(t *testing.T, events <-chan probe.Event, to status.State) probe.Event {
	t.Helper()
	select {
	case ev := <-events:
		if ev.To != to {
			t.Fatalf("expected a %v event, got %+v", to, ev)
		}
		return ev
	case <-time.After(time.Second):
		t.Fatalf("expected a %v event within a second", to)
		return probe.Event{}
	}
}

// TestCheckerTransitions exercises the real probe loop over a loopback
// listener: hermetic — no network, no privileges.
func TestCheckerTransitions(t *testing.T) {
	// Find a free loopback port and let it go dark again.
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()

	reg := status.NewRegistry([]string{"svc"})
	events := make(chan probe.Event, 16)
	c := newChecker([]probe.Target{{Alias: "svc", Host: "127.0.0.1"}},
		30*time.Millisecond, 100*time.Millisecond, reg, events, port)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	runErr := make(chan error, 1)
	go func() { runErr <- c.Run(ctx) }()

	// Nothing listens: three refused dials take the check down.
	st := waitFor(t, reg, "svc", status.StateDown)
	if st.LastErr == "" {
		t.Error("down status should carry the dial error")
	}
	if ev := expectEvent(t, events, status.StateDown); ev.Port != port {
		t.Errorf("event port = %d, want %d", ev.Port, port)
	}

	// Bring a listener up: the check recovers with the downtime.
	ln, err = net.Listen("tcp4", ":"+strconv.Itoa(port))
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	waitFor(t, reg, "svc", status.StateUp)
	if ev := expectEvent(t, events, status.StateUp); ev.Downtime <= 0 {
		t.Errorf("up event should report the downtime: %+v", ev)
	}

	cancel()
	if err := <-runErr; err != nil {
		t.Fatalf("Run returned %v, want nil on graceful shutdown", err)
	}
}

// TestProbeDialTimeout verifies that an unreachable address is a
// failed probe (the dial times out) rather than a hang.
func TestProbeDialTimeout(t *testing.T) {
	c := &Checker{timeout: 200 * time.Millisecond, port: Port}
	start := time.Now()
	err := c.probe("127.0.0.1:1") // nothing listens on 1; refused counts
	if err == nil {
		t.Fatal("expected the probe to fail")
	}
	if time.Since(start) > time.Second {
		t.Errorf("probe took %v; a refused dial should be immediate", time.Since(start))
	}
}
