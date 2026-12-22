package outbox

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
)

// PGStore is the Postgres queue.
type PGStore struct{ pool *pgxpool.Pool }

// NewPGStore returns a store on pool.
func NewPGStore(pool *pgxpool.Pool) *PGStore { return &PGStore{pool: pool} }

// Insert enqueues deliveries inside tx, the caller's transaction (campaign or
// reply), so a message and its deliveries are stored together or not at all.
func Insert(ctx context.Context, tx pgx.Tx, rows []NewDelivery) error {
	if len(rows) == 0 {
		return nil
	}
	n := len(rows)
	var (
		msg      = make([]string, n)
		channel  = make([]string, n)
		provider = make([]string, n)
		status   = make([]string, n)
		to       = make([]string, n)
		from     = make([]string, n)
		replyTo  = make([]*string, n)
		rfc      = make([]*string, n)
		parts    = make([]int32, n)
		dryRun   = make([]bool, n)
		class    = make([]*string, n)
		code     = make([]*string, n)
		detail   = make([]*string, n)
	)
	for i, r := range rows {
		msg[i], channel[i], provider[i], to[i], from[i] = r.MessageID, string(r.Channel), r.Provider, r.To, r.From
		status[i] = string(providers.StatusQueued)
		replyTo[i], rfc[i] = nullable(r.ReplyTo), nullable(r.RFCMessageID)
		parts[i] = int32(max(r.Parts, 1))
		dryRun[i] = r.DryRun
		if r.Failed {
			status[i] = string(providers.StatusFailed)
			class[i], code[i], detail[i] = nullable(string(r.Failure.Class)), nullable(r.Failure.Code), nullable(r.Failure.Detail)
		}
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO deliveries (message_id, channel, provider, status, to_address, from_address, reply_to,
		                        rfc_message_id, parts, error_class, error_code, error_detail, dry_run)
		SELECT * FROM unnest($1::uuid[], $2::channel[], $3::text[], $4::delivery_status[], $5::text[], $6::text[],
		                     $7::text[], $8::text[], $9::int[], $10::error_class[], $11::text[], $12::text[], $13::bool[])`,
		msg, channel, provider, status, to, from, replyTo, rfc, parts, class, code, detail, dryRun)
	if err != nil {
		return fmt.Errorf("enqueue %d deliveries: %w", n, err)
	}
	return nil
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Claim implements Store. Rows to a recipient who opted out of the channel
// since they were enqueued (a STOP answer, an administrator) fail instead of
// going out; copies and notices to staff are not theirs to opt out of.
func (s *PGStore) Claim(ctx context.Context, channel providers.Channel, n int, lease time.Duration, worker string) ([]Job, error) {
	var jobs []Job
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			UPDATE deliveries d SET status = 'failed', error_class = 'permanent', error_code = 'opted_out',
			       error_detail = 'permanent: recipient opted out', updated_at = now()
			FROM messages m, conversations cv, recipients r
			WHERE d.channel = $1 AND d.status = 'queued' AND d.next_attempt_at <= now()
			  AND m.id = d.message_id AND m.kind IN ('campaign', 'reply')
			  AND cv.id = m.conversation_id AND r.id = cv.recipient_id
			  AND CASE WHEN d.channel = 'email' THEN r.email_opted_out_at IS NOT NULL
			           ELSE r.sms_opted_out_at IS NOT NULL END
			RETURNING coalesce(m.campaign_id::text, '')`, string(channel))
		if err != nil {
			return fmt.Errorf("skip opted-out: %w", err)
		}
		skipped, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return fmt.Errorf("skip opted-out: %w", err)
		}
		if err := RefreshCampaigns(ctx, tx, compact(skipped)); err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `
			WITH picked AS (
				SELECT d.id FROM deliveries d
				WHERE d.channel = $1 AND d.status = 'queued' AND d.next_attempt_at <= now()
				  AND NOT EXISTS (SELECT 1 FROM channel_pauses p WHERE p.channel = $1)
				ORDER BY d.next_attempt_at, d.queued_at, d.id
				FOR UPDATE OF d SKIP LOCKED
				LIMIT $2
			)
			UPDATE deliveries d
			SET status = 'sending', locked_until = now() + $3::interval, locked_by = $4,
			    attempts = d.attempts + 1, send_seq = d.send_seq + 1, updated_at = now()
			FROM picked, messages m
			WHERE d.id = picked.id AND m.id = d.message_id
			RETURNING d.id, d.message_id, m.conversation_id, coalesce(m.campaign_id::text, ''),
			          coalesce((SELECT c.recipient_id::text FROM conversations c WHERE c.id = m.conversation_id), ''),
			          d.channel, d.provider, d.to_address, d.from_address, coalesce(d.reply_to, ''),
			          coalesce(m.subject, ''), coalesce(m.body, ''), coalesce(d.rfc_message_id, ''),
			          coalesce(m.in_reply_to, ''), d.attempts, d.send_solo, coalesce(d.parts, 1), d.dry_run, d.send_seq`,
			string(channel), n, lease.String(), worker)
		if err != nil {
			return err
		}
		jobs, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Job, error) {
			var j Job
			var ch string
			err := r.Scan(&j.DeliveryID, &j.MessageID, &j.ConversationID, &j.CampaignID, &j.RecipientID,
				&ch, &j.Provider, &j.To, &j.From, &j.ReplyTo, &j.Subject, &j.Body, &j.RFCMessageID,
				&j.InReplyTo, &j.Attempts, &j.SendSolo, &j.Parts, &j.DryRun, &j.SendSeq)
			j.Channel = providers.Channel(ch)
			return j, err
		})
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("claim %s deliveries: %w", channel, err)
	}
	return jobs, nil
}

