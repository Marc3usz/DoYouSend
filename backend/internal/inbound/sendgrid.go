package inbound

import (
	"bytes"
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
	// EnvelopeTo are the SMTP recipients (the "envelope" field).
	EnvelopeTo []string
}

// Authenticated reports whether SPF or DKIM passed for the sender's domain.
func (s SendGridInbound) Authenticated() bool {
	return strings.EqualFold(strings.TrimSpace(s.SPF), "pass") || strings.Contains(strings.ToLower(s.DKIM), "pass")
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
			return SendGridInbound{}, fmt.Errorf("%w: %v", ErrMalformedEmail, err)
		}
		data, err := io.ReadAll(io.LimitReader(p, 12<<20))
		if err != nil {
			return SendGridInbound{}, fmt.Errorf("%w: %v", ErrMalformedEmail, err)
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
	out.EnvelopeTo = envelopeTo(fields["envelope"])
	return out, nil
}

// envelopeTo pulls the "to" list out of {"to":["a@b"],"from":"c@d"} without
// failing on anything unexpected.
func envelopeTo(s string) []string {
	i := strings.Index(s, `"to"`)
	if i < 0 {
		return nil
	}
	s = s[i:]
	start, end := strings.IndexByte(s, '['), strings.IndexByte(s, ']')
	if start < 0 || end < start {
		return nil
	}
	var out []string
	for _, f := range strings.Split(s[start+1:end], ",") {
		if a := strings.ToLower(strings.Trim(strings.TrimSpace(f), `"`)); strings.Contains(a, "@") {
			out = append(out, a)
		}
	}
	return out
}
