package recipients

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

// Errors of the recipient service. Match them with errors.Is.
var (
	ErrNotFound       = errors.New("recipient not found")
	ErrRecipientInUse = errors.New("recipient appears in the batch history")
	ErrInvalidInput   = errors.New("invalid input")
	ErrInvalidParams  = errors.New("invalid request parameters")
	// ErrContactNotFixable: FixContact was asked to change a channel that works.
	ErrContactNotFixable = errors.New("contact channel has no issue to fix")
)

// ValidationError carries every field problem of one rejected request. It
// matches ErrInvalidInput with errors.Is.
type ValidationError struct {
	Fields []FieldError
}

func (e *ValidationError) Error() string {
	msgs := make([]string, len(e.Fields))
	for i, f := range e.Fields {
		msgs[i] = f.Error()
	}
	return "invalid input: " + strings.Join(msgs, "; ")
}

// Is makes errors.Is(err, ErrInvalidInput) match a ValidationError.
func (e *ValidationError) Is(target error) bool {
	return target == ErrInvalidInput
}

// ParamError carries the problems of a request's query or path parameters
// (filters, paging, the recipient ID), as opposed to the submitted fields of
// a ValidationError: the contract answers them with invalid_request. It
// matches ErrInvalidParams with errors.Is.
type ParamError struct {
	Fields []FieldError
}

func (e *ParamError) Error() string {
	msgs := make([]string, len(e.Fields))
	for i, f := range e.Fields {
		msgs[i] = f.Error()
	}
	return "invalid request parameters: " + strings.Join(msgs, "; ")
}

// Is makes errors.Is(err, ErrInvalidParams) match a ParamError.
func (e *ParamError) Is(target error) bool {
	return target == ErrInvalidParams
}

// List limits (openapi.yaml GET /recipients).
const (
	DefaultPageSize = 50
	MaxPageSize     = 200
	MaxQueryLength  = 100 // runes
)

// Filter narrows the recipients the store returns.
type Filter struct {
	// Query matches a fragment of the name, e-mail or phone, ignoring case.
	Query string
	// Type, when set, keeps only recipients of this type.
	Type Type
	// Class, when set, keeps only recipients assigned to this normalized class.
	Class string
	// NamesOnly makes Query match the name only, not the e-mail or phone.
	NamesOnly bool
	// IDs, when set, keeps only these recipients (at most MaxPageSize); unknown IDs
	// are left out. Used to name people already picked, e.g. excluded ones.
	IDs []string
}

// SortField names a column by which recipients can be sorted.
type SortField string

// Supported recipient sort columns.
const (
	SortName  SortField = "name"
	SortType  SortField = "type"
	SortClass SortField = "class"
	SortEmail SortField = "email"
	SortPhone SortField = "phone"
)

// SortOrder is the sort direction: "asc" or "desc".
type SortOrder string

// Supported sort directions.
const (
	OrderAsc  SortOrder = "asc"
	OrderDesc SortOrder = "desc"
)

// ListQuery is a page request of GET /recipients.
type ListQuery struct {
	Filter
	// Issue, when set, keeps only recipients who cannot be reached on it.
	Issue  Channel
	Sort   SortField
	Order  SortOrder
	Limit  int
	Offset int
}

// Page is one page of recipients plus the number of all matches.
type Page struct {
	Items []Recipient
	Total int
}

// Details is a recipient with the custom groups they belong to.
type Details struct {
	Recipient
	GroupIDs []string
}

// Input is what an administrator submits when adding or editing a recipient.
type Input struct {
	FirstName string
	LastName  string
	Email     string
	Phone     string
	Type      Type
	// Classes replace the recipient's classes; nil keeps them unchanged on
	// Update and means no class on Create.
	Classes *[]string
	// ContactPreference replaces the preferred channel; nil keeps it on Update
	// and means no preference on Create. A pointer to "" clears it.
	ContactPreference *ContactPreference
}

