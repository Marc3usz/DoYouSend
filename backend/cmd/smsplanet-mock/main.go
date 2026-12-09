// Command smsplanet-mock runs a local stand-in for the SMSPlanet API (the SMS
// counterpart of Mailpit): it accepts sends, shows them at http://localhost:8026,
// posts signed delivery notifications and forwards simulated replies.
// Nothing leaves the machine. See internal/providers/sms/smsplanet/mock.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Marc3usz/DoYouSend/backend/internal/providers/sms/smsplanet/mock"
)

func env(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func list(s string) []string {
	var out []string
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("smsplanet-mock stopped", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	delay, err := time.ParseDuration(env("SMSPLANET_MOCK_DLR_DELAY", "3s"))
	if err != nil {
		return errors.New("SMSPLANET_MOCK_DLR_DELAY: use a Go duration such as 3s")
	}
	balance, err := strconv.ParseFloat(env("SMSPLANET_MOCK_BALANCE", "1000"), 64)
	if err != nil {
		return errors.New("SMSPLANET_MOCK_BALANCE: not a number")
	}
	m := mock.New(mock.Config{
		Token:           env("SMSPLANET_MOCK_TOKEN", "mock-token"),
		SignatureKey:    env("SMSPLANET_MOCK_SIGNATURE_KEY", "mock-signature-key"),
		TwoWayNumbers:   list(env("SMSPLANET_MOCK_TWO_WAY_NUMBERS", "+48500100199")),
		SenderNames:     list(env("SMSPLANET_MOCK_SENDER_NAMES", "SZKOLA-TEST")),
		Balance:         balance,
		DLRDelay:        delay,
		InboundURL:      env("SMSPLANET_MOCK_INBOUND_URL", ""),
		InfoMinInterval: time.Minute, // gentler than the real 3 minutes, still exercises the throttle
		Logger:          logger,
	})
	defer m.Close()
	if hook := env("SMSPLANET_MOCK_WEBHOOK_URL", ""); hook != "" {
		m.SetWebhook(hook)
	}

	addr := env("SMSPLANET_MOCK_ADDR", ":8026")
	srv := &http.Server{Addr: addr, Handler: m, ReadHeaderTimeout: 5 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdown)
	}()
	logger.Info("smsplanet mock listening", "addr", addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
