// Package status provides a concurrency-safe registry holding the
// two independent results per server — the ICMP ping result and the
// TCP port result — shared between the probe engines (writers) and
// the Telegram bot (reader, for the /status command).
package status

import (
	"sync"
	"time"
)

// State is the liveness state of one check of a server.
type State string

const (
	// StateUnknown is set before the first probe completes.
	StateUnknown State = "unknown"
	// StateUp means the check answered the latest probes.
	StateUp State = "up"
	// StateDown means the check failed enough consecutive probes.
	StateDown State = "down"
)

// Status is the latest known result for one check of one server.
type Status struct {
	State     State
	LastCheck time.Time
	LastErr   string
	DownSince time.Time // zero unless State is down
}

// Registry is a concurrency-safe store keyed by alias with two
// independent slots per server: the ping check and the port check.
type Registry struct {
	mu   sync.RWMutex
	ping map[string]Status
	port map[string]Status
}

// NewRegistry pre-fills both checks of every alias with StateUnknown
// so /status can list every target from the very start.
func NewRegistry(aliases []string) *Registry {
	r := &Registry{
		ping: make(map[string]Status, len(aliases)),
		port: make(map[string]Status, len(aliases)),
	}
	for _, a := range aliases {
		r.ping[a] = Status{State: StateUnknown}
		r.port[a] = Status{State: StateUnknown}
	}
	return r
}

// UpdatePing records the latest ICMP ping result for alias.
func (r *Registry) UpdatePing(alias string, s Status) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ping[alias] = s
}

// UpdatePort records the latest TCP port result for alias.
func (r *Registry) UpdatePort(alias string, s Status) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.port[alias] = s
}

// PingSnapshot returns a copy of all ping results keyed by alias.
func (r *Registry) PingSnapshot() map[string]Status {
	return r.snapshot(r.ping)
}

// PortSnapshot returns a copy of all port results keyed by alias.
func (r *Registry) PortSnapshot() map[string]Status {
	return r.snapshot(r.port)
}

func (r *Registry) snapshot(m map[string]Status) map[string]Status {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make(map[string]Status, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
