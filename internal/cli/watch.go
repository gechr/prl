package cli

import (
	"time"

	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
)

const (
	WatchMaxInterval = 1 * time.Minute // ceiling: many results
	watchScalePer    = 1 * time.Second // additional delay per result
)

const (
	WatchIdleDecay = 45 * time.Minute // no interaction for this long -> interval reaches watchIdleMax
)

// WatchInterval returns a refresh duration scaled by result count:
// fewer results refresh faster, more results refresh slower to conserve API calls.
func WatchInterval(n int) time.Duration {
	d := constant.WatchMinInterval + time.Duration(n)*watchScalePer
	if d > WatchMaxInterval {
		return WatchMaxInterval
	}
	return github.RefreshCooldownDelay(d)
}
