// Package probe holds the types shared by Pulse's probe engines (the
// ICMP pinger and the TCP port check): targets, events, and the state
// machine that folds probe outcomes into up/down states.
package probe

import (
	"time"

	"pulse/status"
)

// FailThreshold is the number of consecutive failed probes before a
// check of a server is declared down.
const FailThreshold = 3

// Target is a single server to monitor.
type Target struct {
	Alias string
	Host  string
}

// Event reports a state transition of one check of a server. Port
// identifies the check: 0 means the ICMP ping check, a non-zero value
// the TCP check of that port.
type Event struct {
	Alias    string
	Host     string
	Port     int
	From     status.State
	To       status.State
	At       time.Time
	Err      string        // last probe error; set when To is down.
	Downtime time.Duration // how long the check was down; set when To is up.
}

// StateMachine tracks the liveness of one check of one server and
// decides when a probe outcome changes its state enough to be
// reported.
type StateMachine struct {
	alias, host string
	port        int
	state       status.State
	failures    int
	downSince   time.Time
}

// NewStateMachine creates a machine for one check of one server; port
// follows the same convention as Event.Port.
func NewStateMachine(alias, host string, port int) *StateMachine {
	return &StateMachine{alias: alias, host: host, port: port, state: status.StateUnknown}
}

// Result folds one probe outcome into the state. It returns the
// status to record and, when the state transitioned, the event to
// report.
func (m *StateMachine) Result(now time.Time, probeErr error) (status.Status, *Event) {
	if probeErr == nil {
		m.failures = 0
		if m.state == status.StateDown {
			from := m.state
			m.state = status.StateUp
			downSince := m.downSince
			m.downSince = time.Time{}
			return status.Status{State: m.state, LastCheck: now}, &Event{
				Alias: m.alias, Host: m.host, Port: m.port,
				From: from, To: m.state, At: now,
				Downtime: now.Sub(downSince),
			}
		}
		// First successful probe (unknown -> up): no event, the bot's
		// startup message already lists every server.
		m.state = status.StateUp
		return status.Status{State: m.state, LastCheck: now}, nil
	}

	m.failures++
	if m.failures >= FailThreshold && m.state != status.StateDown {
		from := m.state
		m.state = status.StateDown
		m.downSince = now
		return status.Status{
			State: m.state, LastCheck: now,
			LastErr: probeErr.Error(), DownSince: now,
		}, &Event{
			Alias: m.alias, Host: m.host, Port: m.port,
			From: from, To: m.state, At: now,
			Err: probeErr.Error(),
		}
	}
	// Below the threshold or already down: keep the recorded DownSince
	// (every probe result overwrites the whole registry entry, so
	// dropping it here would reset the /status "down since" line).
	return status.Status{
		State: m.state, LastCheck: now,
		LastErr: probeErr.Error(), DownSince: m.downSince,
	}, nil
}
