package sms

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"github.com/Marc3usz/DoYouSend/backend/internal/messaging"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers/sms/smsplanet"
)

// PlanetConfig configures the SMSPlanet adapter.
type PlanetConfig struct {
	// BaseURL is the API address; empty means production. Locally the
	// smsplanet-mock container (docker-compose.yml).
	BaseURL string
	Token   string
	// MaxBatch is how many numbers one request carries (1..MaxRecipientsPerRequest);
	// 1 sends every number on its own.
	MaxBatch int
	// TestMode makes the gateway validate requests without sending (test=1).
	TestMode bool
	// Transactional uses the transactional channel, when the account has it.
	Transactional bool
}

// Planet sends SMS through SMSPlanet. It implements providers.SMSSender.
type Planet struct {
	client   *smsplanet.Client
	cfg      PlanetConfig
	maxBatch int
	logger   *slog.Logger
}

// NewPlanet returns the adapter; it fails on a missing token or a bad URL.
func NewPlanet(cfg PlanetConfig, logger *slog.Logger) (*Planet, error) {
	if logger == nil {
		logger = slog.Default()
	}
	c, err := smsplanet.New(smsplanet.Config{BaseURL: cfg.BaseURL, Token: cfg.Token})
	if err != nil {
		return nil, err
	}
	n := cfg.MaxBatch
	if n <= 0 {
		n = 100
	}
	n = min(n, smsplanet.MaxRecipientsPerRequest)
	return &Planet{client: c, cfg: cfg, maxBatch: n, logger: logger}, nil
}

// Client exposes the API client for account calls (balance, numbers, webhooks).
func (p *Planet) Client() *smsplanet.Client { return p.client }

// Name implements providers.SMSSender.
func (p *Planet) Name() string { return "smsplanet" }

// MaxBatch implements providers.SMSSender.
func (p *Planet) MaxBatch() int { return p.maxBatch }

// SendSMS implements providers.SMSSender.
func (p *Planet) SendSMS(ctx context.Context, b providers.SMSBatch) (providers.SMSResult, error) {
	id, err := p.client.Send(ctx, smsplanet.SendRequest{
		From: b.From, Text: b.Body, To: b.To,
		Test: p.cfg.TestMode, Transactional: p.cfg.Transactional,
	})
	if err != nil {
		p.logger.Warn("smsplanet send failed", "numbers", len(b.To), "err", err)
		return providers.SMSResult{}, PlanetError(err)
	}
	p.logger.Info("sms sent via smsplanet", "provider_message_id", string(id), "numbers", len(b.To), "buffered", id.IsBuffered())
	return providers.SMSResult{
		ProviderMessageID: string(id),
		Parts:             messaging.MeasureSMS(b.Body).Parts,
		Simulated:         p.cfg.TestMode,
	}, nil
}

// SMSReports implements providers.SMSReporter through getMessageInfo, which the
// gateway allows once every 3 minutes.
func (p *Planet) SMSReports(ctx context.Context, ids []string) ([]providers.SMSReport, error) {
	mids := make([]smsplanet.MessageID, len(ids))
	for i, id := range ids {
		mids[i] = smsplanet.MessageID(id)
	}
	rows, err := p.client.MessageInfo(ctx, mids)
	if err != nil {
		var e *smsplanet.Error
		if errors.As(err, &e) && (e.Reason == smsplanet.ReasonAmbiguousInfo || e.Reason == smsplanet.ReasonBadResponse) {
			// Text without a table says nothing about any ID; one of them may be why.
			return nil, fmt.Errorf("%w: %w", providers.ErrAmbiguousReports, err)
		}
		return nil, PlanetError(err)
	}
	out := make([]providers.SMSReport, len(rows))
	for i, r := range rows {
		out[i] = providers.SMSReport{ProviderMessageID: string(r.MessageID), To: r.To, At: r.DeliveredAt}
		switch {
		case r.Delivered:
			out[i].Status = providers.StatusDelivered
		case r.Reason != "":
			// The reason is free text and may hold a number: only a code is kept.
			out[i].Status, out[i].Detail, out[i].ErrorCode = providers.StatusFailed, "delivery failed", "smsplanet_undelivered"
			if n, err := strconv.Atoi(r.Reason); err == nil {
				out[i].ErrorCode = "smsplanet_dlr_" + strconv.Itoa(n)
			}
		}
	}
	return out, nil
}

// GetProfile reports the account balance for the admin panel.
func (p *Planet) GetProfile(ctx context.Context) (Profile, error) {
	bal, err := p.client.Balance(ctx)
	if err != nil {
		return Profile{}, PlanetError(err)
	}
	return Profile{Points: bal, Name: "SMSPlanet", UserType: "2WAY"}, nil
}

// PlanetError maps a client error onto the outbox classes. The code names the
// reason (smsplanet_funds, smsplanet_credentials, ...), never the gateway's text.
func PlanetError(err error) error {
	var e *smsplanet.Error
	if !errors.As(err, &e) {
		return providers.UncertainError(err)
	}
	class := providers.ClassUnknown
	switch e.Class {
	case smsplanet.ClassTransient:
		class = providers.ClassTransient
	case smsplanet.ClassPermanent:
		class = providers.ClassPermanent
	case smsplanet.ClassConfig:
		class = providers.ClassConfig
	}
	code := "smsplanet_" + e.Reason
	if e.Code != 0 && e.Reason == smsplanet.ReasonBadRequest {
		code += "_" + strconv.Itoa(e.Code)
	}
	ce := &providers.ClassifiedError{Class: class, Code: code, RetryAfter: e.RetryAfter, Err: err}
	if e.Reason == smsplanet.ReasonCredentials {
		ce.Err = fmt.Errorf("%w: %w", providers.ErrCredentialsRejected, err)
	}
	return ce
}

// PlanetStatus turns a delivery notification into a status event.
func PlanetStatus(n smsplanet.Notification) providers.StatusEvent {
	from := n.From
	if from != "" && strings.Trim(from, "+0123456789 ") == "" {
		from = smsplanet.NormalizeMSISDN(from) // a 2WAY number, E.164 as on the row
	}
	ev := providers.StatusEvent{
		Provider: "smsplanet", Channel: providers.ChannelSMS,
		ProviderMessageID: string(n.MessageID), To: n.To,
		Status: providers.StatusDelivered, At: n.DeliveredAt,
		From: from, SentAt: n.SentAt,
	}
	if ev.At.IsZero() {
		ev.At = n.SentAt
	}
	if !n.Delivered {
		ev.Status = providers.StatusFailed
		ev.ErrorCode = "smsplanet_dlr_" + strconv.Itoa(n.ErrorCode)
		ev.Detail = "delivery failed"
	}
	return ev
}
