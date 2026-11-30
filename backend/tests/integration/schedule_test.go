package integration

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/campaign"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/delivery"
)

// Scheduled send (D-13). Approval sets next_attempt_at of every row. The claim query takes only rows
// with next_attempt_at <= now() (claim_test.go proves that filter). These tests check what approval writes.
// The tests assert lower bounds only. They do not wait for a time.

// realClockService is a service with the real clock. A schedule in the future must be in the future
// for the database too, so the fixed test clock of service() does not work here.
func realClockService(tx pgx.Tx) *campaign.Service {
	s := service(tx, &scripted{})
	s.Now = time.Now
	return s
}

// localIn returns a schedule input d from now, in the format of the datetime-local input.
func localIn(t *testing.T, d time.Duration) string {
	t.Helper()
	loc, err := time.LoadLocation("Europe/Istanbul")
	if err != nil {
		t.Fatal(err)
	}
	return time.Now().Add(d).In(loc).Format("2006-01-02T15:04")
}

func dueRows(t *testing.T, tx pgx.Tx, campaignID int64) int {
	t.Helper()
	return countOf(t, tx, `SELECT count(*) FROM deliveries WHERE campaign_id = $1 AND next_attempt_at <= now()`, campaignID)
}

func TestApproveScheduledHoldsRows(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	newUser(t, tx, "Ayşe", "konya")
	newUser(t, tx, "Ali", "konya")
	s := realClockService(tx)
	v := draftWithContent(t, s)

	res, err := s.Approve(ctx, v.ID, v.Version, audience(t, tx), localIn(t, time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	total := countOf(t, tx, `SELECT count(*) FROM deliveries WHERE campaign_id = $1`, v.ID)
	if total != 4 {
		t.Fatalf("rows = %d, want 4", total)
	}
	if n := dueRows(t, tx, v.ID); n != 0 {
		t.Fatalf("%d rows are due before the schedule", n)
	}
	// Every row and the approval record hold the same time.
	if n := countOf(t, tx, `SELECT count(*) FROM deliveries d JOIN approvals a ON a.campaign_id = d.campaign_id
		WHERE d.campaign_id = $1 AND d.next_attempt_at = a.scheduled_at`, v.ID); n != total {
		t.Fatalf("%d of %d rows have next_attempt_at = scheduled_at", n, total)
	}
	if n := countOf(t, tx, `SELECT count(*) FROM approvals WHERE campaign_id = $1 AND scheduled_at > now() + interval '55 minutes'`, v.ID); n != 1 {
		t.Fatal("scheduled_at is not about one hour ahead")
	}
	if res.Campaign.ScheduledAt == nil || !res.Campaign.ScheduledAt.After(time.Now().Add(55*time.Minute)) {
		t.Fatalf("view scheduled_at = %v", res.Campaign.ScheduledAt)
	}
	got, err := s.Get(ctx, v.ID)
	if err != nil || got.ScheduledAt == nil || !got.ScheduledAt.Equal(*res.Campaign.ScheduledAt) {
		t.Fatalf("Get scheduled_at = %v, %v", got.ScheduledAt, err)
	}

	// The time arrives: the same rows are due. Nothing else changes.
	if _, err := tx.Exec(ctx, `UPDATE deliveries SET next_attempt_at = now() - interval '1 second' WHERE campaign_id = $1`, v.ID); err != nil {
		t.Fatal(err)
	}
	if n := dueRows(t, tx, v.ID); n != total {
		t.Fatalf("%d of %d rows are due after the time", n, total)
	}
}

func TestApproveWithoutScheduleIsDueNow(t *testing.T) {
	tx := beginTx(t)
	newUser(t, tx, "Ayşe", "konya")
	s := realClockService(tx)
	v := draftWithContent(t, s)

	res, err := s.Approve(context.Background(), v.ID, v.Version, audience(t, tx), "")
	if err != nil {
		t.Fatal(err)
	}
	if n, total := dueRows(t, tx, v.ID), countOf(t, tx, `SELECT count(*) FROM deliveries WHERE campaign_id = $1`, v.ID); n != total || total == 0 {
		t.Fatalf("due %d of %d rows", n, total)
	}
	// now() is the transaction start, so the record equals the rows.
	if n := countOf(t, tx, `SELECT count(*) FROM deliveries d JOIN approvals a ON a.campaign_id = d.campaign_id
		WHERE d.campaign_id = $1 AND d.next_attempt_at = a.scheduled_at`, v.ID); n == 0 {
		t.Fatal("rows and approval record differ")
	}
	if res.Campaign.ScheduledAt == nil {
		t.Fatal("an approved campaign has scheduled_at")
	}
}

func TestApproveInvalidScheduleWritesNothing(t *testing.T) {
	tx := beginTx(t)
	newUser(t, tx, "Ayşe", "konya")
	s := service(tx, &scripted{}) // fixed clock: 2026-11-27 15:00 in Istanbul
	v := draftWithContent(t, s)
	exp := audience(t, tx)

	for _, tc := range []struct {
		name, in string
		want     error
	}{
		{"past", "2026-11-27T10:00", campaign.ErrInvalidSchedule},
		{"too far", "2027-02-01T10:00", campaign.ErrInvalidSchedule},
		{"bad format", "tomorrow 10:00", campaign.ErrBadSchedule},
	} {
		if _, err := s.Approve(context.Background(), v.ID, v.Version, exp, tc.in); !errors.Is(err, tc.want) {
			t.Fatalf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
		wantUntouched(t, tx, v)
	}
}

func TestCancelScheduledCampaign(t *testing.T) {
	tx := beginTx(t)
	ctx := context.Background()
	newUser(t, tx, "Ayşe", "konya")
	newUser(t, tx, "Ali", "konya")
	s := realClockService(tx)
	v := draftWithContent(t, s)

	res, err := s.Approve(ctx, v.ID, v.Version, audience(t, tx), localIn(t, time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Cancel(ctx, v.ID, res.Campaign.Version); err != nil {
		t.Fatal(err)
	}
	st, err := delivery.Stats(ctx, tx, v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.ByStatus["cancelled"] != 4 || len(st.ByStatus) != 1 {
		t.Fatalf("stats = %v, want 4 cancelled", st)
	}
	// Even when the time passes, the cancelled rows are not pending: the claim cannot take them.
	if n := countOf(t, tx, `SELECT count(*) FROM deliveries WHERE campaign_id = $1 AND status IN ('pending','retry_scheduled')`, v.ID); n != 0 {
		t.Fatalf("%d claimable rows after cancel", n)
	}
}
