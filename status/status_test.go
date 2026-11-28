package status

import (
	"testing"
	"time"
)

func TestRegistry(t *testing.T) {
	r := NewRegistry([]string{"foo", "bar"})

	// Pre-filled as unknown.
	snap := r.Snapshot()
	if len(snap) != 2 {
		t.Fatalf("snapshot size = %d, want 2", len(snap))
	}
	if snap["foo"].State != StateUnknown {
		t.Errorf("foo state = %v, want unknown", snap["foo"].State)
	}

	// Update and read back.
	now := time.Now()
	r.Update("foo", Status{State: StateDown, LastCheck: now, LastErr: "timeout", DownSince: now})

	snap = r.Snapshot()
	if got := snap["foo"]; got.State != StateDown || got.LastErr != "timeout" || !got.DownSince.Equal(now) {
		t.Errorf("foo status = %+v", got)
	}

	// Snapshots are copies: mutating one must not touch the registry.
	bar := snap["bar"]
	bar.State = StateUp
	snap["bar"] = bar
	if r.Snapshot()["bar"].State != StateUnknown {
		t.Error("snapshot is not an independent copy")
	}
}
