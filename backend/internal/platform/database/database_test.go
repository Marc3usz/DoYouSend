package database

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestViolationHelpers(t *testing.T) {
	unique := &pgconn.PgError{Code: "23505", ConstraintName: "recipients_email_key"}
	foreign := &pgconn.PgError{Code: "23503", ConstraintName: "members_group_id_fkey"}
	other := &pgconn.PgError{Code: "42P01", ConstraintName: "ignored"}

	tests := []struct {
		name          string
		err           error
		wantUnique    string
		wantIsUnique  bool
		wantForeign   string
		wantIsForeign bool
	}{
		{"unique violation", unique, "recipients_email_key", true, "", false},
		{"foreign key violation", foreign, "", false, "members_group_id_fkey", true},
		{"wrapped unique violation", fmt.Errorf("insert: %w", unique), "recipients_email_key", true, "", false},
		{"wrapped foreign key violation", fmt.Errorf("insert: %w", foreign), "", false, "members_group_id_fkey", true},
		{"other SQL state", other, "", false, "", false},
		{"non-Postgres error", errors.New("boom"), "", false, "", false},
		{"nil error", nil, "", false, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			constraint, ok := UniqueViolation(tt.err)
			if constraint != tt.wantUnique || ok != tt.wantIsUnique {
				t.Errorf("UniqueViolation() = %q, %v; want %q, %v", constraint, ok, tt.wantUnique, tt.wantIsUnique)
			}
			constraint, ok = ForeignKeyViolation(tt.err)
			if constraint != tt.wantForeign || ok != tt.wantIsForeign {
				t.Errorf("ForeignKeyViolation() = %q, %v; want %q, %v", constraint, ok, tt.wantForeign, tt.wantIsForeign)
			}
		})
	}
}

func TestOpenWithoutURL(t *testing.T) {
	pool, err := Open(context.Background(), "")

	if !errors.Is(err, ErrNoURL) || pool != nil {
		t.Errorf("Open(\"\") = %v, %v; want nil pool and ErrNoURL", pool, err)
	}
}

// The connection string carries the password; a parse error must not echo it.
func TestOpenInvalidURLDoesNotLeakThePassword(t *testing.T) {
	const secret = "s3cret-pass"

	pool, err := Open(context.Background(), "postgres://user:"+secret+"@db.example.test:notaport/app")

	if err == nil || pool != nil {
		t.Fatalf("Open() = %v, %v; want an error", pool, err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Errorf("error leaks the password: %v", err)
	}
}