// Renew implements Store.
func (s *PGStore) Renew(ctx context.Context, ids []string, lease time.Duration, worker string) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		UPDATE deliveries SET locked_until = now() + $2::interval
		WHERE id = ANY($1::uuid[]) AND locked_by = $3 AND status = 'sending'
		RETURNING id::text`, ids, lease.String(), worker)
	if err != nil {
		return nil, fmt.Errorf("renew leases: %w", err)
	}
	kept, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("renew leases: %w", err)
	}
	return kept, nil
}

// Release implements Store. The attempt that never happened is not counted.
func (s *PGStore) Release(ctx context.Context, ids []string, worker string) error {
	if len(ids) == 0 {
		return nil
	}
	_, err := s.pool.Exec(ctx, `
		UPDATE deliveries SET status = 'queued', attempts = greatest(attempts - 1, 0),
		       locked_until = NULL, locked_by = NULL, updated_at = now()
		WHERE id = ANY($1::uuid[]) AND locked_by = $2 AND status = 'sending'`, ids, worker)
	if err != nil {
		return fmt.Errorf("release %d deliveries: %w", len(ids), err)
	}
	return nil
}

// Finish implements Store.
func (s *PGStore) Finish(ctx context.Context, channel providers.Channel, outcomes []Outcome) error {
	if len(outcomes) == 0 {
		return nil
	}
	campaigns := make([]string, 0, len(outcomes))
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var pause *Outcome
		for i := range outcomes {
			o := &outcomes[i]
			if err := finishOne(ctx, tx, o); err != nil {
				return err
			}
			if o.CampaignID != "" && !slices.Contains(campaigns, o.CampaignID) {
				campaigns = append(campaigns, o.CampaignID)
			}
			if o.Pause && pause == nil {
				pause = o
			}
		}
		if pause != nil {
			if _, err := tx.Exec(ctx, `
				INSERT INTO channel_pauses (channel, provider, reason_code) VALUES ($1, $2, $3)
				ON CONFLICT (channel) DO NOTHING`, string(channel), pause.Provider, pause.Failure.Code); err != nil {
				return fmt.Errorf("pause %s: %w", channel, err)
			}
		}
		return RefreshCampaigns(ctx, tx, campaigns)
	})
	if err != nil {
		return fmt.Errorf("finish %d deliveries: %w", len(outcomes), err)
	}
	return nil
}

func finishOne(ctx context.Context, tx pgx.Tx, o *Outcome) error {
	var err error
	switch o.Status {
	case providers.StatusSent:
		// A lease that expired meanwhile made the row unknown; the provider's
		// answer is still the truth. A report that matched by delivery ID may
		// already have moved the row further: then only the IDs are filled in.
		_, err = tx.Exec(ctx, `
			UPDATE deliveries SET
			       status = CASE WHEN status IN ('sending', 'unknown') THEN 'sent' ELSE status END,
			       provider = $2, provider_message_id = $3,
			       parts = coalesce(nullif($4, 0), parts), simulated = $5,
			       billed_parts = CASE WHEN $5 THEN 0 ELSE coalesce(nullif($4, 0), parts) END,
			       error_class = CASE WHEN status IN ('sending', 'unknown') THEN NULL ELSE error_class END,
			       error_code = CASE WHEN status IN ('sending', 'unknown') THEN NULL ELSE error_code END,
			       error_detail = CASE WHEN status IN ('sending', 'unknown') THEN NULL ELSE error_detail END,
			       sent_at = coalesce(sent_at, now()), locked_until = NULL, locked_by = NULL, updated_at = now()
			WHERE id = $1 AND (status IN ('sending', 'unknown')
			                   OR (status IN ('delivered', 'failed') AND provider_message_id IS NULL))`,
			o.DeliveryID, o.Provider, o.ProviderMessageID, o.Parts, o.Simulated)
	case providers.StatusQueued:
		_, err = tx.Exec(ctx, `
			UPDATE deliveries SET status = 'queued', next_attempt_at = $2, send_solo = send_solo OR $3,
			       error_class = $4, error_code = $5, error_detail = $6,
			       locked_until = NULL, locked_by = NULL, updated_at = now()
			WHERE id = $1 AND status = 'sending'`,
			o.DeliveryID, o.NextAttempt, o.SendSolo, nullable(string(o.Failure.Class)), nullable(o.Failure.Code), nullable(o.Failure.Detail))
	case providers.StatusFailed, providers.StatusUnknown:
		_, err = tx.Exec(ctx, `
			UPDATE deliveries SET status = $2::delivery_status, provider = $3,
			       error_class = $4, error_code = $5, error_detail = $6,
			       locked_until = NULL, locked_by = NULL, updated_at = now()
			WHERE id = $1 AND status = 'sending'`,
			o.DeliveryID, string(o.Status), o.Provider, nullable(string(o.Failure.Class)), nullable(o.Failure.Code), nullable(o.Failure.Detail))
	default:
		return fmt.Errorf("delivery %s: unexpected outcome %q", o.DeliveryID, o.Status)
	}
	if err != nil {
		return fmt.Errorf("record delivery %s: %w", o.DeliveryID, err)
	}
	return nil
}

// RefreshCampaigns recomputes the status of the given campaigns from their
// deliveries: running while anything is queued or being sent, then done, or
// done_with_errors when a delivery failed, is unknown or a recipient had no
// usable channel. finished_at is set the first time a campaign stops running.
func RefreshCampaigns(ctx context.Context, tx pgx.Tx, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	// The e-mail and SMS workers finish deliveries of one campaign at the same
	// time. Without this lock each transaction would count the other's rows as
	// still sending and both would leave the campaign running forever. Under
	// READ COMMITTED the next statement takes a fresh snapshot, so whoever waits
	// here sees what the other committed. Locks are taken in ID order.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM campaigns WHERE id = ANY($1::uuid[]) ORDER BY id FOR UPDATE`, ids); err != nil {
		return fmt.Errorf("lock campaigns: %w", err)
	}
	_, err := tx.Exec(ctx, `
		WITH s AS (
			SELECT m.campaign_id AS id,
			       CASE WHEN bool_or(d.status IN ('queued', 'sending')) THEN 'running'
			            WHEN bool_or(d.id IS NULL OR d.status IN ('failed', 'unknown')) THEN 'done_with_errors'
			            ELSE 'done' END::campaign_status AS status
			FROM messages m LEFT JOIN deliveries d ON d.message_id = m.id
			WHERE m.campaign_id = ANY($1::uuid[])
			GROUP BY m.campaign_id
		)
		UPDATE campaigns c
		SET status = s.status,
		    finished_at = CASE WHEN s.status = 'running' THEN c.finished_at ELSE coalesce(c.finished_at, now()) END
		FROM s WHERE c.id = s.id AND (c.status <> s.status OR (s.status <> 'running' AND c.finished_at IS NULL))`, ids)
	if err != nil {
		return fmt.Errorf("refresh campaign status: %w", err)
	}
	return nil
}

