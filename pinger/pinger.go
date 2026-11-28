// Package pinger probes the configured servers with ICMP echo requests
// and reports state changes (down/up) through an event channel.
//
// It uses unprivileged ICMP datagram endpoints (SOCK_DGRAM), which on
// Linux require the net.ipv4.ping_group_range sysctl to cover the
// daemon's group. See the project README for details.
package pinger

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"sync/atomic"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/sync/errgroup"

	"pulse/status"
)

// probeData marks Pulse's echo requests so stray replies can be spotted.
const probeData = "pulse-probe"

// Target is a single server to monitor.
type Target struct {
	Alias string
	Host  string
}

// Event reports a server state transition.
type Event struct {
	Alias    string
	Host     string
	From     status.State
	To       status.State
	At       time.Time
	Err      string        // last probe error; set when To is down.
	Downtime time.Duration // how long the server was down; set when To is up.
}

// Pinger runs one probing goroutine per target.
type Pinger struct {
	targets  []Target
	interval time.Duration
	timeout  time.Duration
	reg      *status.Registry
	events   chan<- Event
}

// New creates a Pinger. A timeout of zero or less defaults to half the
// interval (with a 1s floor).
func New(targets []Target, interval, timeout time.Duration, reg *status.Registry, events chan<- Event) *Pinger {
	if timeout <= 0 {
		timeout = interval / 2
		if timeout < time.Second {
			timeout = time.Second
		}
	}
	return &Pinger{
		targets:  targets,
		interval: interval,
		timeout:  timeout,
		reg:      reg,
		events:   events,
	}
}

// Run probes every target every interval until ctx is cancelled. It
// returns nil on graceful shutdown and the first hard error otherwise.
func (p *Pinger) Run(ctx context.Context) error {
	g, gctx := errgroup.WithContext(ctx)
	var id uint32
	for _, t := range p.targets {
		t := t
		id := int((uint32(os.Getpid()) + atomic.AddUint32(&id, 1)) & 0xffff)
		g.Go(func() error {
			return p.runServer(gctx, t, id)
		})
	}
	return g.Wait()
}

// runServer runs the probe loop for a single target.
func (p *Pinger) runServer(ctx context.Context, t Target, id int) error {
	conn, err := icmp.ListenPacket("udp4", "0.0.0.0")
	if err != nil {
		return fmt.Errorf("server %q (%s): open ICMP endpoint: %w", t.Alias, t.Host, err)
	}
	defer conn.Close()

	seq := 0
	tick := time.NewTicker(p.interval)
	defer tick.Stop()

	m := newStateMachine(t.Alias, t.Host)

	for {
		probeErr := p.probe(conn, id, &seq, t.Host)
		st, ev := m.result(time.Now(), probeErr)
		p.reg.Update(t.Alias, st)
		if ev != nil {
			p.emit(ctx, *ev)
		}

		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

// failThreshold is the number of consecutive failed probes before a
// server is declared down.
const failThreshold = 3

// stateMachine tracks the liveness of one server and decides when a
// probe outcome changes its state enough to be reported.
type stateMachine struct {
	alias, host string
	state       status.State
	failures    int
	downSince   time.Time
}

func newStateMachine(alias, host string) *stateMachine {
	return &stateMachine{alias: alias, host: host, state: status.StateUnknown}
}

// result folds one probe outcome into the state. It returns the status
// to record and, when the state transitioned, the event to report.
func (m *stateMachine) result(now time.Time, probeErr error) (status.Status, *Event) {
	if probeErr == nil {
		m.failures = 0
		if m.state == status.StateDown {
			from := m.state
			m.state = status.StateUp
			return status.Status{State: m.state, LastCheck: now}, &Event{
				Alias: m.alias, Host: m.host,
				From: from, To: m.state, At: now,
				Downtime: now.Sub(m.downSince),
			}
		}
		// First successful probe (unknown -> up): no event, the bot's
		// startup message already lists every server.
		m.state = status.StateUp
		return status.Status{State: m.state, LastCheck: now}, nil
	}

	m.failures++
	if m.failures >= failThreshold && m.state != status.StateDown {
		from := m.state
		m.state = status.StateDown
		m.downSince = now
		return status.Status{
			State: m.state, LastCheck: now,
			LastErr: probeErr.Error(), DownSince: now,
		}, &Event{
			Alias: m.alias, Host: m.host,
			From: from, To: m.state, At: now,
			Err: probeErr.Error(),
		}
	}
	return status.Status{State: m.state, LastCheck: now, LastErr: probeErr.Error()}, nil
}

// probe sends one ICMP echo request to host and waits for the matching
// reply. It returns nil if the server answered within the timeout.
func (p *Pinger) probe(conn *icmp.PacketConn, id int, seq *int, host string) error {
	dst, err := net.ResolveIPAddr("ip4", host)
	if err != nil {
		return fmt.Errorf("resolve: %w", err)
	}

	*seq++
	msg := icmp.Message{
		Type: ipv4.ICMPTypeEcho,
		Code: 0,
		Body: &icmp.Echo{ID: id, Seq: *seq, Data: []byte(probeData)},
	}
	b, err := msg.Marshal(nil)
	if err != nil {
		return fmt.Errorf("marshal: %w", err)
	}

	if err := conn.SetDeadline(time.Now().Add(p.timeout)); err != nil {
		return fmt.Errorf("set deadline: %w", err)
	}
	if _, err := conn.WriteTo(b, &net.UDPAddr{IP: dst.IP}); err != nil {
		return fmt.Errorf("send: %w", err)
	}

	rb := make([]byte, 1500)
	n, _, err := conn.ReadFrom(rb)
	if err != nil {
		return fmt.Errorf("await reply: %w", err)
	}

	rm, err := icmp.ParseMessage(ipv4.ICMPTypeEchoReply.Protocol(), rb[:n])
	if err != nil {
		return fmt.Errorf("parse reply: %w", err)
	}
	if rm.Type != ipv4.ICMPTypeEchoReply {
		return fmt.Errorf("unexpected ICMP message type %v", rm.Type)
	}
	echo, ok := rm.Body.(*icmp.Echo)
	// The kernel demultiplexes unprivileged ICMP sockets, so any echo
	// reply on this endpoint is ours; the sequence check is a sanity net.
	if !ok || echo.Seq != *seq {
		return errors.New("unmatched ICMP echo reply")
	}
	return nil
}

// emit sends ev to the events channel unless ctx is cancelled first.
func (p *Pinger) emit(ctx context.Context, ev Event) {
	select {
	case p.events <- ev:
	case <-ctx.Done():
	}
}
