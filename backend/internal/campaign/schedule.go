package campaign

import (
	"errors"
	"fmt"
	"time"
)

// Scheduled send (D-13). The marketer picks a local time. Approval sets next_attempt_at of every row to it.
// No scheduler loop exists: the claim filter next_attempt_at <= now() holds the rows.
const (
	// scheduleLayout is the value of an HTML datetime-local input.
	scheduleLayout = "2006-01-02T15:04"
	// scheduleTolerance: a time up to this far in the past counts as now. The marketer needs time to click.
	scheduleTolerance = time.Minute
	// scheduleHorizon is the farthest time that approval accepts.
	scheduleHorizon = 30 * 24 * time.Hour
)

var (
	// ErrBadSchedule: the text is not "YYYY-MM-DDTHH:MM".
	ErrBadSchedule = errors.New("campaign: schedule has a bad format")
	// ErrInvalidSchedule: the time is in the past or too far in the future.
	ErrInvalidSchedule = errors.New("campaign: schedule is out of range")
)

// istanbul is the zone of segment time rules and of the schedule input (D-06).
var istanbul = mustLocation("Europe/Istanbul")

func mustLocation(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(fmt.Sprintf("campaign: load location %s: %v", name, err))
	}
	return loc
}

// ParseSchedule reads a local time in Europe/Istanbul. The zero time means "send now":
// the input is empty or it is at most one minute in the past. A time in the future gives that instant.
// A time more than one minute in the past or more than 30 days ahead returns ErrInvalidSchedule.
func ParseSchedule(local string, now time.Time) (time.Time, error) {
	if local == "" {
		return time.Time{}, nil
	}
	t, err := time.ParseInLocation(scheduleLayout, local, istanbul)
	if err != nil {
		return time.Time{}, ErrBadSchedule
	}
	switch {
	case t.Before(now.Add(-scheduleTolerance)):
		return time.Time{}, ErrInvalidSchedule
	case t.After(now.Add(scheduleHorizon)):
		return time.Time{}, ErrInvalidSchedule
	case !t.After(now):
		return time.Time{}, nil
	}
	return t.UTC(), nil
}
