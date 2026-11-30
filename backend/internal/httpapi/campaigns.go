package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/campaign"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/content"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/delivery"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/segment"
)

// Campaigns is the campaign service that the handlers need. The consumer defines it (D-11).
type Campaigns interface {
	Create(ctx context.Context, brief string, r segment.Rule) (campaign.View, error)
	List(ctx context.Context) ([]campaign.ListItem, error)
	Get(ctx context.Context, id int64) (campaign.View, error)
	CheckEditable(ctx context.Context, id int64, version int32) error
	GenerateContent(ctx context.Context, id int64, version int32, feedback string, emit func(content.Event)) (campaign.View, error)
	EditContent(ctx context.Context, id int64, version int32, e campaign.Edit) (campaign.View, error)
	SaveSettings(ctx context.Context, id int64, version int32, abEnabled bool) (campaign.View, error)
	Approve(ctx context.Context, id int64, version int32, expected delivery.Counts, scheduledLocal string) (campaign.ApproveResult, error)
	Cancel(ctx context.Context, id int64, version int32) (campaign.View, error)
}

type createCampaignRequest struct {
	Brief string        `json:"brief"`
	Rule  *segment.Rule `json:"rule"`
}

type generateContentRequest struct {
	Version  *int32 `json:"version"`
	Feedback string `json:"feedback"`
}

type editContentRequest struct {
	Version         *int32             `json:"version"`
	DiscountPercent *int               `json:"discount_percent"`
	Sets            []content.SetTexts `json:"sets"`
}

type settingsRequest struct {
	Version   *int32 `json:"version"`
	ABEnabled *bool  `json:"ab_enabled"`
}

// POST /api/campaigns. The rule comes from the client. The service validates it again (owner rule).
func (s *server) createCampaign(w http.ResponseWriter, r *http.Request) {
	var req createCampaignRequest
	if err := decodeBody(w, r, &req); err != nil || req.Rule == nil {
		badBody(w)
		return
	}
	brief := strings.TrimSpace(req.Brief)
	if n := utf8.RuneCountInString(brief); n == 0 || n > content.MaxBriefRunes {
		writeError(w, http.StatusBadRequest, "bad_request", briefLimitMessage(content.MaxBriefRunes))
		return
	}
	v, err := s.Campaigns.Create(r.Context(), brief, *req.Rule)
	var inv *campaign.InvalidRuleError
	switch {
	case errors.As(err, &inv):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "invalid_rule", "errors": fieldErrors(inv.Errors)})
	case err != nil:
		internalError(w, "create campaign", err)
	default:
		writeJSON(w, http.StatusCreated, v)
	}
}

// GET /api/campaigns. The latest 50, newest first. No filter and no paging.
func (s *server) listCampaigns(w http.ResponseWriter, r *http.Request) {
	items, err := s.Campaigns.List(r.Context())
	if err != nil {
		internalError(w, "list campaigns", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"campaigns": items})
}

