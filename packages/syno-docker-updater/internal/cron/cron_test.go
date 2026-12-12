package cron

import (
	"testing"
	"time"

	"syno-docker-updater/internal/config"
)

func TestCronParseAndNext(t *testing.T) {
	e, err := Parse("0 4 * * 0")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	// Tuesday 2026-12-08 09:00
	loc := time.FixedZone("CST", 8*3600)
	from := time.Date(2026, 12, 8, 9, 0, 0, 0, loc)
	next, ok := e.Next(from)
	if !ok {
		t.Fatalf("Next returned false")
	}
	// Sunday 2026-12-13 04:00
	want := time.Date(2026, 12, 13, 4, 0, 0, 0, loc)
	if !next.Equal(want) {
		t.Fatalf("Next = %v, want %v", next, want)
	}
}

func TestCronStepsAndRanges(t *testing.T) {
	e, err := Parse("*/15 2-4 1,15 * *")
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	loc := time.UTC
	if !e.Matches(time.Date(2026, 12, 1, 2, 30, 0, 0, loc)) {
		t.Fatalf("expected match at 2026-12-01 02:30")
	}
	if e.Matches(time.Date(2026, 12, 2, 2, 30, 0, 0, loc)) {
		t.Fatalf("unexpected match on day 2")
	}
	if e.Matches(time.Date(2026, 12, 1, 5, 0, 0, 0, loc)) {
		t.Fatalf("unexpected match at hour 5")
	}
}

func TestIsDueAndInterval(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 12, 8, 4, 0, 12, 0, loc)
	daily := config.SchedulePolicy{
		Enabled:   true,
		Frequency: "daily",
		TimeOfDay: "04:00",
	}
	if !IsDue(daily, now, time.Time{}) {
		t.Fatalf("expected daily policy to be due at 04:00")
	}
	// Already ran this minute -> should not re-trigger
	if IsDue(daily, now, time.Date(2026, 12, 8, 4, 0, 1, 0, loc)) {
		t.Fatalf("should not re-trigger in same minute")
	}

	interval := config.SchedulePolicy{
		Enabled:       true,
		Frequency:     "interval_hours",
		IntervalHours: 6,
	}
	if IsDue(interval, now, now.Add(-5*time.Hour)) {
		t.Fatalf("should not be due after 5h for 6h interval")
	}
	if !IsDue(interval, now, now.Add(-6*time.Hour)) {
		t.Fatalf("should be due after 6h for 6h interval")
	}
}
