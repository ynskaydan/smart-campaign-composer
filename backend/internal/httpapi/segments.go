package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/delivery"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/segment"
)

type generateRequest struct {
	Brief string `json:"brief"`
}

type previewRequest struct {
	Rule *segment.Rule `json:"rule"`
}

// POST /api/segments/generate. The LLM makes a rule. The backend validates it (D-03).
func (s *server) generateSegment(w http.ResponseWriter, r *http.Request) {
	var req generateRequest
	if err := decodeBody(w, r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Geçersiz istek gövdesi.")
		return
	}
	brief := strings.TrimSpace(req.Brief)
	if n := utf8.RuneCountInString(brief); n == 0 || n > segment.MaxBriefRunes {
		writeError(w, http.StatusBadRequest, "bad_request", "Brief 1 ile 2000 karakter arasında olmalı.")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), s.GenerateTimeout)
	defer cancel()
	res, err := s.Generate(ctx, brief)
	var refused *segment.ErrRefused
	var review *segment.ErrNeedsReview
	switch {
	case errors.As(err, &refused):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "refused", "reason": refused.Reason})
	case errors.As(err, &review):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{
			"error": "needs_review", "last_output": review.LastOutput, "errors": review.Errors})
	case errors.Is(err, context.DeadlineExceeded):
		slog.Error("httpapi: generate segment timed out", "timeout", s.GenerateTimeout)
		writeError(w, http.StatusGatewayTimeout, "llm_timeout", "Segment zamanında üretilemedi.")
	case err != nil:
		// API errors, max_tokens and the like. The detail goes to the log, not to the client.
		slog.Error("httpapi: generate segment", "err", err)
		writeError(w, http.StatusBadGateway, "llm_error", "Segment şu an üretilemedi.")
	case res.Kind == segment.KindUnsupported:
		writeJSON(w, http.StatusOK, map[string]any{"kind": segment.KindUnsupported, "reason": res.Reason})
	default:
		writeJSON(w, http.StatusOK, map[string]any{
			"kind": segment.KindRule, "rule": res.Rule, "rule_text": segment.Describe(res.Rule)})
	}
}

// warning has a code only. The frontend owns the text.
// Codes: channel_empty, all_empty, over_half.
type warning struct {
	Code    string           `json:"code"`
	Channel delivery.Channel `json:"channel,omitempty"`
}

type channelCounts struct {
	SMS   int `json:"sms"`
	Email int `json:"email"`
}

// POST /api/segments/preview. It counts the recipients per channel with the audience function (D-11).
func (s *server) previewSegment(w http.ResponseWriter, r *http.Request) {
	var req previewRequest
	if err := decodeBody(w, r, &req); err != nil || req.Rule == nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Geçersiz istek gövdesi.")
		return
	}
	if errs := segment.Validate(*req.Rule); len(errs) > 0 {
		items := make([]map[string]string, len(errs))
		for i, e := range errs {
			items[i] = map[string]string{"field": e.Field, "message": e.Message}
		}
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "invalid_rule", "errors": items})
		return
	}
	frag, err := segment.Compile(*req.Rule, s.Now(), 1)
	if err != nil {
		internalError(w, "compile rule", err)
		return
	}
	matched, err := s.CountAudience(r.Context(), frag)
	if err != nil {
		internalError(w, "count audience", err)
		return
	}
	// The consented total is the denominator of the 50% warning (D-03).
	total, err := s.CountAudience(r.Context(), delivery.AllUsers)
	if err != nil {
		internalError(w, "count consented", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sms": matched.SMS, "email": matched.Email,
		"consented": channelCounts{SMS: total.SMS, Email: total.Email},
		"rule_text": segment.Describe(*req.Rule),
		"warnings":  previewWarnings(matched, total),
	})
}

// previewWarnings lists what the marketer must see (D-03). The approval step enforces the blocks.
func previewWarnings(matched, total delivery.Counts) []warning {
	ws := []warning{}
	byChannel := []struct {
		ch         delivery.Channel
		got, total int
	}{
		{delivery.SMS, matched.SMS, total.SMS},
		{delivery.Email, matched.Email, total.Email},
	}
	for _, c := range byChannel {
		if c.got == 0 {
			ws = append(ws, warning{Code: "channel_empty", Channel: c.ch})
		} else if c.total > 0 && c.got*2 > c.total {
			ws = append(ws, warning{Code: "over_half", Channel: c.ch})
		}
	}
	if matched.SMS == 0 && matched.Email == 0 {
		ws = append(ws, warning{Code: "all_empty"})
	}
	return ws
}

// internalError logs the detail and sends a plain 500. The client never sees the detail.
func internalError(w http.ResponseWriter, what string, err error) {
	slog.Error("httpapi: "+what, "err", err)
	writeError(w, http.StatusInternalServerError, "internal", "")
}
