package campaigns

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PolicyDefaults are the global reply settings (admin panel).
type PolicyDefaults struct {
	AllowReplies bool
	Routing      ReplyRouting
	Notify       NotifyMode
	// ReplyDomain receives e-mail answers; empty when inbound e-mail is not set up.
	ReplyDomain string
	// TwoWayNumber is the 2WAY number; SenderName the one-way SMS sender.
	TwoWayNumber, SenderName   string
	EmailProvider, SMSProvider string
	DryRun                     bool
}

// PGPolicyResolver resolves a campaign's reply policy from the settings, the
// sender address and the user (later ones win; the campaign itself overrides
// last, in Service). Nothing is hardcoded: every level is configurable.
type PGPolicyResolver struct {
	pool     *pgxpool.Pool
	defaults func() PolicyDefaults
}

// NewPGPolicyResolver returns a resolver reading defaults on every call.
func NewPGPolicyResolver(pool *pgxpool.Pool, defaults func() PolicyDefaults) *PGPolicyResolver {
	return &PGPolicyResolver{pool: pool, defaults: defaults}
}

// ReplyPolicy implements PolicyResolver.
func (r *PGPolicyResolver) ReplyPolicy(ctx context.Context, userID string, sender EmailSender) (ReplyPolicy, error) {
	d := r.defaults()
	p := ReplyPolicy{
		AllowReplies: d.AllowReplies, Routing: d.Routing, Notify: d.Notify, ReplyDomain: d.ReplyDomain,
		TwoWayNumber: d.TwoWayNumber, SenderName: d.SenderName,
		EmailProvider: d.EmailProvider, SMSProvider: d.SMSProvider, DryRun: d.DryRun,
	}
	var userRouting, userNotify, addrRouting *string
	err := r.pool.QueryRow(ctx, `
		SELECT u.reply_routing::text, u.notify_on_reply::text,
		       (SELECT sa.reply_routing::text FROM sender_addresses sa WHERE sa.email = lower($2))
		FROM users u WHERE u.id = $1`, userID, sender.From.Email).Scan(&userRouting, &userNotify, &addrRouting)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return ReplyPolicy{}, fmt.Errorf("reply policy: %w", err)
	}
	for _, v := range []*string{addrRouting, userRouting} {
		if v != nil && ReplyRouting(*v).Valid() {
			p.Routing = ReplyRouting(*v)
		}
	}
	if userNotify != nil && NotifyMode(*userNotify).Valid() {
		p.Notify = NotifyMode(*userNotify)
	}
	return p.withSMSFrom(), nil
}
