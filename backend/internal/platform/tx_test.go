package platform

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
)

// fakeTx records how the transaction ended. The embedded interface is nil: any other call panics.
type fakeTx struct {
	pgx.Tx
	commits, rollbacks int
	commitErr          error
}

func (f *fakeTx) Commit(context.Context) error   { f.commits++; return f.commitErr }
func (f *fakeTx) Rollback(context.Context) error { f.rollbacks++; return nil }

type fakeBeginner struct {
	tx       *fakeTx
	beginErr error
}

func (f *fakeBeginner) Begin(context.Context) (pgx.Tx, error) {
	if f.beginErr != nil {
		return nil, f.beginErr
	}
	return f.tx, nil
}

func TestWithTx(t *testing.T) {
	boom := errors.New("boom")
	tests := []struct {
		name         string
		fn           func(pgx.Tx) error
		commitErr    error
		beginErr     error
		wantErr      error
		wantCommits  int
		wantRollback int
	}{
		{name: "commit on success", fn: func(pgx.Tx) error { return nil }, wantCommits: 1},
		{name: "rollback on error, same error returned", fn: func(pgx.Tx) error { return boom }, wantErr: boom, wantRollback: 1},
		{name: "commit error is returned", fn: func(pgx.Tx) error { return nil }, commitErr: boom, wantErr: boom, wantCommits: 1, wantRollback: 1},
		{name: "begin error: fn does not run", fn: func(pgx.Tx) error { t.Error("fn ran"); return nil }, beginErr: boom, wantErr: boom},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tx := &fakeTx{commitErr: tc.commitErr}
			err := WithTx(context.Background(), &fakeBeginner{tx: tx, beginErr: tc.beginErr}, tc.fn)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tx.commits != tc.wantCommits || tx.rollbacks != tc.wantRollback {
				t.Fatalf("commits %d rollbacks %d, want %d and %d", tx.commits, tx.rollbacks, tc.wantCommits, tc.wantRollback)
			}
		})
	}
}

// A panic inside fn must roll back and then continue to panic.
func TestWithTxPanicRollsBack(t *testing.T) {
	tx := &fakeTx{}
	defer func() {
		if recover() == nil {
			t.Fatal("panic was swallowed")
		}
		if tx.rollbacks != 1 || tx.commits != 0 {
			t.Fatalf("commits %d rollbacks %d", tx.commits, tx.rollbacks)
		}
	}()
	_ = WithTx(context.Background(), &fakeBeginner{tx: tx}, func(pgx.Tx) error { panic("x") })
}
