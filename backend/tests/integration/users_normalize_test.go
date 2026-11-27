package integration

import (
	"context"
	"os"
	"testing"

	"github.com/jackc/pgx/v5"
)

// beginTx opens a transaction on the test database. It rolls back at the end of the test.
// A missing TEST_DATABASE_URL fails the test. It never skips.
func beginTx(t *testing.T) pgx.Tx {
	t.Helper()
	ctx := context.Background()
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Fatal("TEST_DATABASE_URL is not set")
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		_ = conn.Close(ctx)
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = tx.Rollback(ctx)
		_ = conn.Close(ctx)
	})
	return tx
}

func TestUsersGeneratedColumns(t *testing.T) {
	str := func(s string) *string { return &s }
	tests := []struct {
		name      string
		email     *string
		phone     *string
		wantEmail *string
		wantPhone *string
	}{
		{"national format", str("  Ayse@Example.COM "), str("0532 123 45 67"), str("ayse@example.com"), str("+905321234567")},
		{"tab and newline padding", str("\t\nAyse@Example.COM\r "), nil, str("ayse@example.com"), nil},
		{"capital I stays ASCII", str("IBRAHIM@Example.COM"), nil, str("ibrahim@example.com"), nil},
		{"plus 90", str("a@example.com"), str("+905321234567"), str("a@example.com"), str("+905321234567")},
		{"bare 10 digits", str("a@example.com"), str("5321234567"), str("a@example.com"), str("+905321234567")},
		{"dashes and parentheses", nil, str("(0532) 123-45-67"), nil, str("+905321234567")},
		{"landline with 0 prefix", nil, str("0212 555 00 00"), nil, nil},
		{"landline with +90", nil, str("+902125550000"), nil, nil},
		{"landline bare", nil, str("2125550000"), nil, nil},
		{"invalid phone", str("a@example.com"), str("12345"), str("a@example.com"), nil},
		{"blank email", str("   "), nil, nil, nil},
		{"no contact", nil, nil, nil, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			tx := beginTx(t)

			var gotEmail, gotPhone *string
			err := tx.QueryRow(ctx,
				`INSERT INTO users (first_name, last_name, email, phone, city)
				 VALUES ('T', 'T', $1, $2, 'istanbul') RETURNING email_norm, phone_e164`,
				tc.email, tc.phone).Scan(&gotEmail, &gotPhone)
			if err != nil {
				t.Fatal(err)
			}
			if !eq(gotEmail, tc.wantEmail) {
				t.Errorf("email_norm = %v, want %v", deref(gotEmail), deref(tc.wantEmail))
			}
			if !eq(gotPhone, tc.wantPhone) {
				t.Errorf("phone_e164 = %v, want %v", deref(gotPhone), deref(tc.wantPhone))
			}
		})
	}
}

func eq(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func deref(s *string) string {
	if s == nil {
		return "<NULL>"
	}
	return *s
}
