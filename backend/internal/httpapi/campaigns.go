package httpapi

import (
	"context"
	"encoding/json"
	"errors"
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
	Get(ctx context.Context, id int64) (campaign.View, error)
	CheckEditable(ctx context.Context, id int64, version int32) error
	GenerateContent(ctx context.Context, id int64, version int32, feedback string, emit func(content.Event)) (campaign.View, error)
	EditContent(ctx context.Context, id int64, version int32, e campaign.Edit) (campaign.View, error)
	Approve(ctx context.Context, id int64, version int32, expected delivery.Counts) (campaign.ApproveResult, error)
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
	Version         *int32 `json:"version"`
	SMSText         string `json:"sms_text"`
	EmailSubject    string `json:"email_subject"`
	EmailBody       string `json:"email_body"`
	DiscountPercent *int   `json:"discount_percent"`
}

// POST /api/campaigns. The rule comes from the client. The service validates it again (owner rule).
func (s *server) createCampaign(w http.ResponseWriter, r *http.Request) {
	var req createCampaignRequest
	if err := decodeBody(w, r, &req); err != nil || req.Rule == nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Geçersiz istek gövdesi.")
		return
	}
	brief := strings.TrimSpace(req.Brief)
	if n := utf8.RuneCountInString(brief); n == 0 || n > content.MaxBriefRunes {
		writeError(w, http.StatusBadRequest, "bad_request", "Brief 1 ile 2000 karakter arasında olmalı.")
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
		writeError(w, http.StatusBadRequest, "bad_request", "Geçersiz istek gövdesi.")
		return
	}
	feedback := strings.TrimSpace(req.Feedback)
	if utf8.RuneCountInString(feedback) > content.MaxFeedbackRunes {
		writeError(w, http.StatusBadRequest, "bad_request", "Geri bildirim en fazla 500 karakter olmalı.")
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

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()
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
			send(e.Type, map[string]any{"attempt": e.Attempt, "field": e.Field, "text": e.Text})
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
	if err := decodeBody(w, r, &req); err != nil || req.Version == nil || req.DiscountPercent == nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Geçersiz istek gövdesi.")
		return
	}
	v, err := s.Campaigns.EditContent(r.Context(), id, *req.Version, campaign.Edit{
		SMSText: req.SMSText, EmailSubject: req.EmailSubject, EmailBody: req.EmailBody, DiscountPercent: *req.DiscountPercent,
	})
	if errors.Is(err, campaign.ErrInvalidDiscount) {
		writeError(w, http.StatusUnprocessableEntity, "invalid_discount", "İndirim oranı 0 ile 100 arasında olmalı.")
		return
	}
	if err != nil {
		campaignError(w, "edit content", err)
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
