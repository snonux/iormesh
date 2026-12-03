package main

import "testing"

// TestUDPCommands: the mesh-node's UDP commands work on loopback, no root
// needed: a service echoes to a connected client, an unconnected one and
// a pair, and udpclose ends them all.
func TestUDPCommands(t *testing.T) {
	var u udpNode
	t.Cleanup(func() { _ = u.close() })
	do := func(cmd, arg string) string {
		t.Helper()
		answer, err := udpCommands[cmd](&u, arg)
		if err != nil {
			t.Fatalf("%s %s: %v", cmd, arg, err)
		}
		return answer
	}
	do("udpserve", "127.0.0.1:0")
	service := u.socks[0].LocalAddr().String()
	do("udpreuse", "127.0.0.1:0")
	if local := do("udpdial", service); local == "" {
		t.Fatal("udpdial named no local address")
	}
	if local := do("udpdial", service+" 127.0.0.1:0"); local == "" {
		t.Fatal("udpdial from an address named no local address")
	}
	if local := do("udpsend", service); local == "" {
		t.Fatal("udpsend named no local address")
	}
	do("udppair", "127.0.0.1:0 "+service)
	do("udpping", "")
	do("udpclose", "")
	if len(u.socks)+len(u.dialed) != 0 {
		t.Fatal("udpclose left sockets")
	}
}

// TestUDPCommandErrors: a bad address fails the command.
func TestUDPCommandErrors(t *testing.T) {
	var u udpNode
	t.Cleanup(func() { _ = u.close() })
	for cmd, arg := range map[string]string{"udpserve": "no address", "udpdial": "no address",
		"udppair": "bad local 127.0.0.1:9", "udpsend": "no address"} {
		if _, err := udpCommands[cmd](&u, arg); err == nil {
			t.Errorf("%s %q did not fail", cmd, arg)
		}
	}
}
