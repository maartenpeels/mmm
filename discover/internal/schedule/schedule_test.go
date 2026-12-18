package schedule

import (
	"context"
	"testing"
	"time"
)

func TestNext(t *testing.T) {
	ams, _ := time.LoadLocation("Europe/Amsterdam")
	tests := []struct {
		name string
		now  time.Time
		want time.Time
	}{
		{"later today", time.Date(2026, 1, 1, 2, 0, 0, 0, time.UTC), time.Date(2026, 1, 1, 3, 0, 0, 0, time.UTC)},
		{"exactly now rolls to tomorrow", time.Date(2026, 1, 1, 3, 0, 0, 0, time.UTC), time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)},
		{"month end", time.Date(2026, 1, 31, 4, 0, 0, 0, time.UTC), time.Date(2026, 2, 1, 3, 0, 0, 0, time.UTC)},
		{"local time zone", time.Date(2026, 6, 1, 1, 0, 0, 0, ams), time.Date(2026, 6, 1, 3, 0, 0, 0, ams)},
	}
	for _, tt := range tests {
		got, err := Next(tt.now, "03:00")
		if err != nil || !got.Equal(tt.want) {
			t.Errorf("%s: got %v, %v; want %v", tt.name, got, err, tt.want)
		}
	}
	if _, err := Next(time.Now(), "3am"); err == nil {
		t.Error("want an error for a bad time")
	}
}

func TestDailyStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() {
		done <- Daily(ctx, "03:00", func(context.Context) { t.Error("job must not run") }, func(time.Time) { cancel() })
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Daily did not return after cancel")
	}
}
