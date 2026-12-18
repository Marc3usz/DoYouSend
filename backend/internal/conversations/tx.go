package conversations

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// EnsureOpen returns the open conversation between owner and each recipient,
// creating the missing ones with originCampaign, inside the caller's
// transaction (a campaign is stored with its conversations or not at all).
// The map goes from recipient ID to conversation ID.
func EnsureOpen(ctx context.Context, tx pgx.Tx, owner string, recipientIDs []string, originCampaign string) (map[string]string, error) {
	if len(recipientIDs) == 0 {
		return map[string]string{}, nil
	}
	var origin *string
	if originCampaign != "" {
		origin = &originCampaign
	}
	// ON CONFLICT waits for a concurrent campaign of the same author that is
	// creating the same pair and then keeps its conversation.
	if _, err := tx.Exec(ctx, `
		INSERT INTO conversations (recipient_id, owner_user_id, origin_campaign_id)
		SELECT r, $1, $3 FROM unnest($2::uuid[]) AS r
		ON CONFLICT (recipient_id, owner_user_id)
		    WHERE state = 'open' AND recipient_id IS NOT NULL AND owner_user_id IS NOT NULL
		DO NOTHING`, owner, recipientIDs, origin); err != nil {
		return nil, fmt.Errorf("open conversations: %w", err)
	}
	rows, err := tx.Query(ctx, `
		SELECT recipient_id::text, id::text FROM conversations
		WHERE owner_user_id = $1 AND state = 'open' AND recipient_id = ANY($2::uuid[])`, owner, recipientIDs)
	if err != nil {
		return nil, fmt.Errorf("find conversations: %w", err)
	}
	out := make(map[string]string, len(recipientIDs))
	var rid, cid string
	_, err = pgx.ForEachRow(rows, []any{&rid, &cid}, func() error {
		out[rid] = cid
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("find conversations: %w", err)
	}
	if len(out) != len(uniq(recipientIDs)) {
		return nil, fmt.Errorf("open conversations: %d of %d found", len(out), len(uniq(recipientIDs)))
	}
	return out, nil
}

func uniq(ids []string) map[string]bool {
	m := make(map[string]bool, len(ids))
	for _, id := range ids {
		m[strings.ToLower(id)] = true
	}
	return m
}

// ReplyTokens returns the Reply-To token of each conversation, creating the
// missing ones. A token is random, so it reveals nothing about IDs.
func ReplyTokens(ctx context.Context, tx pgx.Tx, conversationIDs []string) (map[string]string, error) {
	if len(conversationIDs) == 0 {
		return map[string]string{}, nil
	}
	tokens := make([]string, len(conversationIDs))
	for i := range tokens {
		t, err := NewToken()
		if err != nil {
			return nil, err
		}
		tokens[i] = t
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO reply_tokens (token, conversation_id)
		SELECT t, c FROM unnest($1::text[], $2::uuid[]) AS x(t, c)
		WHERE NOT EXISTS (SELECT 1 FROM reply_tokens r WHERE r.conversation_id = x.c)`, tokens, conversationIDs); err != nil {
		return nil, fmt.Errorf("create reply tokens: %w", err)
	}
	rows, err := tx.Query(ctx, `
		SELECT DISTINCT ON (conversation_id) conversation_id::text, token FROM reply_tokens
		WHERE conversation_id = ANY($1::uuid[]) ORDER BY conversation_id, created_at`, conversationIDs)
	if err != nil {
		return nil, fmt.Errorf("read reply tokens: %w", err)
	}
	out := make(map[string]string, len(conversationIDs))
	var cid, tok string
	_, err = pgx.ForEachRow(rows, []any{&cid, &tok}, func() error {
		out[cid] = tok
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("read reply tokens: %w", err)
	}
	return out, nil
}

// tokenEncoding is lowercase base32 without padding: letters and 2-7 only.
var tokenEncoding = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

// NewToken returns a random 32-character reply token (160 bits).
func NewToken() (string, error) {
	var b [20]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("reply token: %w", err)
	}
	return tokenEncoding.EncodeToString(b[:]), nil
}

// ReplyAddress is the Reply-To of a conversation: r+<token>@domain.
func ReplyAddress(token, domain string) string {
	return "r+" + token + "@" + domain
}
