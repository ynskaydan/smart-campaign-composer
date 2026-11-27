package main

import (
	"math/rand/v2"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"
)

var testNow = time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC)

func gen() Dataset { return generate(rand.New(rand.NewPCG(42, 1)), testNow) } //nolint:gosec // Fixed seed for deterministic tests.

func TestGenerateIsDeterministic(t *testing.T) {
	if !reflect.DeepEqual(gen(), gen()) {
		t.Fatal("same seed and same now gave different data")
	}
}

func TestGenerateCounts(t *testing.T) {
	ds := gen()
	tests := []struct {
		name     string
		got      int
		min, max int
	}{
		{"users", len(ds.Users), 5000, 5000},
		{"events", len(ds.Events), 9000, 20000},
		{"consents", len(ds.Consents), 7000, 9000},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got < tc.min || tc.got > tc.max {
				t.Fatalf("got %d, want %d..%d", tc.got, tc.min, tc.max)
			}
		})
	}
}

func TestGenerateAbandonedCartBucket(t *testing.T) {
	ds := gen()
	latestCart := map[int64]time.Time{}
	latestBuy := map[int64]time.Time{}
	for _, e := range ds.Events {
		m := latestCart
		if e.Type == "purchase" {
			m = latestBuy
		}
		if e.OccurredAt.After(m[e.UserID]) {
			m[e.UserID] = e.OccurredAt
		}
	}
	cutoff := testNow.Add(-30 * 24 * time.Hour)
	n := 0
	for id, c := range latestCart {
		if c.After(cutoff) && !latestBuy[id].After(c) {
			n++
		}
	}
	if n < 1700 || n > 2300 {
		t.Fatalf("abandoned-cart users = %d, want about 2000", n)
	}
}

func TestGenerateNoEventNearThirtyDayLine(t *testing.T) {
	lo, hi := testNow.Add(-35*24*time.Hour), testNow.Add(-25*24*time.Hour)
	for _, e := range gen().Events {
		if e.OccurredAt.After(lo) && e.OccurredAt.Before(hi) {
			t.Fatalf("event %v at %v is between 25 and 35 days before now", e.Type, e.OccurredAt)
		}
		if e.OccurredAt.After(testNow.Add(-24 * time.Hour)) {
			t.Fatalf("event at %v is less than 1 day before now", e.OccurredAt)
		}
	}
}

func TestGenerateNameCases(t *testing.T) {
	ds := gen()
	turkish := regexp.MustCompile(`[şğıİçöü]`)
	var hasTurkish, hasEmpty, hasLong bool
	for _, u := range ds.Users {
		hasTurkish = hasTurkish || turkish.MatchString(u.FirstName)
		hasEmpty = hasEmpty || u.FirstName == ""
		hasLong = hasLong || len([]rune(u.FirstName)) >= 25
	}
	if !hasTurkish || !hasEmpty || !hasLong {
		t.Fatalf("turkish=%v empty=%v long=%v, want all true", hasTurkish, hasEmpty, hasLong)
	}
}

func TestGenerateDuplicateGroupsWithOptOut(t *testing.T) {
	ds := gen()
	consent := map[int64]map[string]string{}
	for _, c := range ds.Consents {
		if consent[c.UserID] == nil {
			consent[c.UserID] = map[string]string{}
		}
		consent[c.UserID][c.Channel] = c.Status
	}
	nonDigit := regexp.MustCompile(`\D`)
	tests := []struct {
		channel string
		key     func(User) string
	}{
		{"email", func(u User) string {
			if u.Email == nil {
				return ""
			}
			return strings.ToLower(strings.TrimSpace(*u.Email))
		}},
		{"sms", func(u User) string {
			if u.Phone == nil {
				return ""
			}
			d := nonDigit.ReplaceAllString(*u.Phone, "")
			if len(d) < 10 {
				return ""
			}
			return d[len(d)-10:]
		}},
	}
	for _, tc := range tests {
		t.Run(tc.channel, func(t *testing.T) {
			groups := map[string][]int64{}
			for _, u := range ds.Users {
				if k := tc.key(u); k != "" {
					groups[k] = append(groups[k], u.ID)
				}
			}
			found := 0
			for _, ids := range groups {
				if len(ids) < 2 {
					continue
				}
				for _, id := range ids {
					if consent[id][tc.channel] == "opted_out" {
						found++
						break
					}
				}
			}
			if found == 0 {
				t.Fatal("no duplicate group with an opt-out")
			}
		})
	}
}

func TestGenerateExactlyTwentyDuplicatesOptedOut(t *testing.T) {
	ds := gen()
	status := map[int64]map[string]string{}
	for _, c := range ds.Consents {
		if status[c.UserID] == nil {
			status[c.UserID] = map[string]string{}
		}
		status[c.UserID][c.Channel] = c.Status
	}
	optedOut := 0
	for id := int64(baseUsers + 1); id <= baseUsers+duplicateUsers; id++ {
		channel := "email" // even index: shares the email
		if (id-baseUsers-1)%2 == 1 {
			channel = "sms" // odd index: shares the phone
		}
		if status[id][channel] == "opted_out" {
			optedOut++
		}
	}
	if optedOut != optedOutDups {
		t.Fatalf("duplicates opted out on the shared channel = %d, want %d", optedOut, optedOutDups)
	}
}