// normalize applies the same clean-up as a file import (recordToRecipient):
// trimmed fields, a phone number in E.164 where it can be derived and
// normalized class names.
func (in Input) normalize() Recipient {
	r := Recipient{
		FirstName: strings.TrimSpace(in.FirstName),
		LastName:  strings.TrimSpace(in.LastName),
		Email:     strings.TrimSpace(in.Email),
		Phone:     strings.TrimSpace(in.Phone),
		Type:      Type(strings.TrimSpace(string(in.Type))),
	}
	if r.Phone != "" {
		r.Phone = NormalizePhone(r.Phone)
	}
	if in.Classes != nil {
		r.Classes = NormalizeClasses(*in.Classes)
	}
	if in.ContactPreference != nil {
		r.ContactPreference = ContactPreference(strings.TrimSpace(string(*in.ContactPreference)))
	}
	return r
}

// RecipientStore is the storage the Service needs; PGStore implements it.
type RecipientStore interface {
	// ListRecipients returns every recipient matching f, sorted by last name,
	// first name and ID.
	ListRecipients(ctx context.Context, f Filter) ([]Recipient, error)
	// GetRecipient returns one recipient or fails with ErrNotFound.
	GetRecipient(ctx context.Context, id string) (Recipient, error)
	// RecipientGroupIDs returns the custom groups of a recipient, by name.
	RecipientGroupIDs(ctx context.Context, id string) ([]string, error)
	// FindContacts is Store.FindContacts.
	FindContacts(ctx context.Context, emails, phones []string) (ExistingContacts, error)
	// CreateRecipient stores r and returns it with ID and timestamps set. A
	// taken contact fails with *DuplicateContactError.
	CreateRecipient(ctx context.Context, r Recipient) (Recipient, error)
	// UpdateRecipient replaces the data of r.ID and returns the stored row.
	// It fails with ErrNotFound or *DuplicateContactError.
	UpdateRecipient(ctx context.Context, r Recipient) (Recipient, error)
	// DeleteRecipient removes a recipient and their group memberships; their
	// conversations stay, detached from the person. It fails with ErrNotFound,
	// or ErrRecipientInUse when another record still refers to them.
	DeleteRecipient(ctx context.Context, id string) error
}

// Service is the manual management of the recipient base (description.md:
// "dodawać i edytować odbiorców ręcznie").
type Service struct {
	store RecipientStore
}

// NewService returns a Service backed by store.
func NewService(store RecipientStore) *Service {
	return &Service{store: store}
}

// List returns one page of recipients. Filtering by contact issue happens
// here, with the same rules Validate uses, rather than in SQL: a school has
// a few thousand recipients at most, and a second copy of the e-mail rule in
// SQL would drift from the Go one.
func (s *Service) List(ctx context.Context, q ListQuery) (Page, error) {
	q, err := checkListQuery(q)
	if err != nil {
		return Page{}, err
	}
	all, err := s.store.ListRecipients(ctx, q.Filter)
	if err != nil {
		return Page{}, fmt.Errorf("list recipients: %w", err)
	}
	if len(q.IDs) > 0 {
		wanted := make(map[string]bool, len(q.IDs))
		for _, id := range q.IDs {
			wanted[strings.ToLower(id)] = true
		}
		kept := all[:0]
		for _, r := range all {
			if wanted[strings.ToLower(r.ID)] {
				kept = append(kept, r)
			}
		}
		all = kept
	}
	if q.Issue != "" {
		kept := all[:0]
		for _, r := range all {
			if r.HasIssue(q.Issue) {
				kept = append(kept, r)
			}
		}
		all = kept
	}

	sortRecipients(all, q.Sort, q.Order)

	page := Page{Total: len(all), Items: []Recipient{}}
	if q.Offset < len(all) {
		page.Items = all[q.Offset:min(q.Offset+q.Limit, len(all))]
	}
	return page, nil
}

// Lookup is List for the message composer (GET /recipients/lookup): senders
// pick individual people and exclusions by name. The query matches names only,
// so a sender cannot find out whose an address or a number is, and the issue
// filter, which is about fixing contact data, does not apply.
func (s *Service) Lookup(ctx context.Context, q ListQuery) (Page, error) {
	q.Issue = ""
	q.NamesOnly = true
	if q.Sort == SortEmail || q.Sort == SortPhone {
		q.Sort = SortName
	}
	return s.List(ctx, q)
}

