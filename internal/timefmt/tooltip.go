package timefmt

import (
	"fmt"
	"strings"
	"time"
)

// Tooltip describes an instant in local time and its elapsed age.
func Tooltip(stamp, now time.Time) string {
	if stamp.IsZero() {
		return ""
	}
	d := now.Sub(stamp)
	future := d < 0
	if future {
		d = -d
	}
	seconds := int64(d / time.Second)
	units := []struct {
		size   int64
		suffix string
	}{{86400, "d"}, {3600, "h"}, {60, "m"}, {1, "s"}}
	var parts []string
	for _, unit := range units {
		n := seconds / unit.size
		seconds %= unit.size
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%d%s", n, unit.suffix))
		}
		if len(parts) == 2 { //nolint:mnd // Show the two largest nonzero units.
			break
		}
	}
	if len(parts) == 0 {
		parts = append(parts, "0s")
	}
	age := strings.Join(parts, "") + " ago"
	if future {
		age = "in " + strings.Join(parts, "")
	}
	//nolint:gosmopolitan // Show timestamps in the user's local time.
	return stamp.Local().
		Format("2006-01-02 15:04:05 MST") +
		" · " + age
}
