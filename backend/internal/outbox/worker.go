package outbox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	netmail "net/mail"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
)

// Config tunes the workers. Zero values take the defaults.
type Config struct {
	EmailWorkers int           // parallel e-mail workers (default 4)
	SMSWorkers   int           // parallel SMS workers (default 1)
	EmailClaim   int           // rows one e-mail worker takes at a time (default 10)
	SMSClaim     int           // rows one SMS worker takes at a time (default 500)
	Lease        time.Duration // how long a claimed row may stay sending (default 2 min)
	Poll         time.Duration // how often an idle worker looks for work (default 2 s)
	SendTimeout  time.Duration // one provider call (default 45 s)
	MaxAttempts  int           // transient failures before giving up (default 5)
	BaseBackoff  time.Duration // first retry delay, doubled each time (default 30 s)
	MaxBackoff   time.Duration // longest retry delay (default 30 min)
	// EmailPerMinute and SMSPerMinute cap provider requests; 0 means no cap.
	EmailPerMinute int
	SMSPerMinute   int
}

func (c Config) withDefaults() Config {
	def := func(v *int, d int) {
		if *v <= 0 {
			*v = d
		}
	}
	defDur := func(v *time.Duration, d time.Duration) {
		if *v <= 0 {
			*v = d
		}
	}
	def(&c.EmailWorkers, 4)
	def(&c.SMSWorkers, 1)
	def(&c.EmailClaim, 10)
	def(&c.SMSClaim, 500)
	def(&c.MaxAttempts, 5)
	defDur(&c.Lease, 2*time.Minute)
	defDur(&c.Poll, 2*time.Second)
	defDur(&c.SendTimeout, 45*time.Second)
	defDur(&c.BaseBackoff, 30*time.Second)
	defDur(&c.MaxBackoff, 30*time.Minute)
	return c
}

// Worker drains the queue.
type Worker struct {
	store   Store
	senders Senders
	cfg     Config
	logger  *slog.Logger
	id      string
	now     func() time.Time

	kick   chan struct{}
	busy   atomic.Int64
	limits map[providers.Channel]*limiter
}

// New returns a worker; Run starts it.
func New(store Store, senders Senders, cfg Config, logger *slog.Logger) *Worker {
	if logger == nil {
		logger = slog.Default()
	}
	cfg = cfg.withDefaults()
	var b [4]byte
	_, _ = rand.Read(b[:])
	return &Worker{
		store: store, senders: senders, cfg: cfg, logger: logger,
		id:   "w-" + hex.EncodeToString(b[:]),
		now:  time.Now,
		kick: make(chan struct{}, 1),
		limits: map[providers.Channel]*limiter{
			providers.ChannelEmail: newLimiter(cfg.EmailPerMinute),
			providers.ChannelSMS:   newLimiter(cfg.SMSPerMinute),
		},
	}
}

// Kick wakes idle workers: something was just enqueued.
func (w *Worker) Kick() {
	select {
	case w.kick <- struct{}{}:
	default:
	}
}

// Busy reports how many claimed jobs this process is sending right now.
func (w *Worker) Busy() int { return int(w.busy.Load()) }

// Run works until ctx is cancelled, then lets jobs already handed to a provider
// finish and record their outcome before it returns.
func (w *Worker) Run(ctx context.Context) {
	if n, err := w.store.ExpireLeases(ctx); err != nil {
		w.logger.Error("outbox: expire leases", "err", err)
	} else if n > 0 {
		w.logger.Warn("outbox: deliveries cut off by a stopped process are now unknown", "deliveries", n)
	}
	// Every worker gets its own wake-up channel, fed from Kick.
	var wg sync.WaitGroup
	var wakers []chan struct{}
	start := func(ch providers.Channel, n int) {
		for i := 0; i < n; i++ {
			wake := make(chan struct{}, 1)
			wakers = append(wakers, wake)
			wg.Add(1)
			go func() {
				defer wg.Done()
				w.loop(ctx, ch, wake)
			}()
		}
	}
	start(providers.ChannelEmail, w.cfg.EmailWorkers)
	start(providers.ChannelSMS, w.cfg.SMSWorkers)

	reaper := time.NewTicker(w.cfg.Lease / 2)
	defer reaper.Stop()
	for {
		select {
		case <-ctx.Done():
			wg.Wait()
			return
		case <-w.kick:
			for _, wake := range wakers {
				select {
				case wake <- struct{}{}:
				default:
				}
			}
		case <-reaper.C:
			if n, err := w.store.ExpireLeases(ctx); err != nil {
				w.logger.Error("outbox: expire leases", "err", err)
			} else if n > 0 {
				w.logger.Warn("outbox: leases expired", "deliveries", n)
			}
		}
	}
}