// Duplicates returns groups of recipients that look like the same person entered twice
// (GET /recipients/duplicates): same type, first and last name. See FindNameDuplicates.
func (s *Service) Duplicates(ctx context.Context) ([]Duplicate, error) {
	all, err := s.store.ListRecipients(ctx, Filter{})
	if err != nil {
		return nil, fmt.Errorf("list recipients for duplicates: %w", err)
	}
	return FindNameDuplicates(all), nil
}

// Stats are the counts behind the data-quality panel (GET /recipients/stats).
// WithoutEmail and WithoutPhone use the same rule as the "issue" filter of List.
type Stats struct {
	Total        int
	Parents      int
	Students     int
	WithoutEmail int
	WithoutPhone int
	// Unreachable counts people with neither a working e-mail nor a working
	// phone: the ones a message would not reach on any channel.
	Unreachable int
}

// Stats counts the whole recipient base in one read. The contact rules are
// applied here, in Go, for the same reason as in List.
func (s *Service) Stats(ctx context.Context) (Stats, error) {
	all, err := s.store.ListRecipients(ctx, Filter{})
	if err != nil {
		return Stats{}, fmt.Errorf("count recipients: %w", err)
	}
	st := Stats{Total: len(all)}
	for _, r := range all {
		switch r.Type {
		case TypeParent:
			st.Parents++
		case TypeStudent:
			st.Students++
		}
		noEmail, noPhone := r.HasIssue(ChannelEmail), r.HasIssue(ChannelSMS)
		if noEmail {
			st.WithoutEmail++
		}
		if noPhone {
			st.WithoutPhone++
		}
		if noEmail && noPhone {
			st.Unreachable++
		}
	}
	return st, nil
}

func checkListQuery(q ListQuery) (ListQuery, error) {
	var errs []FieldError
	q.Query = strings.TrimSpace(q.Query)
	if utf8.RuneCountInString(q.Query) > MaxQueryLength {
		errs = append(errs, FieldError{Field: "q", Message: fmt.Sprintf("longer than %d characters", MaxQueryLength)})
	}
	if q.Type != "" && q.Type != TypeParent && q.Type != TypeStudent {
		errs = append(errs, FieldError{Field: "type", Message: "type must be 'parent' or 'student'"})
	}
	if q.Class = NormalizeClass(q.Class); q.Class != "" && !ValidClass(q.Class) {
		errs = append(errs, FieldError{Field: "class", Message: "not a valid class name, expected e.g. 3A"})
	}
	if len(q.IDs) > MaxPageSize {
		errs = append(errs, FieldError{Field: "ids", Message: fmt.Sprintf("at most %d ids", MaxPageSize)})
	}
	if q.Issue != "" && q.Issue != ChannelEmail && q.Issue != ChannelSMS {
		errs = append(errs, FieldError{Field: "issue", Message: "issue must be 'email' or 'sms'"})
	}
	if q.Sort == "" {
		q.Sort = SortName
	}
	switch q.Sort {
	case SortName, SortType, SortClass, SortEmail, SortPhone:
	default:
		errs = append(errs, FieldError{Field: "sort", Message: "sort must be one of: name, type, class, email, phone"})
	}
	if q.Order == "" {
		q.Order = OrderAsc
	}
	switch q.Order {
	case OrderAsc, OrderDesc:
	default:
		errs = append(errs, FieldError{Field: "order", Message: "order must be 'asc' or 'desc'"})
	}
	switch {
	case q.Limit == 0:
		q.Limit = DefaultPageSize
	case q.Limit < 0 || q.Limit > MaxPageSize:
		errs = append(errs, FieldError{Field: "limit", Message: fmt.Sprintf("limit must be between 1 and %d", MaxPageSize)})
	}
	if q.Offset < 0 {
		errs = append(errs, FieldError{Field: "offset", Message: "offset must not be negative"})
	}
	if len(errs) > 0 {
		return ListQuery{}, &ParamError{Fields: errs}
	}
	return q, nil
}

