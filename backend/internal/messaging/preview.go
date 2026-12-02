package messaging

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Marc3usz/DoYouSend/backend/internal/groups"
	"github.com/Marc3usz/DoYouSend/backend/internal/recipients"
)

// SelectionResolver expands the sender's choice of groups and people into the final,
// deduplicated recipient list. *groups.Resolver satisfies it.
type SelectionResolver interface {
	Resolve(ctx context.Context, sel groups.Selection) (groups.Resolution, error)
}

// Estimate is everything the composer shows before the sender confirms a batch
// (openapi.yaml SendEstimate).
type Estimate struct {
	// SMSPartLimit is the most parts one SMS may have (0: no limit). An SMS over
	// it is not sent (delivery fails it at planning); the e-mail still goes.
	SMSPartLimit int
	// Template measures the body exactly as typed, before placeholders are filled in.
	Template            SMSLength
	Placeholders        []string
	UnknownPlaceholders []string
	// Recipients is the size of the resolved list, whether or not the body renders.
	Recipients int
	// Summary covers the recipients whose body rendered; it is zero while the body is
	// empty or uses an unknown placeholder.
	Summary Summary
	// RenderFailedIDs are recipients lacking a value for a used placeholder.
	RenderFailedIDs []string
	// SampleBody is the body rendered for a sample recipient (e.g. first resolved, or fallback example).
	SampleBody string
	// SampleRecipientName is the name of the recipient whose data was used for SampleBody.
	SampleRecipientName string
}

// Previewer builds the pre-send Estimate for a draft.
type Previewer struct {
	resolver          SelectionResolver
	pricePerPartMilli int64
	smsPartLimit      int
}

// NewPreviewer returns a Previewer that prices every SMS part at pricePerPartMilli
// thousandths of a złoty (see ParsePrice).
func NewPreviewer(resolver SelectionResolver, pricePerPartMilli int64) *Previewer {
	return &Previewer{resolver: resolver, pricePerPartMilli: pricePerPartMilli}
}

// WithSMSPartLimit reports the operator's limit of parts per SMS (0: none) in
// every Estimate, so the composer can warn before a too long SMS is confirmed.
func (p *Previewer) WithSMSPartLimit(n int) *Previewer {
	p.smsPartLimit = n
	return p
}

// Preview measures body and, when sel picks anyone, renders it for every resolved
// recipient. The body is never altered. Problems with the content are reported in the
// Estimate; an error means the selection is malformed (groups.ErrInvalidInput) or
// resolving failed.
func (p *Previewer) Preview(ctx context.Context, body string, sel groups.Selection, targetChannels ...string) (Estimate, error) {
	return p.PreviewPreferences(ctx, body, sel, false, targetChannels...)
}

// PreviewPreferences is Preview for a batch that may follow the recipients'
// contact preferences: with respectPreferences, everyone with a preference is
// counted on their preferred channel (recipients.TargetChannels) and
// targetChannels are the backup route for the others.
func (p *Previewer) PreviewPreferences(ctx context.Context, body string, sel groups.Selection, respectPreferences bool, targetChannels ...string) (Estimate, error) {
	est := Estimate{
		SMSPartLimit:        p.smsPartLimit,
		Template:            MeasureSMS(body),
		Placeholders:        Placeholders(body),
		UnknownPlaceholders: UnknownPlaceholders(body),
	}

	sel = sel.Normalize()
	if len(sel.GroupIDs) == 0 && len(sel.RecipientIDs) == 0 {
		if body != "" && len(est.UnknownPlaceholders) == 0 {
			sample, _ := Render(body, RecipientFields("Jan", "Kowalski"))
			est.SampleBody = sample
			est.SampleRecipientName = "Jan Kowalski (dane przykładowe)"
		}
		return est, nil
	}
	res, err := p.resolver.Resolve(ctx, sel)
	if err != nil {
		return Estimate{}, fmt.Errorf("preview message: %w", err)
	}
	est.Recipients = len(res.Recipients)
	if body == "" || len(est.UnknownPlaceholders) > 0 {
		return est, nil
	}

	msgs, failed, err := renderAll(body, res.Recipients, respectPreferences, targetChannels)
	if err != nil {
		return Estimate{}, fmt.Errorf("preview message: %w", err)
	}
	est.RenderFailedIDs = failed
	est.Summary, err = Summarize(msgs, p.pricePerPartMilli, targetChannels...)
	if err != nil {
		return Estimate{}, fmt.Errorf("preview message: %w", err)
	}

	for _, r := range res.Recipients {
		text, err := Render(body, RecipientFields(r.Recipient.FirstName, r.Recipient.LastName))
		if err == nil {
			est.SampleBody = text
			fullName := strings.TrimSpace(r.Recipient.FirstName + " " + r.Recipient.LastName)
			if fullName == "" {
				fullName = r.Recipient.ID
			}
			est.SampleRecipientName = fullName
			break
		}
	}
	if est.SampleBody == "" && body != "" && len(est.UnknownPlaceholders) == 0 {
		sample, _ := Render(body, RecipientFields("Jan", "Kowalski"))
		est.SampleBody = sample
		est.SampleRecipientName = "Jan Kowalski (dane przykładowe)"
	}
	return est, nil
}

// renderAll personalises body for each recipient. A recipient with an empty value for a
// used placeholder is reported in failed and left out, never failing the others.
func renderAll(body string, list []groups.Resolved, respectPreferences bool, fallback []string) (msgs []RenderedMessage, failed []string, err error) {
	fallbackChannels := make([]recipients.Channel, len(fallback))
	for i, c := range fallback {
		fallbackChannels[i] = recipients.Channel(c)
	}
	msgs = make([]RenderedMessage, 0, len(list))
	for _, r := range list {
		text, err := Render(body, RecipientFields(r.Recipient.FirstName, r.Recipient.LastName))
		if errors.Is(err, ErrMissingValue) {
			failed = append(failed, r.Recipient.ID)
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("render for recipient %s: %w", r.Recipient.ID, err)
		}
		m := RenderedMessage{
			Body:     text,
			HasEmail: r.CanReach(groups.ChannelEmail),
			HasPhone: r.CanReach(groups.ChannelSMS),
		}
		if respectPreferences {
			for _, c := range recipients.TargetChannels(r.Recipient.ContactPreference, m.HasEmail, m.HasPhone, fallbackChannels, true) {
				m.Targets = append(m.Targets, string(c))
			}
		}
		msgs = append(msgs, m)
	}
	return msgs, failed, nil
}
