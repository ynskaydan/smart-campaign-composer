// Package campaign holds the campaign state: create, content generation, human edit,
// approval and cancel (D-05, D-06, D-11).
package campaign

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/content"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/delivery"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/platform"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/segment"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/store"
)

// Campaign statuses. Content can change only in draft and needs_review (D-06).
const (
	StatusDraft       = "draft"
	StatusNeedsReview = "needs_review"
	StatusApproved    = "approved"
	StatusCancelled   = "cancelled"
)

// CodeInvalidOutput: the campaign is in needs_review with LLM content, but the stored fields pass
// the validator (for example the last answer was broken JSON). The read adds this block,
// so needs_review always shows a blocking issue.
const CodeInvalidOutput = "invalid_output"

var (
	ErrNotFound    = errors.New("campaign: not found")
	ErrConflict    = errors.New("campaign: version conflict")
	ErrNotEditable = errors.New("campaign: content cannot change in this status")
	// ErrInvalidDiscount: a human edit sent discount_percent outside 0..100.
	ErrInvalidDiscount = errors.New("campaign: discount_percent must be 0..100")
)

// InvalidRuleError: the rule from the client did not pass segment.Validate.
type InvalidRuleError struct{ Errors []segment.FieldError }

func (e *InvalidRuleError) Error() string {
	return fmt.Sprintf("campaign: invalid rule (%d errors)", len(e.Errors))
}

// DB is the pool or a transaction.
type DB interface {
	store.DBTX
}

// Service runs the campaign use cases.
type Service struct {
	DB  DB
	Tx  platform.Beginner // opens the approval and cancel transactions (D-11)
	LLM content.Streamer
	Now func() time.Time // clock for "last N days" (D-06)
}

// View is a campaign with the validation result of its content.
// Issues are computed on read in the mode of Source (D-05). They are not stored.
type View struct {
	ID      int64  `json:"id"`
	Brief   string `json:"brief"`
	Status  string `json:"status"`
	Version int32  `json:"version"`
	// ScheduledAt is the time when the rows become due (D-13). Set on an approved campaign.
	ScheduledAt *time.Time           `json:"scheduled_at,omitempty"`
	Rule        segment.Rule         `json:"rule"`
	RuleText    string               `json:"rule_text"`
	Content     *content.Content     `json:"content"`
	Source      string               `json:"content_source,omitempty"`
	Issues      []content.Issue      `json:"issues"`
	SMS         *content.SMSEstimate `json:"sms_estimate,omitempty"`
	Limits      content.Limits       `json:"-"`
}

// Edit is the content that the marketer changes, including discount_percent (D-05).
// Without the field the marketer could not fix a discount that the LLM invented.
type Edit struct {
	SMSText         string
	EmailSubject    string
	EmailBody       string
	DiscountPercent int
}

// Create validates the brief and the rule again and saves a draft. The rule comes from
// the client, so it is never trusted. Later steps use only the stored rule.
func (s *Service) Create(ctx context.Context, brief string, rule segment.Rule) (View, error) {
	brief = strings.TrimSpace(brief)
	if n := utf8.RuneCountInString(brief); n == 0 || n > content.MaxBriefRunes {
		return View{}, fmt.Errorf("campaign: brief must have 1..%d characters", content.MaxBriefRunes)
	}
	if errs := segment.Validate(rule); len(errs) > 0 {
		return View{}, &InvalidRuleError{Errors: errs}
	}
	raw, err := json.Marshal(rule)
	if err != nil {
		return View{}, err
	}
	row, err := store.New(s.DB).CreateCampaign(ctx, store.CreateCampaignParams{Brief: brief, SegmentRule: raw})
	if err != nil {
		return View{}, fmt.Errorf("campaign: create: %w", err)
	}
	return s.view(ctx, row, nil)
}

// Get reads a campaign and validates its content.
func (s *Service) Get(ctx context.Context, id int64) (View, error) {
	row, err := s.load(ctx, id)
	if err != nil {
		return View{}, err
	}
	return s.view(ctx, row, nil)
}