// GET /api/campaigns/{id}. Issues are computed in the mode of content_source (D-05).
func (s *server) getCampaign(w http.ResponseWriter, r *http.Request) {
	id, ok := campaignID(w, r)
	if !ok {
		return
	}
	v, err := s.Campaigns.Get(r.Context(), id)
	if err != nil {
		campaignError(w, "get campaign", err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// POST /api/campaigns/{id}/content/generate. The response is a text/event-stream (D-05).
// Events: attempt, field, issues, then one of done, needs_review, refused, conflict, error.
// Checks run before the stream starts, so a stale request gets a plain 409 and costs no tokens.
func (s *server) generateContent(w http.ResponseWriter, r *http.Request) {
	id, ok := campaignID(w, r)
	if !ok {
		return
	}
	var req generateContentRequest
	if err := decodeBody(w, r, &req); err != nil || req.Version == nil {
		badBody(w)
		return
	}
	feedback := strings.TrimSpace(req.Feedback)
	if utf8.RuneCountInString(feedback) > content.MaxFeedbackRunes {
		writeError(w, http.StatusBadRequest, "bad_request", fmt.Sprintf("Geri bildirim en fazla %d karakter olmalı.", content.MaxFeedbackRunes))
		return
	}
	if err := s.Campaigns.CheckEditable(r.Context(), id, *req.Version); err != nil {
		campaignError(w, "check campaign", err)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		internalError(w, "generate content", errors.New("response writer cannot flush"))
		return
	}

	startEventStream(w, flusher)
	send := func(event string, data any) {
		b, err := json.Marshal(data)
		if err != nil {
			slog.Error("httpapi: encode event", "err", err)
			return
		}
		// JSON has no raw newline, so one data line is enough.
		if _, err := w.Write([]byte("event: " + event + "\ndata: " + string(b) + "\n\n")); err != nil {
			return // the client is gone. The request context ends the generation.
		}
		flusher.Flush()
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.ContentTimeout)
	defer cancel()
	v, err := s.Campaigns.GenerateContent(ctx, id, *req.Version, feedback, func(e content.Event) {
		switch e.Type {
		case content.EventAttempt:
			send(e.Type, map[string]any{"attempt": e.Attempt})
		case content.EventField:
			send(e.Type, map[string]any{"attempt": e.Attempt, "field": e.Field, "variant": e.Variant, "lang": e.Lang, "text": e.Text})
		case content.EventIssues:
			send(e.Type, map[string]any{"attempt": e.Attempt, "issues": e.Issues})
		}
	})

	var refused *content.ErrRefused
	switch {
	case err == nil && v.Status == campaign.StatusNeedsReview:
		send("needs_review", map[string]any{"campaign": v})
	case err == nil:
		send("done", map[string]any{"campaign": v})
	case errors.As(err, &refused):
		send("refused", map[string]any{"reason": refused.Reason})
	case errors.Is(err, campaign.ErrConflict), errors.Is(err, campaign.ErrNotEditable):
		send("conflict", map[string]any{})
	case r.Context().Err() != nil:
		// The client closed the connection. Nothing was saved (D-05 F7).
		slog.Info("httpapi: generate content cancelled by client", "campaign", id)
	case errors.Is(err, context.DeadlineExceeded):
		slog.Error("httpapi: generate content timed out", "timeout", s.ContentTimeout)
		send("error", map[string]any{"code": "llm_timeout"})
	default:
		// API errors, max_tokens and the like. The detail goes to the log, not to the client.
		slog.Error("httpapi: generate content", "err", err)
		send("error", map[string]any{"code": "llm_error"})
	}
}

// PUT /api/campaigns/{id}/content. A human edit of the texts and discount_percent. Same validator, human mode (D-05).
func (s *server) editContent(w http.ResponseWriter, r *http.Request) {
	id, ok := campaignID(w, r)
	if !ok {
		return
	}
	var req editContentRequest
	if err := decodeBody(w, r, &req); err != nil || req.Version == nil || req.DiscountPercent == nil || req.Sets == nil {
		badBody(w)
		return
	}
	v, err := s.Campaigns.EditContent(r.Context(), id, *req.Version, campaign.Edit{
		Sets: req.Sets, DiscountPercent: *req.DiscountPercent,
	})
	if errors.Is(err, campaign.ErrInvalidDiscount) {
		writeError(w, http.StatusUnprocessableEntity, "invalid_discount", "İndirim oranı 0 ile 100 arasında olmalı.")
		return
	}
	if errors.Is(err, campaign.ErrInvalidSets) {
		writeError(w, http.StatusUnprocessableEntity, "invalid_sets", "Geçersiz içerik seti.")
		return
	}
	if err != nil {
		campaignError(w, "edit content", err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// PUT /api/campaigns/{id}/settings. ab_enabled: a fixed 50/50 split of variant a and b (D-14).
// D-06 guard: version, draft or needs_review. The stored sets stay. A missing required set blocks the approval.
func (s *server) saveSettings(w http.ResponseWriter, r *http.Request) {
	id, ok := campaignID(w, r)
	if !ok {
		return
	}
	var req settingsRequest
	if err := decodeBody(w, r, &req); err != nil || req.Version == nil || req.ABEnabled == nil {
		badBody(w)
		return
	}
	v, err := s.Campaigns.SaveSettings(r.Context(), id, *req.Version, *req.ABEnabled)
	if err != nil {
		campaignError(w, "save settings", err)
		return
	}
	writeJSON(w, http.StatusOK, v)
}

// campaignID reads a positive id from the path. Anything else is a 404.
func campaignID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		writeError(w, http.StatusNotFound, "not_found", "")
		return 0, false
	}
	return id, true
}

func campaignError(w http.ResponseWriter, what string, err error) {
	switch {
	case errors.Is(err, campaign.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "")
	case errors.Is(err, campaign.ErrConflict):
		writeError(w, http.StatusConflict, "version_conflict", "")
	case errors.Is(err, campaign.ErrNotEditable):
		writeError(w, http.StatusConflict, "not_editable", "")
	default:
		internalError(w, what, err)
	}
}

func fieldErrors(errs []segment.FieldError) []map[string]string {
	items := make([]map[string]string, len(errs))
	for i, e := range errs {
		items[i] = map[string]string{"field": e.Field, "message": e.Message}
	}
	return items
}
