package campaign

import (
	"errors"
	"testing"
	"time"
)

func TestParseSchedule(t *testing.T) {
	// 2026-12-01 12:00 UTC is 15:00 in Istanbul (UTC+3, no daylight saving).
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	at := func(h, m int) time.Time { return time.Date(2026, 12, 1, h, m, 0, 0, time.UTC) }

	tests := []struct {
		name    string
		in      string
		want    time.Time
		wantErr error
	}{
		{"empty sends now", "", time.Time{}, nil},
		{"one hour ahead", "2026-12-01T16:00", at(13, 0), nil},
		{"one minute ahead", "2026-12-01T15:01", at(12, 1), nil},
		{"same minute as now is now", "2026-12-01T15:00", time.Time{}, nil},
		{"exactly one minute in the past is now", "2026-12-01T14:59", time.Time{}, nil},
		{"two minutes in the past", "2026-12-01T14:58", time.Time{}, ErrInvalidSchedule},
		{"yesterday", "2026-11-30T15:00", time.Time{}, ErrInvalidSchedule},
		{"30 days ahead", "2026-12-31T15:00", time.Date(2026, 12, 31, 12, 0, 0, 0, time.UTC), nil},
		{"30 days and one minute ahead", "2026-12-31T15:01", time.Time{}, ErrInvalidSchedule},
		{"bad format with seconds", "2026-12-01T16:00:00", time.Time{}, ErrBadSchedule},
		{"bad format with zone", "2026-12-01T16:00Z", time.Time{}, ErrBadSchedule},
		{"bad format text", "tomorrow", time.Time{}, ErrBadSchedule},
		{"bad date", "2026-13-01T16:00", time.Time{}, ErrBadSchedule},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseSchedule(tc.in, now)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if !got.Equal(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestParseScheduleUsesIstanbul(t *testing.T) {
	// A server in UTC must not move the input. 09:00 in Istanbul is 06:00 UTC.
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	got, err := ParseSchedule("2026-12-01T09:00", now)
	if err != nil {
		t.Fatal(err)
	}
	if want := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