// CheckEditable checks the campaign before a generation starts. No LLM call runs on a stale version.
func (s *Service) CheckEditable(ctx context.Context, id int64, version int32) error {
	row, err := s.load(ctx, id)
	if err != nil {
		return err
	}
	return editable(row, version)
}

// GenerateContent streams content for the stored brief and rule, then saves it.
// Valid content: status draft. Repair budget used: status needs_review with the last output.
// Other errors (API, refusal, max_tokens, cancel) save nothing.
func (s *Service) GenerateContent(ctx context.Context, id int64, version int32, feedback string, emit func(content.Event)) (View, error) {
	row, err := s.load(ctx, id)
	if err != nil {
		return View{}, err
	}
	if err := editable(row, version); err != nil {
		return View{}, err
	}
	rule, err := decodeRule(row)
	if err != nil {
		return View{}, err
	}
	lim, err := s.limits(ctx, row.Brief, rule)
	if err != nil {
		return View{}, err
	}

	in := content.Input{Brief: row.Brief, RuleText: segment.Describe(rule), Feedback: feedback, Limits: lim}
	res, err := content.Generate(ctx, s.LLM, in, emit)
	var nr *content.ErrNeedsReview
	switch {
	case errors.As(err, &nr):
		return s.save(ctx, row, nr.Last, content.SourceLLM, StatusNeedsReview, lim)
	case err != nil:
		return View{}, err
	}
	return s.save(ctx, row, res.Content, content.SourceLLM, StatusDraft, lim)
}

// EditContent saves a human edit. Same validator, human mode (D-05).
// No blocking issue: status draft. Else: needs_review. discount_percent outside 0..100 is rejected.
func (s *Service) EditContent(ctx context.Context, id int64, version int32, e Edit) (View, error) {
	if e.DiscountPercent < 0 || e.DiscountPercent > 100 {
		return View{}, ErrInvalidDiscount
	}
	row, err := s.load(ctx, id)
	if err != nil {
		return View{}, err
	}
	if err := editable(row, version); err != nil {
		return View{}, err
	}
	rule, err := decodeRule(row)
	if err != nil {
		return View{}, err
	}
	lim, err := s.limits(ctx, row.Brief, rule)
	if err != nil {
		return View{}, err
	}
	d := e.DiscountPercent
	c := content.Content{SMSText: e.SMSText, EmailSubject: e.EmailSubject, EmailBody: e.EmailBody, DiscountPercent: &d}
	status := StatusDraft
	if content.HasBlock(content.Validate(c, lim, content.FromHuman)) {
		status = StatusNeedsReview
	}
	return s.save(ctx, row, c, content.SourceHuman, status, lim)
}

func (s *Service) load(ctx context.Context, id int64) (store.Campaign, error) {
	row, err := store.New(s.DB).GetCampaign(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.Campaign{}, ErrNotFound
	}
	if err != nil {
		return store.Campaign{}, fmt.Errorf("campaign: get: %w", err)
	}
	return row, nil
}

func editable(row store.Campaign, version int32) error {
	if row.Status != StatusDraft && row.Status != StatusNeedsReview {
		return ErrNotEditable
	}
	if row.Version != version {
		return ErrConflict
	}
	return nil
}