func (w *Worker) loop(ctx context.Context, ch providers.Channel, wake <-chan struct{}) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-timer.C:
		}
		for ctx.Err() == nil {
			n, err := w.Once(ctx, ch)
			if err != nil {
				w.logger.Error("outbox: work", "channel", ch, "err", err)
				break
			}
			if n == 0 {
				break
			}
		}
		timer.Reset(w.cfg.Poll)
	}
}

// Once claims one round of jobs for ch, sends them and records the outcomes.
// It returns how many jobs it handled.
func (w *Worker) Once(ctx context.Context, ch providers.Channel) (int, error) {
	claim := w.cfg.EmailClaim
	if ch == providers.ChannelSMS {
		claim = w.cfg.SMSClaim
	}
	jobs, err := w.store.Claim(ctx, ch, claim, w.cfg.Lease, w.id)
	if err != nil || len(jobs) == 0 {
		return 0, err
	}
	w.busy.Add(int64(len(jobs)))
	defer w.busy.Add(-int64(len(jobs)))
	// Claimed rows are sent and recorded even when the server is stopping: a
	// cancelled send would leave them unknown for a person to sort out.
	work := context.WithoutCancel(ctx)
	if ch == providers.ChannelSMS {
		return len(jobs), w.sendSMS(work, jobs)
	}
	return len(jobs), w.sendEmail(work, jobs)
}

func (w *Worker) sendEmail(ctx context.Context, jobs []Job) error {
	live := w.senders.Email()
	outcomes := make([]Outcome, 0, len(jobs))
	for i, j := range jobs {
		if live == nil {
			outcomes = append(outcomes, w.failure(j, providers.Classified(providers.ClassConfig, "no_provider",
				fmt.Errorf("no e-mail provider configured")), "", false))
			continue
		}
		sender := live
		if j.DryRun {
			sender = providers.WrapDryRunEmail(live, w.logger)
		}
		msg, err := emailMessage(j)
		if err != nil {
			outcomes = append(outcomes, w.failure(j, err, sender.Name(), false))
			continue
		}
		if err := w.limits[providers.ChannelEmail].wait(ctx); err != nil {
			return w.stop(ctx, jobs[i:], providers.ChannelEmail, outcomes, err)
		}
		// Rows wait their turn in this round; keep every remaining one leased so
		// the reaper does not call them unknown before they were even tried.
		if ok, err := w.renew(ctx, jobs[i:], j.DeliveryID); err != nil {
			return w.stop(ctx, jobs[i:], providers.ChannelEmail, outcomes, err)
		} else if !ok {
			continue // the lease was lost: someone else owns the row now
		}
		sendCtx, cancel := context.WithTimeout(ctx, w.cfg.SendTimeout)
		res, err := sender.Send(sendCtx, msg)
		cancel()
		if err != nil {
			o := w.failure(j, err, sender.Name(), false)
			w.logger.Warn("outbox: e-mail not sent", "delivery_id", j.DeliveryID, "recipient_id", j.RecipientID,
				"class", o.Failure.Class, "code", o.Failure.Code, "next", o.Status)
			outcomes = append(outcomes, o)
			continue
		}
		outcomes = append(outcomes, Outcome{
			DeliveryID: j.DeliveryID, CampaignID: j.CampaignID, Provider: sender.Name(),
			Status: providers.StatusSent, ProviderMessageID: res.ProviderMessageID, Parts: 1, Simulated: res.Simulated,
		})
	}
	return w.store.Finish(ctx, providers.ChannelEmail, outcomes)
}