// ExpireLeases implements Store.
func (s *PGStore) ExpireLeases(ctx context.Context) (int, error) {
	var n int
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			UPDATE deliveries d SET status = 'unknown', locked_until = NULL, locked_by = NULL,
			       error_class = 'unknown', error_code = 'interrupted',
			       error_detail = 'unclassified: interrupted while sending (API restart)', updated_at = now()
			FROM messages m
			WHERE d.status = 'sending' AND d.locked_until < now() AND m.id = d.message_id
			RETURNING coalesce(m.campaign_id::text, '')`)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		n = len(ids)
		return RefreshCampaigns(ctx, tx, compact(ids))
	})
	if err != nil {
		return 0, fmt.Errorf("expire leases: %w", err)
	}
	return n, nil
}

func compact(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// ApplyStatus implements Store.
func (s *PGStore) ApplyStatus(ctx context.Context, ev providers.StatusEvent) (bool, error) {
	if !ev.Status.Known() {
		return false, fmt.Errorf("apply status: unknown status %q", ev.Status)
	}
	matched := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var (
			id, campaign string
			status       providers.DeliveryStatus
			simulated    bool
			seq          int
		)
		var row pgx.Row
		const cols = `SELECT d.id, d.status, d.simulated, coalesce(m.campaign_id::text, ''), d.send_seq
			FROM deliveries d JOIN messages m ON m.id = d.message_id `
		switch {
		case ev.DeliveryID != "" && isUUID(ev.DeliveryID):
			row = tx.QueryRow(ctx, cols+`WHERE d.id = $1 FOR UPDATE OF d`, ev.DeliveryID)
		case ev.ProviderMessageID == "":
			return nil
		case ev.Channel == providers.ChannelSMS:
			row = tx.QueryRow(ctx, cols+`WHERE d.provider = $1 AND d.provider_message_id = $2 AND d.to_address = $3 FOR UPDATE OF d`,
				ev.Provider, ev.ProviderMessageID, ev.To)
		default:
			row = tx.QueryRow(ctx, cols+`WHERE d.provider = $1 AND d.provider_message_id = $2
				ORDER BY d.updated_at DESC LIMIT 1 FOR UPDATE OF d`, ev.Provider, ev.ProviderMessageID)
		}
		var st string
		err := row.Scan(&id, &st, &simulated, &campaign, &seq)
		if errors.Is(err, pgx.ErrNoRows) && ev.Channel == providers.ChannelSMS && ev.DeliveryID == "" {
			if id, err = adoptSMS(ctx, tx, ev); err == nil && id != "" {
				err = tx.QueryRow(ctx, cols+`WHERE d.id = $1`, id).Scan(&id, &st, &simulated, &campaign, &seq)
			} else if err == nil {
				return nil
			}
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
		matched = true
		if ev.SendSeq > 0 && ev.SendSeq != seq {
			return nil // about an earlier send; the row was sent again since
		}
		status = providers.DeliveryStatus(st)
		if status == ev.Status || !status.CanMoveTo(ev.Status) || status == providers.StatusQueued {
			return nil // repeated, stale or about a row that is being re-sent
		}
		at := ev.At
		if at.IsZero() {
			at = time.Now()
		}
		var class, code, detail *string
		if ev.Status == providers.StatusFailed {
			c := string(providers.ClassPermanent)
			class, code, detail = &c, nullable(ev.ErrorCode), nullable(ev.Detail)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE deliveries SET status = $2::delivery_status,
			       delivered_at = CASE WHEN $2 = 'delivered' THEN $3 ELSE delivered_at END,
			       sent_at = coalesce(sent_at, $3),
			       error_class = CASE WHEN $2 = 'failed' THEN $4::error_class ELSE NULL END,
			       error_code = CASE WHEN $2 = 'failed' THEN $5 ELSE NULL END,
			       error_detail = CASE WHEN $2 = 'failed' THEN $6 ELSE NULL END,
			       locked_until = NULL, locked_by = NULL, updated_at = now()
			WHERE id = $1`, id, string(ev.Status), at, class, code, detail); err != nil {
			return err
		}
		if campaign != "" {
			return RefreshCampaigns(ctx, tx, []string{campaign})
		}
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("apply %s status: %w", ev.Provider, err)
	}
	return matched, nil
}

