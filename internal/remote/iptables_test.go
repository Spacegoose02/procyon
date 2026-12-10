package remote

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// TestRealIptables loads the firewall rules into real iptables and takes
// them out again. It changes the firewall, so it only runs when asked, as
// root, ideally in a throwaway network namespace:
//
//	PROCYON_TEST_IPTABLES=1 unshare -n go test ./internal/remote -run RealIptables
func TestRealIptables(t *testing.T) {
	if os.Getenv("PROCYON_TEST_IPTABLES") != "1" || os.Geteuid() != 0 {
		t.Skip("set PROCYON_TEST_IPTABLES=1 and run as root")
	}
	if _, err := exec.LookPath("iptables"); err != nil {
		t.Skip("no iptables")
	}
	m := New(t.TempDir())
	s := validWG(t)
	for _, p := range []struct{ n, a string }{{"phone", AccessLAN}, {"laptop", AccessFull}, {"tv", AccessServer}} {
		peer, _ := s.NewPeer(p.n, p.a, "", time.Now())
		s.Peers = append(s.Peers, peer)
	}
	ctx := context.Background()
	in, fwd, nat := s.firewall(homeLAN)
	for i := 0; i < 2; i++ { // twice: filling again must not duplicate jumps
		if err := m.fillChain(ctx, "filter", chainInput, "INPUT", in); err != nil {
			t.Fatal(err)
		}
		if err := m.fillChain(ctx, "filter", chainForward, "FORWARD", fwd); err != nil {
			t.Fatal(err)
		}
		if err := m.fillChain(ctx, "nat", chainNAT, "POSTROUTING", nat); err != nil {
			t.Fatal(err)
		}
	}
	out, _ := exec.Command("iptables", "-S").CombinedOutput()
	outNat, _ := exec.Command("iptables", "-t", "nat", "-S").CombinedOutput()
	all := string(out) + string(outNat)
	t.Log(all)
	if strings.Count(all, "-A FORWARD -j PROCYON-WG") != 1 || strings.Count(all, "-A INPUT -j PROCYON-WG-IN") != 1 ||
		!strings.Contains(all, "-A PROCYON-WG -s 10.253.0.2/32 -d 192.168.1.0/24 -i wg-procyon -j ACCEPT") ||
		!strings.Contains(all, "-A PROCYON-WG-NAT -s 10.253.0.0/24 -o eth0 -j MASQUERADE") {
		t.Fatal("rules not loaded as expected")
	}
	m.dropChain(ctx, "filter", chainInput, "INPUT")
	m.dropChain(ctx, "filter", chainForward, "FORWARD")
	m.dropChain(ctx, "nat", chainNAT, "POSTROUTING")
	out, _ = exec.Command("iptables", "-S").CombinedOutput()
	outNat, _ = exec.Command("iptables", "-t", "nat", "-S").CombinedOutput()
	if strings.Contains(string(out)+string(outNat), "PROCYON") {
		t.Fatalf("left behind:\n%s%s", out, outNat)
	}
}
