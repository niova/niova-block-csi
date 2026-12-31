package node

import (
	"slices"
	"strings"
	"testing"
)

func TestEnvironment(t *testing.T) {
	t.Setenv("NIOVA_BIN_PATH", "/opt/niova")
	t.Setenv("NIOVA_GOSSIP_PATH", "/etc/niova/gossipNodes")
	t.Setenv("NIOVA_GOSSIP_KEY", "key")
	t.Setenv("NIOVA_CP_PROXY_ADDR", "")
	um := NewUblkManager("client")
	um.getBinaryPath()
	if um.ublkBinary != "/opt/niova/bin/niova-ublk" || um.ublkCLI != "/opt/niova/sbin/ublk" {
		t.Errorf("binaries %s, %s", um.ublkBinary, um.ublkCLI)
	}

	env := um.environment()
	for _, want := range []string{"LD_LIBRARY_PATH=/opt/niova/lib", "NIOVA_GOSSIP_PATH=/etc/niova/gossipNodes", "NIOVA_GOSSIP_KEY=key"} {
		if !slices.Contains(env, want) {
			t.Errorf("no %s in %v", want, env)
		}
	}

	t.Setenv("NIOVA_CP_PROXY_ADDR", "10.0.0.1:8082")
	env = um.environment()
	if !slices.Contains(env, "NIOVA_CP_PROXY_ADDR=10.0.0.1:8082") {
		t.Errorf("no address in %v", env)
	}
	for _, e := range env {
		if strings.HasPrefix(e, "NIOVA_GOSSIP") {
			t.Errorf("%s would override the address", e)
		}
	}
}