// adoptWindow is how far the send time in a report may be from ours. The
// gateway sends a buffered SMS 10 to 30 seconds late.
const adoptWindow = 30 * time.Minute

// adoptSMS finds the SMS a report is about when we do not know its ID, by number,
// sender and send time. Two kinds of rows have no final ID: a request the gateway
// buffered (SMSPlanet answers with a temporary "B-..." ID and does not say which
// one the report carries; it may have been settled by asking the gateway) and one
// whose answer never reached us (unknown). The row takes over the reported ID.
//
// A wrong match would mark somebody's SMS failed and invite a second one, so it
// returns "" unless exactly one row fits, and also while an SMS to the number is
// being sent (its ID is not recorded yet) or was sent again within a day (the
// report may be about the earlier send, whose ID is gone). Such a report is tried
// again later, and the reconciler settles the row in any case.
func adoptSMS(ctx context.Context, tx pgx.Tx, ev providers.StatusEvent) (string, error) {
	if ev.SentAt.IsZero() || strings.HasPrefix(ev.ProviderMessageID, "B-") {
		return "", nil
	}
	rows, err := tx.Query(ctx, `
		SELECT d.id::text FROM deliveries d
		WHERE d.channel = 'sms' AND d.provider = $1 AND d.to_address = $2 AND ($3 = '' OR d.from_address = $3)
		  AND (d.provider_message_id LIKE 'B-%' OR (d.status = 'unknown' AND d.provider_message_id IS NULL))
		  AND coalesce(d.sent_at, d.updated_at) BETWEEN $4::timestamptz - $5::interval AND $4::timestamptz + $5::interval
		  AND NOT EXISTS (SELECT 1 FROM deliveries o WHERE o.channel = 'sms' AND o.to_address = $2
		                  AND (o.status = 'sending' OR (o.send_seq > 1 AND o.updated_at > now() - interval '1 day')))
		LIMIT 2 FOR UPDATE OF d`, ev.Provider, ev.To, ev.From, ev.SentAt, adoptWindow.String())
	if err != nil {
		return "", fmt.Errorf("find sms by number: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", fmt.Errorf("find sms by number: %w", err)
	}
	if len(ids) != 1 {
		return "", nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE deliveries SET provider_message_id = $2, billed_parts = coalesce(billed_parts, parts) WHERE id = $1`, ids[0], ev.ProviderMessageID); err != nil {
		return "", fmt.Errorf("record final sms id: %w", err)
	}
	return ids[0], nil
}

// Unreported implements Store.
func (s *PGStore) Unreported(ctx context.Context, provider string, after, maxAge time.Duration, n int) ([]Unreported, error) {
	rows, err := s.pool.Query(ctx, `
		WITH picked AS (
			SELECT provider_message_id, min(report_checked_at) AS checked, min(sent_at) AS sent FROM deliveries
			WHERE channel = 'sms' AND provider = $1 AND status = 'sent' AND NOT simulated
			  AND provider_message_id IS NOT NULL
			  AND sent_at BETWEEN now() - $3::interval AND now() - $2::interval
			GROUP BY provider_message_id ORDER BY checked NULLS FIRST, sent LIMIT $4
		)
		SELECT d.id::text, d.provider_message_id, d.to_address, d.status = 'sent'
		FROM deliveries d JOIN picked p USING (provider_message_id)
		WHERE d.channel = 'sms' AND d.provider = $1
		ORDER BY p.checked NULLS FIRST, p.sent, d.provider_message_id, d.id`, provider, after.String(), maxAge.String(), n)
	if err != nil {
		return nil, fmt.Errorf("list unreported sms: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Unreported])
	if err != nil {
		return nil, fmt.Errorf("list unreported sms: %w", err)
	}
	return out, nil
}

// MarkChecked implements Store.
func (s *PGStore) MarkChecked(ctx context.Context, ids []string) error {
	if _, err := s.pool.Exec(ctx, `UPDATE deliveries SET report_checked_at = now() WHERE id = ANY($1::uuid[])`, ids); err != nil {
		return fmt.Errorf("mark sms checked: %w", err)
	}
	return nil
}

// Pauses implements Store.
func (s *PGStore) Pauses(ctx context.Context) ([]Pause, error) {
	rows, err := s.pool.Query(ctx, `SELECT channel, provider, reason_code, paused_at FROM channel_pauses ORDER BY channel`)
	if err != nil {
		return nil, fmt.Errorf("list channel pauses: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Pause, error) {
		var p Pause
		var ch string
		err := r.Scan(&ch, &p.Provider, &p.ReasonCode, &p.PausedAt)
		p.Channel = providers.Channel(ch)
		return p, err
	})
}

// Resume implements Store. The rows that waited are due at once.
func (s *PGStore) Resume(ctx context.Context, channel providers.Channel) (bool, error) {
	var resumed bool
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM channel_pauses WHERE channel = $1`, string(channel))
		if err != nil {
			return err
		}
		resumed = tag.RowsAffected() > 0
		_, err = tx.Exec(ctx, `UPDATE deliveries SET next_attempt_at = now() WHERE channel = $1 AND status = 'queued'`, string(channel))
		return err
	})
	if err != nil {
		return false, fmt.Errorf("resume %s: %w", channel, err)
	}
	return resumed, nil
}

// Discard implements Store.
func (s *PGStore) Discard(ctx context.Context, channel providers.Channel) (bool, int, error) {
	var (
		paused bool
		failed int
	)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM channel_pauses WHERE channel = $1`, string(channel))
		if err != nil {
			return err
		}
		if paused = tag.RowsAffected() > 0; !paused {
			return nil
		}
		rows, err := tx.Query(ctx, `
			UPDATE deliveries d SET status = 'failed', error_class = 'permanent', error_code = 'discarded',
			       error_detail = 'permanent: discarded by an administrator', updated_at = now()
			FROM messages m
			WHERE d.channel = $1 AND d.status = 'queued' AND m.id = d.message_id
			RETURNING coalesce(m.campaign_id::text, '')`, string(channel))
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		failed = len(ids)
		return RefreshCampaigns(ctx, tx, compact(ids))
	})
	if err != nil {
		return false, 0, fmt.Errorf("discard %s: %w", channel, err)
	}
	return paused, failed, nil
}

func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		switch {
		case i == 8 || i == 13 || i == 18 || i == 23:
			if c != '-' {
				return false
			}
		case (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F'):
		default:
			return false
		}
	}
	return true
}