// save writes the content with the D-06 guard. 0 rows: the version or the status changed meanwhile.
func (s *Service) save(ctx context.Context, row store.Campaign, c content.Content, source, status string, lim content.Limits) (View, error) {
	// needs_review keeps the last LLM output. Its discount_percent can be missing or any int.
	// A value outside 0..100 is stored as NULL. NULL blocks in both modes (discount_range).
	var discount pgtype.Int4
	if d := c.DiscountPercent; d != nil && *d >= 0 && *d <= 100 {
		discount = pgtype.Int4{Int32: int32(*d), Valid: true} //nolint:gosec // *d is in 0..100, checked on this line.
	}
	out, err := store.New(s.DB).SaveContent(ctx, store.SaveContentParams{
		ID:              row.ID,
		Version:         row.Version,
		SmsText:         pgtype.Text{String: c.SMSText, Valid: true},
		EmailSubject:    pgtype.Text{String: c.EmailSubject, Valid: true},
		EmailBody:       pgtype.Text{String: c.EmailBody, Valid: true},
		DiscountPercent: discount,
		ContentSource:   pgtype.Text{String: source, Valid: true},
		Status:          status,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return View{}, ErrConflict
	}
	if err != nil {
		return View{}, fmt.Errorf("campaign: save content: %w", err)
	}
	return s.view(ctx, out, &lim)
}

// limits computes the name budget from the stored rule and the current audience (D-04).
func (s *Service) limits(ctx context.Context, brief string, rule segment.Rule) (content.Limits, error) {
	frag, err := segment.Compile(rule, s.Now(), 1)
	if err != nil {
		return content.Limits{}, fmt.Errorf("campaign: compile rule: %w", err)
	}
	names, err := delivery.MaxFirstNameRunes(ctx, s.DB, frag)
	if err != nil {
		return content.Limits{}, err
	}
	lim := content.EffectiveLimits(content.Limits{SMSNameRunes: names.SMS, EmailNameRunes: names.Email})
	lim.Brief = brief
	return lim, nil
}

func decodeRule(row store.Campaign) (segment.Rule, error) {
	var r segment.Rule
	if err := json.Unmarshal(row.SegmentRule, &r); err != nil {
		return segment.Rule{}, fmt.Errorf("campaign: stored rule: %w", err)
	}
	return r, nil
}

// contentOf reads the stored content fields. A NULL discount_percent stays nil and blocks (D-05).
func contentOf(row store.Campaign) content.Content {
	c := content.Content{SMSText: row.SmsText.String, EmailSubject: row.EmailSubject.String, EmailBody: row.EmailBody.String}
	if row.DiscountPercent.Valid {
		d := int(row.DiscountPercent.Int32)
		c.DiscountPercent = &d
	}
	return c
}

// view builds the read model. lim is nil when the caller has no limits yet.
func (s *Service) view(ctx context.Context, row store.Campaign, lim *content.Limits) (View, error) {
	rule, err := decodeRule(row)
	if err != nil {
		return View{}, err
	}
	v := View{ID: row.ID, Brief: row.Brief, Status: row.Status, Version: row.Version,
		Rule: rule, RuleText: segment.Describe(rule), Issues: []content.Issue{}}
	if row.Status == StatusApproved {
		at, err := store.New(s.DB).GetApprovalSchedule(ctx, row.ID)
		if err != nil {
			return View{}, fmt.Errorf("campaign: get schedule: %w", err)
		}
		if at.Valid {
			t := at.Time.UTC()
			v.ScheduledAt = &t
		}
	}
	if !row.SmsText.Valid {
		return v, nil
	}
	if lim == nil {
		l, err := s.limits(ctx, row.Brief, rule)
		if err != nil {
			return View{}, err
		}
		lim = &l
	}
	c := contentOf(row)
	mode, err := content.ModeFor(row.ContentSource.String)
	if err != nil {
		return View{}, err
	}
	issues := content.Validate(c, *lim, mode)
	if row.Status == StatusNeedsReview && row.ContentSource.String == content.SourceLLM && !content.HasBlock(issues) {
		issues = append(issues, content.Issue{Code: CodeInvalidOutput, Severity: content.Block,
			Message: "the last model answer did not pass validation"})
	}
	est, ws := content.SMSWarnings(c.SMSText, lim.SMSNameRunes)
	v.Content, v.Source, v.SMS, v.Limits = &c, row.ContentSource.String, &est, *lim
	v.Issues = append(append(v.Issues, issues...), ws...) // never nil: the API returns [] (not null)
	return v, nil
}
