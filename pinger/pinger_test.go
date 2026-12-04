package pinger

import (
	"testing"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
)

func TestMatchEchoReply(t *testing.T) {
	build := func(typ icmp.Type, seq int) []byte {
		m := icmp.Message{
			Type: typ, Code: 0,
			Body: &icmp.Echo{ID: 1, Seq: seq, Data: []byte(probeData)},
		}
		b, err := m.Marshal(nil)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		return b
	}

	valid := build(ipv4.ICMPTypeEchoReply, 5)
	if !matchEchoReply(valid, 5) {
		t.Error("expected a match for the probe's own sequence")
	}
	if matchEchoReply(valid, 6) {
		t.Error("a reply with a stale sequence must be discarded, not matched")
	}
	if matchEchoReply(build(ipv4.ICMPTypeEcho, 5), 5) {
		t.Error("an echo request must not match")
	}
	if matchEchoReply(valid[:4], 5) {
		t.Error("a truncated datagram must not match")
	}
	// The wire sequence field is 16-bit: matching must behave exactly
	// like the uint16 counter at the 65535 -> 0 wrap.
	if !matchEchoReply(build(ipv4.ICMPTypeEchoReply, 65535), 65535) {
		t.Error("expected a match for seq 65535")
	}
	if !matchEchoReply(build(ipv4.ICMPTypeEchoReply, 0), 0) {
		t.Error("expected a match for the wrapped-around seq 0")
	}
	if matchEchoReply(build(ipv4.ICMPTypeEchoReply, 65535), 0) {
		t.Error("seq 65535 and wrapped 0 are different probes")
	}
}
