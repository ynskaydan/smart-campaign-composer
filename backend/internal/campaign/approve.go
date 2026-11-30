package campaign

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/content"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/delivery"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/platform"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/segment"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/store"
)

// ApprovedBy is the approval record of the single token user (D-12).
const ApprovedBy = "marketer"

// WarnChannelEmpty: a channel has 0 rows. The channel is dropped (D-03).
const WarnChannelEmpty = "channel_empty"

var (
	// ErrNoContent: a new draft has no content yet (content_source is NULL).
	ErrNoContent = errors.New("campaign: no content to approve")
	// ErrAllEmpty: every channel has 0 rows (D-03).
	ErrAllEmpty = errors.New("campaign: no recipient on any channel")
	// ErrNotApprovable: only a draft can be approved (D-06).
	ErrNotApprovable = errors.New("campaign: only a draft can be approved")
	// ErrNotCancellable: the campaign is already cancelled.
	ErrNotCancellable = errors.New("campaign: already cancelled")
)

// BlockedError: the content has a blocking issue at approval time (D-04, D-05).
type BlockedError struct{ Issues []content.Issue }

func (e *BlockedError) Error() string {
	return fmt.Sprintf("campaign: content is blocked (%d issues)", len(e.Issues))
}

// CountMismatchError: the real row count differs from the count that the marketer approved (D-06).
type CountMismatchError struct{ Actual delivery.Counts }

func (e *CountMismatchError) Error() string {
	return fmt.Sprintf("campaign: row count changed (sms %d, email %d)", e.Actual.SMS, e.Actual.Email)
}

// Warning is a code that the frontend turns into text (D-03).
type Warning struct {
	Code    string           `json:"code"`
	Channel delivery.Channel `json:"channel,omitempty"`
}

// ApproveResult is the approved campaign and the warnings of the approval.
// Variants holds the row counts per variant and channel, read in the same transaction (D-14).
type ApproveResult struct {
	Campaign View                     `json:"campaign"`
	Warnings []Warning                `json:"warnings"`
	Variants []delivery.VariantCounts `json:"variants"`
	// Languages holds the row counts per language and channel, read in the same transaction (D-15).
	Languages []delivery.LangCounts `json:"languages"`
}

// lockAt locks the campaign row and checks the version the caller saw (D-06).
// ErrNotFound: no row. ErrConflict: the version changed.
func lockAt(ctx context.Context, q *store.Queries, id int64, version int32) (store.Campaign, error) {
	row, err := q.LockCampaign(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.Campaign{}, ErrNotFound
	}
	if err != nil {
		return store.Campaign{}, fmt.Errorf("campaign: lock: %w", err)
	}
	if row.Version != version {
		return store.Campaign{}, ErrConflict
	}
	return row, nil
}

// Approve creates all delivery rows in one transaction (D-06, D-11).
// Any error rolls the transaction back. Nothing is written then.
// scheduledLocal is empty (send now) or a local Europe/Istanbul time (D-13). A bad value fails before the transaction.
// Order: lock the row, check version and status, check content, validate the content
// with the longest first_name, create the rows, compare the counts with the expected counts.
func (s *Service) Approve(ctx context.Context, id int64, version int32, expected delivery.Counts, scheduledLocal string) (ApproveResult, error) {
	startAt, err := ParseSchedule(scheduledLocal, s.Now())
	if err != nil {
		return ApproveResult{}, err
	}
	var res ApproveResult
	err = platform.WithTx(ctx, s.Tx, func(tx pgx.Tx) error {
		q := store.New(tx)
		row, err := lockAt(ctx, q, id, version)
		if err != nil {
			return err
		}
		if row.Status != StatusDraft {
			return ErrNotApprovable
		}
		if !row.ContentSource.Valid {
			return ErrNoContent
		}
		rule, err := decodeRule(row)
		if err != nil {
			return err
		}
		mode, err := content.ModeFor(row.ContentSource.String)
		if err != nil {
			return err
		}

		// Limits and rows come from the same transaction (D-04).
		inTx := *s
		inTx.DB = tx
		lim, err := inTx.limits(ctx, row.Brief, rule)
		if err != nil {
			return err
		}
		b, err := inTx.bundleOf(ctx, row)
		if err != nil {
			return err
		}
		// A required set that is missing blocks here with missing_set (D-14).
		if issues := content.ValidateSets(b, content.RequiredSets(row.AbEnabled), lim, mode); content.HasBlock(issues) {
			return &BlockedError{Issues: issues}
		}

		frag, err := segment.Compile(rule, s.Now(), delivery.RowsFirstArg)
		if err != nil {
			return fmt.Errorf("campaign: compile rule: %w", err)
		}
		actual, err := delivery.CreateRows(ctx, tx, id, startAt, row.AbEnabled, frag)
		if err != nil {
			return err
		}
		if actual != expected {
			return &CountMismatchError{Actual: actual}
		}
		if actual.SMS == 0 && actual.Email == 0 {
			return ErrAllEmpty
		}

		var scheduled pgtype.Timestamptz // NULL: now() of the transaction (D-13)
		if !startAt.IsZero() {
			scheduled = pgtype.Timestamptz{Time: startAt, Valid: true}
		}
		if err := q.InsertApproval(ctx, store.InsertApprovalParams{
			CampaignID: id, ApprovedBy: ApprovedBy, ScheduledAt: scheduled,
			ExpectedSms: int32(actual.SMS), ExpectedEmail: int32(actual.Email), //nolint:gosec // counts are small, they come from COUNT of one transaction.
		}); err != nil {
			return fmt.Errorf("campaign: insert approval: %w", err)
		}
		approved, err := q.ApproveCampaign(ctx, store.ApproveCampaignParams{ID: id, Version: version})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrConflict
		}
		if err != nil {
			return fmt.Errorf("campaign: approve: %w", err)
		}

		v, err := inTx.view(ctx, approved, &lim)
		if err != nil {
			return err
		}
		variants, err := delivery.CountByVariant(ctx, tx, id)
		if err != nil {
			return err
		}
		languages, err := delivery.CountByLang(ctx, tx, id)
		if err != nil {
			return err
		}
		res = ApproveResult{Campaign: v, Warnings: []Warning{}, Variants: variants, Languages: languages}
		if actual.SMS == 0 {
			res.Warnings = append(res.Warnings, Warning{Code: WarnChannelEmpty, Channel: delivery.SMS})
		}
		if actual.Email == 0 {
			res.Warnings = append(res.Warnings, Warning{Code: WarnChannelEmpty, Channel: delivery.Email})
		}
		return nil
	})
	if err != nil {
		return ApproveResult{}, err
	}
	return res, nil
}

// Cancel stops a campaign. Rows that no worker holds go to cancelled. In-flight rows complete (D-06).
// A draft, a campaign in needs_review and an approved campaign can be cancelled.
func (s *Service) Cancel(ctx context.Context, id int64, version int32) (View, error) {
	var out store.Campaign
	err := platform.WithTx(ctx, s.Tx, func(tx pgx.Tx) error {
		q := store.New(tx)
		row, err := lockAt(ctx, q, id, version)
		if err != nil {
			return err
		}
		if row.Status == StatusCancelled {
			return ErrNotCancellable
		}
		out, err = q.CancelCampaign(ctx, store.CancelCampaignParams{ID: id, Version: version})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrConflict
		}
		if err != nil {
			return fmt.Errorf("campaign: cancel: %w", err)
		}
		_, err = delivery.CancelPending(ctx, tx, id)
		return err
	})
	if err != nil {
		return View{}, err
	}
	return s.view(ctx, out, nil)
}