// Get returns one recipient with their custom groups.
func (s *Service) Get(ctx context.Context, id string) (Details, error) {
	id, err := checkID(id)
	if err != nil {
		return Details{}, err
	}
	r, err := s.store.GetRecipient(ctx, id)
	if err != nil {
		return Details{}, fmt.Errorf("get recipient %s: %w", id, err)
	}
	groupIDs, err := s.store.RecipientGroupIDs(ctx, id)
	if err != nil {
		return Details{}, fmt.Errorf("groups of recipient %s: %w", id, err)
	}
	return Details{Recipient: r, GroupIDs: groupIDs}, nil
}

// Create adds a recipient. A contact used by someone else fails with
// *DuplicateContactError naming that person, so the UI can link to them.
func (s *Service) Create(ctx context.Context, in Input) (Recipient, error) {
	r, err := s.checkInput(ctx, "", in)
	if err != nil {
		return Recipient{}, err
	}
	created, err := s.store.CreateRecipient(ctx, r)
	if err != nil {
		return Recipient{}, fmt.Errorf("create recipient: %w", err)
	}
	return created, nil
}

// Update replaces a recipient's data.
func (s *Service) Update(ctx context.Context, id string, in Input) (Recipient, error) {
	id, err := checkID(id)
	if err != nil {
		return Recipient{}, err
	}
	// Check existence first: a 404 is more useful than field errors for a
	// recipient someone else has just deleted.
	current, err := s.store.GetRecipient(ctx, id)
	if err != nil {
		return Recipient{}, fmt.Errorf("get recipient %s: %w", id, err)
	}
	if in.Classes == nil {
		in.Classes = &current.Classes
	}
	if in.ContactPreference == nil {
		in.ContactPreference = &current.ContactPreference
	}
	r, err := s.checkInput(ctx, id, in)
	if err != nil {
		return Recipient{}, err
	}
	r.ID = id
	updated, err := s.store.UpdateRecipient(ctx, r)
	if err != nil {
		return Recipient{}, fmt.Errorf("update recipient %s: %w", id, err)
	}
	return updated, nil
}

// ContactFix is what a sender may change through FixContact: a nil field
// stays as it is.
type ContactFix struct {
	Email *string
	Phone *string
}

// FixContact fills in a missing or invalid e-mail address or phone number
// (ADR-0013). Unlike Update it is open to senders, so it only touches a
// channel that has an issue: a working contact is never overwritten
// (ErrContactNotFixable). It returns the updated recipient and the channels
// it changed.
func (s *Service) FixContact(ctx context.Context, id string, fix ContactFix) (Recipient, []Channel, error) {
	id, err := checkID(id)
	if err != nil {
		return Recipient{}, nil, err
	}
	var errs []FieldError
	for _, f := range []struct {
		name  string
		value *string
	}{{"email", fix.Email}, {"phone", fix.Phone}} {
		if f.value != nil && strings.TrimSpace(*f.value) == "" {
			errs = append(errs, FieldError{Field: f.name, Message: "must not be empty"})
		}
	}
	if fix.Email == nil && fix.Phone == nil {
		errs = append(errs, FieldError{Field: "email", Message: "give an e-mail address or a phone number"})
	}
	if len(errs) > 0 {
		return Recipient{}, nil, &ValidationError{Fields: errs}
	}

	current, err := s.store.GetRecipient(ctx, id)
	if err != nil {
		return Recipient{}, nil, fmt.Errorf("get recipient %s: %w", id, err)
	}
	in := Input{
		FirstName: current.FirstName, LastName: current.LastName,
		Email: current.Email, Phone: current.Phone,
		Type: current.Type, Classes: &current.Classes,
		ContactPreference: &current.ContactPreference,
	}
	var fixed []Channel
	if fix.Email != nil {
		if !current.HasIssue(ChannelEmail) {
			return Recipient{}, nil, fmt.Errorf("fix e-mail of %s: %w", id, ErrContactNotFixable)
		}
		in.Email = *fix.Email
		fixed = append(fixed, ChannelEmail)
	}
	if fix.Phone != nil {
		if !current.HasIssue(ChannelSMS) {
			return Recipient{}, nil, fmt.Errorf("fix phone of %s: %w", id, ErrContactNotFixable)
		}
		in.Phone = *fix.Phone
		fixed = append(fixed, ChannelSMS)
	}

	r, err := s.checkInput(ctx, id, in)
	if err != nil {
		return Recipient{}, nil, err
	}
	r.ID = id
	updated, err := s.store.UpdateRecipient(ctx, r)
	if err != nil {
		return Recipient{}, nil, fmt.Errorf("fix contact of %s: %w", id, err)
	}
	return updated, fixed, nil
}

