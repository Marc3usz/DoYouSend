package inbound

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"strconv"
	"strings"
)

// SendGridInbound is one SendGrid Inbound Parse POST (raw mode: the whole MIME
// message is in the "email" field).
type SendGridInbound struct {
	Email Email
	// SPF and DKIM are SendGrid's verdicts, e.g. "pass" and "{@example.test : pass}".
	SPF  string
	DKIM string
	// SpamScore is nil when spam checking is off.
	SpamScore *float64
	// EnvelopeTo are the SMTP recipients and EnvelopeFrom the SMTP sender
	// (the "envelope" field).
	EnvelopeTo   []string
	EnvelopeFrom string
}

// Authenticated reports whether the From address is vouched for, the way DMARC
// checks alignment: a DKIM signature that passed for the From domain, or an SPF
// pass for an envelope sender in the From domain. A pass for some other domain
// proves nothing about From, which anyone can write.
func (s SendGridInbound) Authenticated() bool {
	from := domainOf(s.Email.From)
	if from == "" {
		return false
	}
	for _, d := range dkimPasses(s.DKIM) {
		if aligned(from, d) {
			return true
		}
	}
	return strings.EqualFold(strings.TrimSpace(s.SPF), "pass") && aligned(from, domainOf(s.EnvelopeFrom))
}

// dkimPasses lists the signing domains SendGrid reports as passed, from a
// value like "{@a.example : pass, @b.example : fail}".
func dkimPasses(v string) []string {
	var out []string
	for _, f := range strings.Split(strings.Trim(strings.TrimSpace(v), "{}"), ",") {
		domain, result, ok := strings.Cut(f, ":")
		if !ok || !strings.EqualFold(strings.TrimSpace(result), "pass") {
			continue
		}
		if d := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(domain), "@")); d != "" {
			out = append(out, d)
		}
	}
	return out
}

// aligned reports whether the verified domain covers the From domain: the same
// domain or a parent of it. A signature by szkola.example covers From
// kadra.szkola.example; one by mail.szkola.example does not cover szkola.example.
func aligned(from, verified string) bool {
	if verified == "" {
		return false
	}
	return from == verified || strings.HasSuffix(from, "."+verified)
}

func domainOf(addr string) string {
	at := strings.LastIndexByte(addr, '@')
	if at < 0 {
		return ""
	}
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(addr[at+1:]), ">"))
}

// ParseSendGridInbound reads the multipart/form-data body SendGrid posts.
func ParseSendGridInbound(contentType string, body []byte) (SendGridInbound, error) {
	media, params, err := mime.ParseMediaType(contentType)
	if err != nil || media != "multipart/form-data" {
		return SendGridInbound{}, fmt.Errorf("%w: content type %q", ErrMalformedEmail, media)
	}
	fields := map[string]string{}
	var raw []byte
	mr := multipart.NewReader(bytes.NewReader(body), params["boundary"])
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return SendGridInbound{}, fmt.Errorf("%w: %w", ErrMalformedEmail, err)
		}
		data, err := io.ReadAll(io.LimitReader(p, maxEmailBody))
		if err != nil {
			return SendGridInbound{}, fmt.Errorf("%w: %w", ErrMalformedEmail, err)
		}
		name := p.FormName()
		if name == "email" {
			raw = data
			continue
		}
		if p.FileName() == "" {
			fields[name] = string(data)
		}
	}
	if raw == nil {
		return SendGridInbound{}, fmt.Errorf("%w: no raw \"email\" field (Inbound Parse must post the raw message)", ErrMalformedEmail)
	}
	e, err := ParseEmail(raw)
	if err != nil {
		return SendGridInbound{}, err
	}
	out := SendGridInbound{Email: e, SPF: fields["SPF"], DKIM: fields["dkim"]}
	if v, err := strconv.ParseFloat(strings.TrimSpace(fields["spam_score"]), 64); err == nil {
		out.SpamScore = &v
	}
	out.EnvelopeTo, out.EnvelopeFrom = envelope(fields["envelope"])
	return out, nil
}

// envelope reads {"to":["a@b"],"from":"c@d"}; anything unexpected gives
// empty values rather than an error.
func envelope(s string) (to []string, from string) {
	var env struct {
		To   []string `json:"to"`
		From string   `json:"from"`
	}
	if json.Unmarshal([]byte(s), &env) != nil {
		return nil, ""
	}
	for _, a := range env.To {
		if a = strings.ToLower(strings.TrimSpace(a)); strings.Contains(a, "@") {
			to = append(to, a)
		}
	}
	return to, strings.ToLower(strings.TrimSpace(env.From))
}
