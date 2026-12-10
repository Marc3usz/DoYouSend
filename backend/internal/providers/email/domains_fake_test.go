package email

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestFakeDomainsLifecycle(t *testing.T) {
	ctx := context.Background()
	f := NewFakeDomains(nil)

	created, err := f.CreateDomain(ctx, "szkola.example.test")
	if err != nil {
		t.Fatalf("CreateDomain() error = %v", err)
	}
	if !strings.HasPrefix(created.ID, fakeDomainPrefix) || created.Domain != "szkola.example.test" || created.Valid {
		t.Errorf("created = %+v, want a fake-domain ID, the domain and not yet valid", created)
	}
	if len(created.Records) != 3 {
		t.Fatalf("records = %d, want 3 (mail CNAME and two DKIM keys)", len(created.Records))
	}
	for _, rec := range created.Records {
		if rec.Valid || !strings.HasSuffix(rec.Host, "szkola.example.test") {
			t.Errorf("record %+v, want unvalidated and under the domain", rec)
		}
	}

	got, err := f.GetDomain(ctx, created.ID)
	if err != nil || got.Valid || got.Domain != created.Domain {
		t.Errorf("GetDomain() = %+v, %v; want the pending domain", got, err)
	}

	validated, err := f.ValidateDomain(ctx, created.ID)
	if err != nil || !validated.Valid {
		t.Fatalf("ValidateDomain() = %+v, %v; want valid", validated, err)
	}
	for _, rec := range validated.Records {
		if !rec.Valid {
			t.Errorf("record %+v not valid after validation", rec)
		}
	}
	if again, _ := f.GetDomain(ctx, created.ID); !again.Valid {
		t.Error("validation was not stored")
	}

	if err := f.DeleteDomain(ctx, created.ID); err != nil {
		t.Fatalf("DeleteDomain() error = %v", err)
	}
	// The ID still carries the fake prefix, so it keeps counting as a valid domain.
	if after, err := f.GetDomain(ctx, created.ID); err != nil || !after.Valid {
		t.Errorf("GetDomain() after delete = %+v, %v; want the restart fallback", after, err)
	}
}

func TestFakeDomainsRejectsDuplicates(t *testing.T) {
	ctx := context.Background()
	f := NewFakeDomains(nil)
	if _, err := f.CreateDomain(ctx, "szkola.example.test"); err != nil {
		t.Fatal(err)
	}

	_, err := f.CreateDomain(ctx, "szkola.example.test")

	var api *SenderAPIError
	if !errors.Is(err, ErrSenderRejected) || !errors.As(err, &api) || api.Status != 400 {
		t.Errorf("err = %v, want a 400 SenderAPIError matching ErrSenderRejected", err)
	}
}

func TestFakeDomainsAssignsDistinctRecordsPerDomain(t *testing.T) {
	ctx := context.Background()
	f := NewFakeDomains(nil)

	a, _ := f.CreateDomain(ctx, "a.example.test")
	b, _ := f.CreateDomain(ctx, "b.example.test")

	if a.ID == b.ID || a.Records[0].Host == b.Records[0].Host {
		t.Errorf("domains share identifiers: %+v vs %+v", a, b)
	}
}

func TestFakeDomainsUnknownIDs(t *testing.T) {
	ctx := context.Background()
	f := NewFakeDomains(nil)

	t.Run("a fake ID from before a restart counts as valid", func(t *testing.T) {
		got, err := f.GetDomain(ctx, fakeDomainPrefix+"42")
		if err != nil || !got.Valid || got.ID != fakeDomainPrefix+"42" {
			t.Errorf("GetDomain() = %+v, %v", got, err)
		}
		if v, err := f.ValidateDomain(ctx, fakeDomainPrefix+"42"); err != nil || !v.Valid {
			t.Errorf("ValidateDomain() = %+v, %v", v, err)
		}
		if err := f.DeleteDomain(ctx, fakeDomainPrefix+"42"); err != nil {
			t.Errorf("DeleteDomain() error = %v", err)
		}
	})

	t.Run("a foreign ID is not found", func(t *testing.T) {
		if _, err := f.GetDomain(ctx, "1234"); !errors.Is(err, ErrSenderNotFound) {
			t.Errorf("GetDomain() err = %v, want ErrSenderNotFound", err)
		}
		if _, err := f.ValidateDomain(ctx, "1234"); !errors.Is(err, ErrSenderNotFound) {
			t.Errorf("ValidateDomain() err = %v, want ErrSenderNotFound", err)
		}
		if err := f.DeleteDomain(ctx, "1234"); !errors.Is(err, ErrSenderNotFound) {
			t.Errorf("DeleteDomain() err = %v, want ErrSenderNotFound", err)
		}
	})
}

// A returned domain is a copy: editing it must not change what the fake stores.
func TestFakeDomainsReturnsCopies(t *testing.T) {
	ctx := context.Background()
	f := NewFakeDomains(nil)
	created, _ := f.CreateDomain(ctx, "szkola.example.test")

	created.Records[0].Valid = true
	created.Records[0].Host = "tampered"

	got, _ := f.GetDomain(ctx, created.ID)
	if got.Records[0].Valid || got.Records[0].Host == "tampered" {
		t.Errorf("stored record was modified through a returned copy: %+v", got.Records[0])
	}
}
