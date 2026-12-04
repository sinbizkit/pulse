// Package portcheck probes the configured servers' TCP ports: a
// completed handshake counts as the port being available.
package portcheck

import (
	"context"
	"net"
	"strconv"
	"time"

	"golang.org/x/sync/errgroup"

	"pulse/probe"
	"pulse/status"
)

// Port is the TCP port every server is checked on.
const Port = 443

// Checker runs one TCP connect probe goroutine per target.
type Checker struct {
	targets  []probe.Target
	interval time.Duration
	timeout  time.Duration
	port     int
	reg      *status.Registry
	events   chan<- probe.Event
}

// New creates a Checker probing the standard port. A timeout of zero
// or less defaults to half the interval (with a 1s floor).
func New(targets []probe.Target, interval, timeout time.Duration, reg *status.Registry, events chan<- probe.Event) *Checker {
	return newChecker(targets, interval, timeout, reg, events, Port)
}

// newChecker allows tests to probe an arbitrary port.
func newChecker(targets []probe.Target, interval, timeout time.Duration, reg *status.Registry, events chan<- probe.Event, port int) *Checker {
	if timeout <= 0 {
		timeout = interval / 2
		if timeout < time.Second {
			timeout = time.Second
		}
	}
	return &Checker{
		targets:  targets,
		interval: interval,
		timeout:  timeout,
		port:     port,
		reg:      reg,
		events:   events,
	}
}

// Run probes every target every interval until ctx is cancelled. It
// returns nil on graceful shutdown and the first hard error otherwise.
func (c *Checker) Run(ctx context.Context) error {
	g, gctx := errgroup.WithContext(ctx)
	for _, t := range c.targets {
		t := t
		g.Go(func() error {
			return c.runServer(gctx, t)
		})
	}
	return g.Wait()
}

// runServer runs the probe loop for a single target.
//
// Unlike the ICMP pinger there is no endpoint recycling here: each
// probe is a stateless dial, so there is no socket identity whose
// NAT/conntrack state could get wedged by a connectivity blip.
func (c *Checker) runServer(ctx context.Context, t probe.Target) error {
	addr := net.JoinHostPort(t.Host, strconv.Itoa(c.port))

	tick := time.NewTicker(c.interval)
	defer tick.Stop()

	m := probe.NewStateMachine(t.Alias, t.Host, c.port)

	for {
		probeErr := c.probe(addr)
		st, ev := m.Result(time.Now(), probeErr)
		c.reg.UpdatePort(t.Alias, st)
		if ev != nil {
			c.emit(ctx, *ev)
		}

		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

// probe dials addr; a completed handshake means the port is
// available. The connection is closed immediately: this check is
// about TCP reachability, not about the service behind the port.
func (c *Checker) probe(addr string) error {
	conn, err := net.DialTimeout("tcp4", addr, c.timeout)
	if err != nil {
		return err
	}
	conn.Close()
	return nil
}

// emit sends ev to the events channel unless ctx is cancelled first.
func (c *Checker) emit(ctx context.Context, ev probe.Event) {
	select {
	case c.events <- ev:
	case <-ctx.Done():
	}
}