// renew extends the lease of the rows still waiting in this round and reports
// whether next, the one about to be sent, is still ours.
func (w *Worker) renew(ctx context.Context, waiting []Job, next string) (bool, error) {
	ids := make([]string, len(waiting))
	for i, j := range waiting {
		ids[i] = j.DeliveryID
	}
	kept, err := w.store.Renew(ctx, ids, w.cfg.Lease, w.id)
	if err != nil {
		return false, err
	}
	return slices.Contains(kept, next), nil
}

// stop ends a round early: what was sent is recorded, what was not goes back
// to the queue, and err is returned.
func (w *Worker) stop(ctx context.Context, unsent []Job, ch providers.Channel, done []Outcome, err error) error {
	ids := make([]string, len(unsent))
	for i, j := range unsent {
		ids[i] = j.DeliveryID
	}
	return errors.Join(err, w.store.Finish(ctx, ch, done), w.store.Release(ctx, ids, w.id))
}

// emailMessage builds the provider message; addresses were validated when the
// row was enqueued, so a parse error here is permanent.
func emailMessage(j Job) (providers.Message, error) {
	msg := providers.Message{
		RecipientID: j.RecipientID, DeliveryID: j.DeliveryID, SendSeq: j.SendSeq,
		To: j.To, Subject: j.Subject, Body: j.Body,
		MessageID: j.RFCMessageID, InReplyTo: j.InReplyTo,
	}
	if j.InReplyTo != "" {
		msg.References = []string{j.InReplyTo}
	}
	if j.From != "" {
		a, err := netmail.ParseAddress(j.From)
		if err != nil {
			return msg, providers.PermanentError(fmt.Errorf("sender address: %w", providers.ErrSenderNotVerified))
		}
		msg.From = providers.Address{Email: a.Address, Name: a.Name}
	}
	if j.ReplyTo != "" {
		a, err := netmail.ParseAddress(j.ReplyTo)
		if err == nil {
			msg.ReplyTo = providers.Address{Email: a.Address, Name: a.Name}
		}
	}
	return msg, nil
}

func (w *Worker) sendSMS(ctx context.Context, jobs []Job) error {
	live := w.senders.SMS()
	if live == nil {
		outcomes := make([]Outcome, len(jobs))
		for i, j := range jobs {
			outcomes[i] = w.failure(j, providers.Classified(providers.ClassConfig, "no_provider",
				fmt.Errorf("no sms provider configured")), "", false)
		}
		return w.store.Finish(ctx, providers.ChannelSMS, outcomes)
	}
	chunks := Chunks(jobs, live.MaxBatch())
	for n, chunk := range chunks {
		var waiting []Job
		for _, c := range chunks[n:] {
			waiting = append(waiting, c...)
		}
		if err := w.limits[providers.ChannelSMS].wait(ctx); err != nil {
			return w.stop(ctx, waiting, providers.ChannelSMS, nil, err)
		}
		ids := make([]string, len(waiting))
		for i, j := range waiting {
			ids[i] = j.DeliveryID
		}
		kept, err := w.store.Renew(ctx, ids, w.cfg.Lease, w.id)
		if err != nil {
			return w.stop(ctx, waiting, providers.ChannelSMS, nil, err)
		}
		claimed := len(chunk)
		chunk = slices.DeleteFunc(slices.Clone(chunk), func(j Job) bool { return !slices.Contains(kept, j.DeliveryID) })
		if len(chunk) == 0 {
			continue
		}
		sender := live
		if chunk[0].DryRun {
			parts := chunk[0].Parts
			sender = providers.WrapDryRunSMS(live, func(string) int { return parts }, w.logger)
		}
		b := providers.SMSBatch{From: chunk[0].From, Body: chunk[0].Body}
		for _, j := range chunk {
			b.To = append(b.To, j.To)
			b.DeliveryIDs = append(b.DeliveryIDs, j.DeliveryID)
		}
		sendCtx, cancel := context.WithTimeout(ctx, w.cfg.SendTimeout)
		res, err := sender.SendSMS(sendCtx, b)
		cancel()
		outcomes := make([]Outcome, len(chunk))
		for i, j := range chunk {
			if err != nil {
				outcomes[i] = w.failure(j, err, sender.Name(), len(chunk) > 1)
				continue
			}
			outcomes[i] = Outcome{
				DeliveryID: j.DeliveryID, CampaignID: j.CampaignID, Provider: sender.Name(),
				Status: providers.StatusSent, ProviderMessageID: res.ProviderMessageID,
				Parts: res.Parts, Simulated: res.Simulated,
			}
		}
		if err != nil {
			w.logger.Warn("outbox: sms batch not sent", "numbers", len(chunk),
				"class", outcomes[0].Failure.Class, "code", outcomes[0].Failure.Code, "next", outcomes[0].Status)
		}
		if ferr := w.store.Finish(ctx, providers.ChannelSMS, outcomes); ferr != nil {
			// This chunk went out and stays sending (its lease turns it unknown);
			// the later ones never did and go back to the queue.
			return w.stop(ctx, waiting[claimed:], providers.ChannelSMS, nil, ferr)
		}
	}
	return nil
}

