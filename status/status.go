// Package status provides a concurrency-safe registry of per-server
// probing results, shared between the pinger (writer) and the Telegram
// bot (reader, for the /status command).
package status

import (
	"sync"
	"time"
)

// State is the liveness state of a monitored server.
type State string

const (
	// StateUnknown is set before the first probe completes.
	StateUnknown State = "unknown"
	// StateUp means the server answered the latest probes.
	StateUp State = "up"
	// StateDown means the server failed enough consecutive probes.
	StateDown State = "down"
)

// Status is the latest known result for a single server.
type Status struct {
	State     State
	LastCheck time.Time
	LastErr   string
	DownSince time.Time // zero unless State is down
}

// Registry is a concurrency-safe alias -> Status map.
type Registry struct {
	mu sync.RWMutex
	m  map[string]Status
}

// NewRegistry pre-fills the registry with StateUnknown entries for the
// given aliases so /status can list every target from the very start.
func NewRegistry(aliases []string) *Registry {
	r := &Registry{m: make(map[string]Status, len(aliases))}
	for _, a := range aliases {
		r.m[a] = Status{State: StateUnknown}
	}
	return r
}

// Update records the latest probe result for alias.
func (r *Registry) Update(alias string, s Status) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.m[alias] = s
}

// Snapshot returns a copy of all statuses keyed by alias.
func (r *Registry) Snapshot() map[string]Status {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string]Status, len(r.m))
	for k, v := range r.m {
		out[k] = v
	}
	return out
}
