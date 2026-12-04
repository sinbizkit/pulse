// Package pinger probes the configured servers with ICMP echo requests
// and reports state changes (down/up) through an event channel.
//
// It uses unprivileged ICMP datagram endpoints (SOCK_DGRAM), which on
// Linux require the net.ipv4.ping_group_range sysctl to cover the
// daemon's group. See the project README for details.
package pinger

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"sync/atomic"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
	"golang.org/x/sync/errgroup"

	"pulse/probe"
	"pulse/status"
)

// probeData marks Pulse's echo requests so stray replies can be spotted.
const probeData = "pulse-probe"

// recycleThreshold is the number of consecutive failed probes after
// which the ICMP endpoint is recreated to obtain a fresh ICMP
// identifier (and with it, fresh NAT/conntrack state).
const recycleThreshold = 2 * probe.FailThreshold

// Pinger runs one probing goroutine per target.
type Pinger struct {
	targets  []probe.Target
	interval time.Duration
	timeout  time.Duration
	reg      *status.Registry
	events   chan<- probe.Event
}

// New creates a Pinger. A timeout of zero or less defaults to half the
// interval (with a 1s floor).
func New(targets []probe.Target, interval, timeout time.Duration, reg *status.Registry, events chan<- probe.Event) *Pinger {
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
func (p *Pinger) runServer(ctx context.Context, t probe.Target, id int) error {
	conn, err := icmp.ListenPacket("udp4", "0.0.0.0")
	if err != nil {
		return fmt.Errorf("server %q (%s): open ICMP endpoint: %w", t.Alias, t.Host, err)
	}
	defer func() { conn.Close() }()

	// The sequence counter must be 16-bit: the ICMP echo sequence
	// field on the wire is uint16, and the kernel echoes it back
	// verbatim. A wider counter would desync from the replies and
	// fail every probe after the 65536th (about 23 days at 30s).
	seq := uint16(0)
	// Consecutive failed probes on the current endpoint; drives the
	// endpoint recycling below.
	misfires := 0

	tick := time.NewTicker(p.interval)
	defer tick.Stop()

	m := probe.NewStateMachine(t.Alias, t.Host, 0)

	for {
		probeErr := p.probe(conn, id, &seq, t.Host)
		st, ev := m.Result(time.Now(), probeErr)
		p.reg.UpdatePing(t.Alias, st)
		if ev != nil {
			p.emit(ctx, *ev)
		}

		if probeErr == nil {
			misfires = 0
		} else {
			misfires++
			if misfires >= recycleThreshold {
				// A connectivity blip can wedge the NAT/conntrack state
				// tied to this endpoint's ICMP identifier: even once the
				// server is reachable again, replies keep flowing to the
				// stale mapping. A fresh endpoint gets a new identifier
				// and a fresh NAT path, which recovers the flow.
				fresh, err := icmp.ListenPacket("udp4", "0.0.0.0")
				if err != nil {
					slog.Warn("failed to reopen ICMP endpoint; keeping the current one",
						"alias", t.Alias, "host", t.Host, "err", err)
				} else {
					conn.Close()
					conn = fresh
					slog.Info("recycled ICMP endpoint", "alias", t.Alias, "host", t.Host)
				}
				misfires = 0
			}
		}

		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

// probe sends one ICMP echo request to host and waits for the reply
// matching this probe's sequence. Stale replies left over by earlier
// probes are discarded until the deadline; the probe fails only when
// the matching reply does not arrive in time.
func (p *Pinger) probe(conn *icmp.PacketConn, id int, seq *uint16, host string) error {
	dst, err := net.ResolveIPAddr("ip4", host)
	if err != nil {
		return fmt.Errorf("resolve: %w", err)
	}

	*seq++
	msg := icmp.Message{
		Type: ipv4.ICMPTypeEcho,
		Code: 0,
		Body: &icmp.Echo{ID: id, Seq: int(*seq), Data: []byte(probeData)},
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
	for {
		n, _, err := conn.ReadFrom(rb)
		if err != nil {
			return fmt.Errorf("await reply: %w", err)
		}
		if matchEchoReply(rb[:n], *seq) {
			return nil
		}
		// Not this probe's reply — a stale one left over by an
		// earlier probe, or an unrelated datagram. Discard it and keep
		// waiting until the matching reply or the deadline.
	}
}

// matchEchoReply reports whether b is the echo reply for probe seq.
//
// On Linux unprivileged ICMP endpoints the kernel rewrites the echo
// identifier of outgoing requests to the socket's port and
// demultiplexes the replies back to the socket, so identifier checks
// are pointless here; the 16-bit sequence number distinguishes this
// probe's reply from stale ones.
func matchEchoReply(b []byte, seq uint16) bool {
	rm, err := icmp.ParseMessage(ipv4.ICMPTypeEchoReply.Protocol(), b)
	if err != nil {
		return false
	}
	if rm.Type != ipv4.ICMPTypeEchoReply {
		return false
	}
	echo, ok := rm.Body.(*icmp.Echo)
	return ok && echo.Seq == int(seq)
}

// emit sends ev to the events channel unless ctx is cancelled first.
func (p *Pinger) emit(ctx context.Context, ev probe.Event) {
	select {
	case p.events <- ev:
	case <-ctx.Done():
	}
}
