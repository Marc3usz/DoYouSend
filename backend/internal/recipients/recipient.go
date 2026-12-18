package recipients

import (
	"strings"
	"time"
)

// Type distinguishes who a recipient is in the school context.
type Type string

// Recipient types.
const (
	TypeParent  Type = "parent"
	TypeStudent Type = "student"
)

// Recipient mirrors a row of the recipients table.
type Recipient struct {
	ID        string
	FirstName string
	LastName  string
	Email     string
	Phone     string
	Type      Type
	// Classes are the normalized class names (ADR-0009), sorted with
	// CompareClasses: a student's own class, or the classes of a parent's
	// children. Empty when the recipient has no class.
	Classes []string
	// ContactPreference is the channel the recipient would rather get messages
	// on; empty means no preference (see TargetChannels).
	ContactPreference ContactPreference
	// EmailOptedOut and SMSOptedOut: the person asked to get nothing more on
	// that channel (e.g. replied STOP). Campaigns skip the channel; replies from
	// them still reach their conversation.
	EmailOptedOut bool
	SMSOptedOut   bool
	CreatedAt     time.Time
	UpdatedAt     time.Time
}

// Validate checks a Recipient against the data-quality rules from description.md:
// a valid e-mail and/or phone number, and at least one contact channel present.
// It returns all violations at once (not just the first) so a CSV import report
// can show a complete picture per row.
func (r Recipient) Validate() []FieldError {
	var errs []FieldError

	if strings.TrimSpace(r.FirstName) == "" {
		errs = append(errs, FieldError{Field: "first_name", Message: "first name is required"})
	}
	if strings.TrimSpace(r.LastName) == "" {
		errs = append(errs, FieldError{Field: "last_name", Message: "last name is required"})
	}
	if r.Type != TypeParent && r.Type != TypeStudent {
		errs = append(errs, FieldError{Field: "type", Message: "type must be 'parent' or 'student'"})
	}

	if r.Email != "" {
		if err := ValidateEmail(r.Email); err != nil {
			errs = append(errs, FieldError{Field: "email", Message: err.Error()})
		}
	}
	// Validate the normalized form: callers may still hold loose CSV/UI input
	// ("500 100 101", "+48 500 100 101") at this point, since normalization
	// only needs to happen once, right before a value is persisted.
	if r.Phone != "" {
		if err := ValidatePhone(NormalizePhone(r.Phone)); err != nil {
			errs = append(errs, FieldError{Field: "phone", Message: err.Error()})
		}
	}
	if r.Email == "" && r.Phone == "" {
		errs = append(errs, FieldError{Field: "contact", Message: "recipient must have an e-mail or a phone number"})
	}
	errs = append(errs, validateClasses(r.Type, r.Classes)...)
	if !ValidPreference(r.ContactPreference) {
		errs = append(errs, FieldError{Field: "contact_preference", Message: "preference must be 'email', 'sms' or empty"})
	}

	return errs
}

// FieldError attaches a validation message to the offending field, so callers
// (CSV import, HTTP handlers) can report exactly what is wrong with which row.
type FieldError struct {
	Field   string
	Message string
}

func (e FieldError) Error() string {
	return e.Field + ": " + e.Message
}
