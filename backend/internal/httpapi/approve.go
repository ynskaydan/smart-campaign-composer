package httpapi

import (
	"errors"
	"net/http"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/campaign"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/delivery"
)

type approveRequest struct {
	Version       *int32 `json:"version"`
	ExpectedSMS   *int   `json:"expected_sms"`
	ExpectedEmail *int   `json:"expected_email"`
}

type cancelRequest struct {
	Version *int32 `json:"version"`
}

// POST /api/campaigns/{id}/approve (D-06). The body has the version and the counts that the marketer saw.
// 200 {campaign, warnings}. 409 version_conflict, not_approvable, count_mismatch {actual_sms, actual_email}.
// 422 no_content, blocked {issues}, all_empty. A failed approval writes nothing.
func (s *server) approveCampaign(w http.ResponseWriter, r *http.Request) {
	id, ok := campaignID(w, r)
	if !ok {
		return
	}
	var req approveRequest
	if err := decodeBody(w, r, &req); err != nil || req.Version == nil ||
		req.ExpectedSMS == nil || req.ExpectedEmail == nil || *req.ExpectedSMS < 0 || *req.ExpectedEmail < 0 {
		writeError(w, http.StatusBadRequest, "bad_request", "Geçersiz istek gövdesi.")
		return
	}
	res, err := s.Campaigns.Approve(r.Context(), id, *req.Version,
		delivery.Counts{SMS: *req.ExpectedSMS, Email: *req.ExpectedEmail})

	var blocked *campaign.BlockedError
	var mismatch *campaign.CountMismatchError
	switch {
	case errors.As(err, &mismatch):
		writeJSON(w, http.StatusConflict, map[string]any{
			"error": "count_mismatch", "actual_sms": mismatch.Actual.SMS, "actual_email": mismatch.Actual.Email})
	case errors.As(err, &blocked):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"error": "blocked", "issues": blocked.Issues})
	case errors.Is(err, campaign.ErrNoContent):
		writeError(w, http.StatusUnprocessableEntity, "no_content", "")
	case errors.Is(err, campaign.ErrAllEmpty):
		writeError(w, http.StatusUnprocessableEntity, "all_empty", "")
	case errors.Is(err, campaign.ErrNotApprovable):
		writeError(w, http.StatusConflict, "not_approvable", "")
	case err != nil:
		campaignError(w, "approve campaign", err)
	default:
		writeJSON(w, http.StatusOK, res)
	}
}

// POST /api/campaigns/{id}/cancel (D-06). Unclaimed rows are cancelled. In-flight rows complete.
func (s *server) cancelCampaign(w http.ResponseWriter, r *http.Request) {
	id, ok := campaignID(w, r)
	if !ok {
		return
	}
	var req cancelRequest
	if err := decodeBody(w, r, &req); err != nil || req.Version == nil {
		writeError(w, http.StatusBadRequest, "bad_request", "Geçersiz istek gövdesi.")
		return
	}
	v, err := s.Campaigns.Cancel(r.Context(), id, *req.Version)
	switch {
	case errors.Is(err, campaign.ErrNotCancellable):
		writeError(w, http.StatusConflict, "not_cancellable", "")
	case err != nil:
		campaignError(w, "cancel campaign", err)
	default:
		writeJSON(w, http.StatusOK, map[string]any{"campaign": v})
	}
}
