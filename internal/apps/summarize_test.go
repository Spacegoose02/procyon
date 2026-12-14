package apps

import (
	"slices"
	"testing"

	"github.com/Spacegoose02/procyon/internal/docker"
)

func TestSummarize(t *testing.T) {
	c := func(name, state string) docker.Container { return docker.Container{Name: name, State: state, Status: state} }
	cases := []struct {
		name       string
		cs         []docker.Container
		state      string
		restarting []string
	}{
		{"none", nil, "missing", nil},
		{"single crash loop", []docker.Container{c("a", "restarting")}, "restarting", []string{"a"}},
		{"all running", []docker.Container{c("a", "running"), c("b", "running")}, "running", nil},
		{"all stopped", []docker.Container{c("a", "exited"), c("b", "exited")}, "exited", nil},
		{"some stopped", []docker.Container{c("a", "running"), c("b", "exited")}, "partial", nil},
		// The trailmark case: the main container crash loops next to a running one and a finished one-shot.
		{"crash loop beside running", []docker.Container{c("trailmark", "restarting"), c("trailmark-ollama", "running"), c("trailmark-ollama-pull", "exited")}, "partial", []string{"trailmark"}},
		// Nothing runs, but one container crash loops: still active, so Stop must show.
		{"crash loop beside stopped", []docker.Container{c("a", "exited"), c("b", "restarting")}, "partial", []string{"b"}},
		{"all restarting", []docker.Container{c("a", "restarting"), c("b", "restarting")}, "restarting", []string{"a", "b"}},
		{"all paused", []docker.Container{c("a", "paused"), c("b", "paused")}, "paused", nil},
	}
	for _, tc := range cases {
		state, _, _, restarting := summarize(tc.cs, "missing", "not created")
		if state != tc.state || !slices.Equal(restarting, tc.restarting) {
			t.Errorf("%s: got %q %v, want %q %v", tc.name, state, restarting, tc.state, tc.restarting)
		}
	}
}