// failure decides what happens after a failed send. inBatch is true for an
// SMS that went out together with other numbers.
func (w *Worker) failure(j Job, err error, provider string, inBatch bool) Outcome {
	f := providers.Classify(err)
	o := Outcome{DeliveryID: j.DeliveryID, CampaignID: j.CampaignID, Provider: provider, Failure: f}
	now := w.now()
	switch f.Class {
	case providers.ClassTransient:
		if j.Attempts >= w.cfg.MaxAttempts {
			o.Status = providers.StatusFailed
			return o
		}
		o.Status = providers.StatusQueued
		o.NextAttempt = now.Add(max(w.backoff(j.Attempts), f.RetryAfter))
	case providers.ClassPermanent:
		if inBatch {
			// One bad number may sink a whole request: send each on its own so
			// the others still go out (rule 5).
			o.Status, o.SendSolo, o.NextAttempt = providers.StatusQueued, true, now
			return o
		}
		o.Status = providers.StatusFailed
	case providers.ClassConfig:
		// Everything else would fail the same way: stop the channel and keep
		// the row queued for when an administrator fixes the settings.
		o.Status, o.Pause = providers.StatusQueued, true
		o.NextAttempt = now.Add(w.cfg.BaseBackoff)
	default:
		o.Status = providers.StatusUnknown
	}
	return o
}

func (w *Worker) backoff(attempts int) time.Duration {
	d := w.cfg.BaseBackoff
	for i := 1; i < attempts && d < w.cfg.MaxBackoff; i++ {
		d *= 2
	}
	return min(d, w.cfg.MaxBackoff)
}

// Chunks groups SMS jobs that may share one request: the same sender and a
// byte-identical body, the same DRY_RUN pin, no number twice (a gateway silently drops repeats, which
// would leave one delivery without a report), and at most size numbers. A job
// marked SendSolo goes alone.
func Chunks(jobs []Job, size int) [][]Job {
	size = max(size, 1)
	type key struct {
		from, body string
		dryRun     bool
	}
	var out [][]Job
	open := map[key][]int{} // indexes into out of chunks still accepting jobs
	for _, j := range jobs {
		if j.SendSolo || size == 1 {
			out = append(out, []Job{j})
			continue
		}
		k := key{j.From, j.Body, j.DryRun}
		placed := false
		for _, idx := range open[k] {
			c := out[idx]
			if len(c) >= size || hasNumber(c, j.To) {
				continue
			}
			out[idx] = append(c, j)
			placed = true
			break
		}
		if !placed {
			out = append(out, []Job{j})
			open[k] = append(open[k], len(out)-1)
		}
	}
	return out
}

func hasNumber(c []Job, to string) bool {
	for _, j := range c {
		if j.To == to {
			return true
		}
	}
	return false
}

// limiter spaces provider requests evenly to at most perMinute.
type limiter struct {
	mu    sync.Mutex
	gap   time.Duration
	next  time.Time
	sleep func(context.Context, time.Duration) error
}

func newLimiter(perMinute int) *limiter {
	l := &limiter{sleep: sleepCtx}
	if perMinute > 0 {
		l.gap = time.Minute / time.Duration(perMinute)
	}
	return l
}

func (l *limiter) wait(ctx context.Context) error {
	if l.gap == 0 {
		return nil
	}
	l.mu.Lock()
	now := time.Now()
	at := l.next
	if at.Before(now) {
		at = now
	}
	l.next = at.Add(l.gap)
	l.mu.Unlock()
	return l.sleep(ctx, time.Until(at))
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
