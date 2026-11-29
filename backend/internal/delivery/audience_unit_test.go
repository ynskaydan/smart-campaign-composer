package delivery

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/ynskaydan/smart-campaign-composer/backend/internal/segment"
)

func TestAudienceSelectPerChannel(t *testing.T) {
	f := segment.Fragment{SQL: "u.city = ANY($1::text[])", Args: []any{[]string{"istanbul"}}}
	tests := []struct {
		ch      Channel
		wantCol string
		wantCh  string
	}{
		{SMS, "u.phone_e164", "'sms'"},
		{Email, "u.email_norm", "'email'"},
	}
	for _, tc := range tests {
		t.Run(string(tc.ch), func(t *testing.T) {
			sql, args, err := AudienceQuery(tc.ch, f)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{tc.wantCol, tc.wantCh, f.SQL, "DISTINCT ON", "opted_out", "opted_in"} {
				if !strings.Contains(sql, want) {
					t.Errorf("SQL misses %q:\n%s", want, sql)
				}
			}
			// The other channel must not leak into the query.
			other := map[Channel]string{SMS: "email_norm", Email: "phone_e164"}[tc.ch]
			if strings.Contains(sql, other) {
				t.Errorf("SQL holds %q for channel %s", other, tc.ch)
			}
			if len(args) != 1 {
				t.Errorf("args = %v", args)
			}
		})
	}
}

func TestAudienceSelectRejectsUnknownChannel(t *testing.T) {
	for _, ch := range []Channel{"", "push", "sms; DROP TABLE users"} {
		if _, _, err := AudienceQuery(ch, segment.All()); err == nil {
			t.Errorf("channel %q must fail", ch)
		}
	}
}

func TestCountsSet(t *testing.T) {
	var c Counts
	c.Set(SMS, 3)
	c.Set(Email, 5)
	c.Set(Channel("fax"), 9) // an unknown channel changes nothing
	if c != (Counts{SMS: 3, Email: 5}) {
		t.Fatalf("counts = %+v, want sms 3, email 5", c)
	}
}

func TestUnknownChannelUsesOneError(t *testing.T) {
	_, _, err := AudienceQuery(Channel("fax"), segment.Fragment{SQL: "TRUE"})
	if !errors.Is(err, ErrUnknownChannel) || !strings.Contains(err.Error(), `"fax"`) {
		t.Fatalf("err = %v, want ErrUnknownChannel with the channel name", err)
	}
	if _, err := TryLock(context.Background(), nil, Channel("fax")); !errors.Is(err, ErrUnknownChannel) {
		t.Fatalf("TryLock err = %v, want ErrUnknownChannel", err)
	}
}
