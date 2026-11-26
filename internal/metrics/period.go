package metrics

import (
	"errors"
	"fmt"
	"time"
)

// Window is the half open interval [From, To) in UTC. Zero bounds are open.
type Window struct{ From, To time.Time }

// Bounded reports whether any bound is set.
func (w Window) Bounded() bool { return !w.From.IsZero() || !w.To.IsZero() }

// ResolvePeriod turns a named period (today, yesterday, 7d, 30d, all) or an
// inclusive from/to date range into UTC bounds of local calendar days. "7d"
// and "30d" include today.
func ResolvePeriod(period, from, to string, now time.Time, loc *time.Location) (Window, error) {
	var w Window
	if from != "" || to != "" {
		if period != "" {
			return w, errors.New("use either a period or from/to dates")
		}
		day := func(s string) (time.Time, error) {
			t, err := time.ParseInLocation(time.DateOnly, s, loc)
			if err != nil {
				return t, fmt.Errorf("date %q is not YYYY-MM-DD", s)
			}
			return t, nil
		}
		if from != "" {
			t, err := day(from)
			if err != nil {
				return w, err
			}
			w.From = t.UTC()
		}
		if to != "" {
			t, err := day(to)
			if err != nil {
				return w, err
			}
			w.To = t.AddDate(0, 0, 1).UTC()
		}
		if from != "" && to != "" && !w.From.Before(w.To) {
			return Window{}, errors.New("from is after to")
		}
		return w, nil
	}
	if period == "all" {
		return w, nil
	}
	y, m, d := now.In(loc).Date()
	// Calendar arithmetic, not 24h steps, so that DST days stay whole.
	day := func(offset int) time.Time { return time.Date(y, m, d+offset, 0, 0, 0, 0, loc).UTC() }
	switch period {
	case "today":
		return Window{day(0), day(1)}, nil
	case "yesterday":
		return Window{day(-1), day(0)}, nil
	case "7d":
		return Window{day(-6), day(1)}, nil
	case "30d":
		return Window{day(-29), day(1)}, nil
	}
	return w, fmt.Errorf("unknown period %q (today, yesterday, 7d, 30d, all)", period)
}
