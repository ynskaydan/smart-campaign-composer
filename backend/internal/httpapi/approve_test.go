package httpapi

import (
	"context"
	"testing"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/campaign"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/content"
	"github.com/ynskaydan/smart-campaign-composer/backend/internal/delivery"
)

func approveBody(version, sms, email string) string {
	return `{"version":` + version + `,"expected_sms":` + sms + `,"expected_email":` + email + `}`
}

func TestApprove(t *testing.T) {
	var gotID int64
	var gotVersion int32
	var gotExpected delivery.Counts
	f := &fakeCampaigns{approve: func(_ context.Context, id int64, v int32, exp delivery.Counts) (campaign.ApproveResult, error) {
		gotID, gotVersion, gotExpected = id, v, exp
		switch v {
		case 9:
			return campaign.ApproveResult{}, campaign.ErrConflict
		case 8:
			return campaign.ApproveResult{}, campaign.ErrNotApprovable
		case 7:
			return campaign.ApproveResult{}, campaign.ErrNoContent
		case 6:
			return campaign.ApproveResult{}, campaign.ErrAllEmpty
		case 5:
			return campaign.ApproveResult{}, &campaign.BlockedError{Issues: []content.Issue{
				{Field: content.FieldSMS, Code: "too_long", Severity: content.Block}}}
		case 4:
			return campaign.ApproveResult{}, &campaign.CountMismatchError{Actual: delivery.Counts{SMS: 3, Email: 4}}
		case 3:
			return campaign.ApproveResult{}, campaign.ErrNotFound
		case 2:
			return campaign.ApproveResult{}, context.DeadlineExceeded
		}
		view := draftView(id)
		view.Status = campaign.StatusApproved
		return campaign.ApproveResult{Campaign: view,
			Warnings: []campaign.Warning{{Code: campaign.WarnChannelEmpty, Channel: delivery.SMS}}}, nil
	}}
	d := campaignDeps(f)

	rec, out := do(t, d, "POST", "/api/campaigns/7/approve", approveBody("1", "10", "12"))
	if rec.Code != 200 || gotID != 7 || gotVersion != 1 || gotExpected != (delivery.Counts{SMS: 10, Email: 12}) {
		t.Fatalf("%d %v id=%d v=%d exp=%+v", rec.Code, out, gotID, gotVersion, gotExpected)
	}
	c, _ := out["campaign"].(map[string]any)
	ws, _ := out["warnings"].([]any)
	w0, _ := ws[0].(map[string]any)
	if c["status"] != "approved" || len(ws) != 1 || w0["code"] != "channel_empty" || w0["channel"] != "sms" {
		t.Fatalf("body = %v", out)
	}
	// Zero is a valid expected count (a channel can be empty).
	if rec, _ := do(t, d, "POST", "/api/campaigns/7/approve", approveBody("1", "0", "0")); rec.Code != 200 {
		t.Fatalf("zero counts: code %d", rec.Code)
	}

	errs := []struct {
		version string
		code    int
		errCode string
	}{
		{"9", 409, "version_conflict"},
		{"8", 409, "not_approvable"},
		{"7", 422, "no_content"},
		{"6", 422, "all_empty"},
		{"5", 422, "blocked"},
		{"4", 409, "count_mismatch"},
		{"3", 404, "not_found"},
		{"2", 500, "internal"},
	}
	for _, tc := range errs {
		rec, out := do(t, d, "POST", "/api/campaigns/7/approve", approveBody(tc.version, "1", "1"))
		if rec.Code != tc.code || out["error"] != tc.errCode {
			t.Errorf("version %s: %d %v, want %d %s", tc.version, rec.Code, out, tc.code, tc.errCode)
		}
	}

	// The 422 and 409 bodies carry what the UI needs.
	_, out = do(t, d, "POST", "/api/campaigns/7/approve", approveBody("4", "1", "1"))
	if out["actual_sms"] != float64(3) || out["actual_email"] != float64(4) {
		t.Fatalf("count_mismatch body = %v", out)
	}
	_, out = do(t, d, "POST", "/api/campaigns/7/approve", approveBody("5", "1", "1"))
	if is, _ := out["issues"].([]any); len(is) != 1 {
		t.Fatalf("blocked body = %v", out)
	}
}

func TestApproveBadRequest(t *testing.T) {
	called := false
	d := campaignDeps(&fakeCampaigns{approve: func(context.Context, int64, int32, delivery.Counts) (campaign.ApproveResult, error) {
		called = true
		return campaign.ApproveResult{}, nil
	}})
	bodies := []string{
		``, `{}`, `[]`,
		`{"expected_sms":1,"expected_email":1}`,                      // version is required
		`{"version":1,"expected_email":1}`,                           // expected_sms is required
		`{"version":1,"expected_sms":1}`,                             // expected_email is required
		`{"version":1,"expected_sms":-1,"expected_email":1}`,         // negative
		`{"version":1,"expected_sms":1,"expected_email":1,"x":true}`, // unknown field
		`{"version":1,"expected_sms":"1","expected_email":1}`,        // wrong type
		`{"version":1,"expected_sms":1,"expected_email":1} {"a":1}`,  // trailing data
	}
	for _, b := range bodies {
		if rec, _ := do(t, d, "POST", "/api/campaigns/7/approve", b); rec.Code != 400 {
			t.Errorf("body %q: code %d", b, rec.Code)
		}
	}
	for _, id := range []string{"0", "-1", "abc"} {
		if rec, _ := do(t, d, "POST", "/api/campaigns/"+id+"/approve", approveBody("1", "1", "1")); rec.Code != 404 {
			t.Errorf("id %s: code %d", id, rec.Code)
		}
	}
	if called {
		t.Fatal("the service ran for a bad request")
	}
}

func TestCancel(t *testing.T) {
	var gotID int64
	f := &fakeCampaigns{cancel: func(_ context.Context, id int64, v int32) (campaign.View, error) {
		gotID = id
		switch v {
		case 9:
			return campaign.View{}, campaign.ErrConflict
		case 8:
			return campaign.View{}, campaign.ErrNotCancellable
		case 3:
			return campaign.View{}, campaign.ErrNotFound
		}
		view := draftView(id)
		view.Status = campaign.StatusCancelled
		return view, nil
	}}
	d := campaignDeps(f)
	rec, out := do(t, d, "POST", "/api/campaigns/5/cancel", `{"version":1}`)
	if c, _ := out["campaign"].(map[string]any); rec.Code != 200 || gotID != 5 || c["status"] != "cancelled" {
		t.Fatalf("%d %v", rec.Code, out)
	}
	for _, tc := range []struct {
		body    string
		code    int
		errCode string
	}{
		{`{"version":9}`, 409, "version_conflict"},
		{`{"version":8}`, 409, "not_cancellable"},
		{`{"version":3}`, 404, "not_found"},
		{`{}`, 400, "bad_request"},
		{`{"version":1,"x":1}`, 400, "bad_request"},
	} {
		rec, out := do(t, d, "POST", "/api/campaigns/5/cancel", tc.body)
		if rec.Code != tc.code || out["error"] != tc.errCode {
			t.Errorf("body %s: %d %v, want %d %s", tc.body, rec.Code, out, tc.code, tc.errCode)
		}
	}
}
