package upgrade

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// WatchInterval is how often Watch looks for a new release.
const WatchInterval = 12 * time.Hour

// watchDelay is the wait before the first check, to give the network a
// moment after boot. Tests shorten it.
var watchDelay = 2 * time.Minute

// Watch checks for a newer release now and then every WatchInterval, and
// calls found once per new release tag. The last tag reported is kept in
// stateFile so a restart doesn't report it again. Dev builds never check.
func Watch(ctx context.Context, current, stateFile string, check func(context.Context, string) (*Check, error), found func(*Check)) {
	if current == "dev" || current == "" {
		return
	}
	if check == nil {
		check = CheckFor
	}
	var st struct {
		Reported string `json:"reported"`
	}
	if b, err := os.ReadFile(stateFile); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	once := func() {
		cctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		c, err := check(cctx, current)
		if err != nil || !c.Available || c.Latest == st.Reported {
			return
		}
		st.Reported = c.Latest
		if b, err := json.Marshal(st); err == nil {
			_ = os.MkdirAll(filepath.Dir(stateFile), 0o700)
			_ = os.WriteFile(stateFile, b, 0o600)
		}
		found(c)
	}
	t := time.NewTimer(watchDelay)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			once()
			t.Reset(WatchInterval)
		}
	}
}