// Delete removes a recipient. Someone already messaged cannot be deleted:
// the history must keep showing who received a batch.
func (s *Service) Delete(ctx context.Context, id string) error {
	id, err := checkID(id)
	if err != nil {
		return err
	}
	if err := s.store.DeleteRecipient(ctx, id); err != nil {
		return fmt.Errorf("delete recipient %s: %w", id, err)
	}
	return nil
}

// checkInput normalizes and validates in, then makes sure no other recipient
// than selfID uses its e-mail or phone. The unique indexes still guard
// against a concurrent request; this check exists to name the other person.
func (s *Service) checkInput(ctx context.Context, selfID string, in Input) (Recipient, error) {
	r := in.normalize()
	if errs := r.Validate(); len(errs) > 0 {
		return Recipient{}, &ValidationError{Fields: errs}
	}

	var emails, phones []string
	if r.Email != "" {
		emails = []string{normalizeEmail(r.Email)}
	}
	if r.Phone != "" {
		phones = []string{r.Phone}
	}
	existing, err := s.store.FindContacts(ctx, emails, phones)
	if err != nil {
		return Recipient{}, fmt.Errorf("look up contacts: %w", err)
	}
	if owner, ok := existing.Emails[normalizeEmail(r.Email)]; ok && owner != selfID {
		return Recipient{}, &DuplicateContactError{Field: "email", ExistingID: owner}
	}
	if owner, ok := existing.Phones[r.Phone]; ok && owner != selfID {
		return Recipient{}, &DuplicateContactError{Field: "phone", ExistingID: owner}
	}
	return r, nil
}

func checkID(id string) (string, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	if !idPattern.MatchString(id) {
		return "", &ParamError{Fields: []FieldError{{Field: "id", Message: "not a valid ID"}}}
	}
	return id, nil
}

func sortRecipients(rs []Recipient, field SortField, order SortOrder) {
	cmp := func(i, j int) bool {
		a, b := rs[i], rs[j]
		var primary int
		switch field {
		case SortType:
			primary = strings.Compare(string(a.Type), string(b.Type))
		case SortClass:
			ca, cb := "", ""
			if len(a.Classes) > 0 {
				ca = a.Classes[0]
			}
			if len(b.Classes) > 0 {
				cb = b.Classes[0]
			}
			primary = strings.Compare(ca, cb)
		case SortEmail:
			primary = strings.Compare(strings.ToLower(a.Email), strings.ToLower(b.Email))
		case SortPhone:
			primary = strings.Compare(a.Phone, b.Phone)
		case SortName:
			fallthrough
		default:
			primary = compareNames(a, b)
		}

		if primary != 0 {
			if order == OrderDesc {
				return primary > 0
			}
			return primary < 0
		}

		tie := compareNames(a, b)
		if tie != 0 {
			if order == OrderDesc && field == SortName {
				return tie > 0
			}
			return tie < 0
		}
		if order == OrderDesc && field == SortName {
			return a.ID > b.ID
		}
		return a.ID < b.ID
	}
	sort.SliceStable(rs, cmp)
}

func compareNames(a, b Recipient) int {
	if c := strings.Compare(strings.ToLower(a.LastName), strings.ToLower(b.LastName)); c != 0 {
		return c
	}
	return strings.Compare(strings.ToLower(a.FirstName), strings.ToLower(b.FirstName))
}
