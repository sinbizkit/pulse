package status

import (
	"testing"
	"time"
)

func TestRegistry(t *testing.T) {
	r := NewRegistry([]string{"foo", "bar"})

	// Both checks of every alias pre-filled as unknown.
	if s := r.PingSnapshot(); len(s) != 2 || s["foo"].State != StateUnknown {
		t.Errorf("ping snapshot: %+v", s)
	}
	if s := r.PortSnapshot(); len(s) != 2 || s["bar"].State != StateUnknown {
		t.Errorf("port snapshot: %+v", s)
	}

	// The two checks are independent results.
	now := time.Now()
	r.UpdatePing("foo", Status{State: StateDown, LastCheck: now, LastErr: "timeout", DownSince: now})
	r.UpdatePort("foo", Status{State: StateUp, LastCheck: now})

	if got := r.PingSnapshot()["foo"]; got.State != StateDown || got.LastErr != "timeout" || !got.DownSince.Equal(now) {
		t.Errorf("foo ping status = %+v", got)
	}
	if got := r.PortSnapshot()["foo"]; got.State != StateUp {
		t.Errorf("foo port status = %+v, want up", got)
	}

	// Snapshots are copies: mutating one must not touch the registry.
	snap := r.PingSnapshot()
	bar := snap["bar"]
	bar.State = StateUp
	snap["bar"] = bar
	if r.PingSnapshot()["bar"].State != StateUnknown {
		t.Error("snapshot is not an independent copy")
	}
}
