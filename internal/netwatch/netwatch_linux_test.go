//go:build linux

package netwatch

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestWatch_FiresOnInterfaceChange(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires root to add a dummy interface")
	}
	if _, err := exec.LookPath("ip"); err != nil {
		t.Skip("requires `ip` command")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	events, err := Watch(ctx)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}

	// Drain any startup events.
	drainFor := time.NewTimer(200 * time.Millisecond)
	for draining := true; draining; {
		select {
		case <-events:
		case <-drainFor.C:
			draining = false
		}
	}

	const ifname = "ddnstest0"
	if out, err := exec.Command("ip", "link", "add", ifname, "type", "dummy").CombinedOutput(); err != nil {
		t.Fatalf("ip link add: %v: %s", err, out)
	}
	t.Cleanup(func() {
		_ = exec.Command("ip", "link", "del", ifname).Run()
	})

	select {
	case <-events:
		// got an event, success
	case <-time.After(2 * time.Second):
		t.Fatal("no event received within 2s of `ip link add`")
	}
}

func TestWatch_ChannelClosesOnContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	events, err := Watch(ctx)
	if err != nil {
		t.Fatalf("Watch: %v", err)
	}
	cancel()
	deadline := time.After(2 * time.Second)
	for {
		select {
		case _, ok := <-events:
			if !ok {
				return
			}
			// got an event; keep draining until close
		case <-deadline:
			t.Fatal("channel did not close within 2s of cancel")
		}
	}
}
