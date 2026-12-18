// Package schedule runs a job once a day at a fixed local time.
package schedule

import (
	"context"
	"time"
)

// Next returns the first moment after now at clock time at ("HH:MM").
func Next(now time.Time, at string) (time.Time, error) {
	t, err := time.Parse("15:04", at)
	if err != nil {
		return time.Time{}, err
	}
	next := time.Date(now.Year(), now.Month(), now.Day(), t.Hour(), t.Minute(), 0, 0, now.Location())
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return next, nil
}

// Daily calls job every day at at until ctx is done. onWait is told when the
// next run is.
func Daily(ctx context.Context, at string, job func(context.Context), onWait func(time.Time)) error {
	for {
		next, err := Next(time.Now(), at)
		if err != nil {
			return err
		}
		if onWait != nil {
			onWait(next)
		}
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
		job(ctx)
	}
}
