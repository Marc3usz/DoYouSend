package inbound

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/encoding/htmlindex"
)

// Email is a received e-mail reduced to what a conversation needs.
type Email struct {
	From string // bare address, lower case
	// Recipients are the To, Cc and Delivered-To addresses, lower case; the
	// reply token may be in any of them.
	Recipients []string
	Subject    string
	MessageID  string // with angle brackets
	InReplyTo  string
	References []string
	Date       time.Time
	// Text is the plain-text body (converted from HTML when that is all there is).
	Text        string
	Attachments []Attachment
	// AutoReply is true for out-of-office and similar automatic answers.
	AutoReply bool
}

// Attachment is what we keep of an attachment: its metadata, never the content.
type Attachment struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Size int    `json:"size"`
}

// ErrMalformedEmail means the message could not be read at all.
var ErrMalformedEmail = errors.New("malformed e-mail")

// maxParts bounds the MIME tree we walk.
const maxParts = 64

var wordDecoder = &mime.WordDecoder{CharsetReader: charsetReader}

func charsetReader(charset string, r io.Reader) (io.Reader, error) {
	cs := strings.ToLower(strings.TrimSpace(charset))
	if cs == "" || cs == "utf-8" || cs == "utf8" || cs == "us-ascii" {
		return r, nil
	}
	enc, err := htmlindex.Get(cs)
	if err != nil {
		return nil, fmt.Errorf("charset %q: %w", charset, err)
	}
	return enc.NewDecoder().Reader(r), nil
}

// ParseEmail reads a raw RFC 5322 message.
func ParseEmail(raw []byte) (Email, error) {
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return Email{}, fmt.Errorf("%w: %w", ErrMalformedEmail, err)
	}
	h := msg.Header
	e := Email{
		Subject:   decodeHeader(h.Get("Subject")),
		MessageID: firstID(h.Get("Message-Id")),
		InReplyTo: firstID(h.Get("In-Reply-To")),
	}
	if from, err := parseAddressList(h.Get("From")); err == nil && len(from) > 0 {
		e.From = from[0]
	}
	if e.From == "" {
		return Email{}, fmt.Errorf("%w: no sender", ErrMalformedEmail)
	}
	for _, k := range []string{"To", "Cc", "Delivered-To", "X-Original-To"} {
		for _, v := range h[k] {
			list, _ := parseAddressList(v)
			e.Recipients = append(e.Recipients, list...)
		}
	}
	e.References = allIDs(h.Get("References"))
	if d, err := h.Date(); err == nil {
		e.Date = d
	}
	e.AutoReply = isAutoReply(h)

	var plain, html string
	parts := 0
	if err := walk(textproto(h), msg.Body, &plain, &html, &e.Attachments, &parts); err != nil {
		return Email{}, fmt.Errorf("%w: %w", ErrMalformedEmail, err)
	}
	e.Text = plain
	if strings.TrimSpace(e.Text) == "" && html != "" {
		e.Text = htmlToText(html)
	}
	e.Text = strings.TrimSpace(strings.ReplaceAll(e.Text, "\r\n", "\n"))
	return e, nil
}

// header is the part of a MIME header walk needs.
type header interface{ Get(string) string }

func textproto(h mail.Header) header { return h }

func walk(h header, body io.Reader, plain, html *string, atts *[]Attachment, parts *int) error {
	*parts++
	if *parts > maxParts {
		return errors.New("too many MIME parts")
	}
	ctype := h.Get("Content-Type")
	if ctype == "" {
		ctype = "text/plain; charset=us-ascii"
	}
	media, params, err := mime.ParseMediaType(ctype)
	if err != nil {
		media, params = "text/plain", map[string]string{}
	}
	disposition, dparams, _ := mime.ParseMediaType(h.Get("Content-Disposition"))
	if strings.HasPrefix(media, "multipart/") {
		mr := multipart.NewReader(body, params["boundary"])
		for {
			p, err := mr.NextRawPart()
			if errors.Is(err, io.EOF) {
				return nil
			}
			if err != nil {
				return err
			}
			if err := walk(p.Header, p, plain, html, atts, parts); err != nil {
				return err
			}
		}
	}
	data, err := io.ReadAll(io.LimitReader(decodeTransfer(h.Get("Content-Transfer-Encoding"), body), 10<<20))
	if err != nil {
		return err
	}
	name := dparams["filename"]
	if name == "" {
		name = params["name"]
	}
	if disposition == "attachment" || (name != "" && !strings.HasPrefix(media, "text/")) || media == "message/rfc822" {
		*atts = append(*atts, Attachment{Name: decodeHeader(name), Type: media, Size: len(data)})
		return nil
	}
	switch media {
	case "text/plain":
		if *plain == "" {
			*plain = toUTF8(data, params["charset"])
		}
	case "text/html":
		if *html == "" {
			*html = toUTF8(data, params["charset"])
		}
	default:
		*atts = append(*atts, Attachment{Name: decodeHeader(name), Type: media, Size: len(data)})
	}
	return nil
}

func decodeTransfer(enc string, r io.Reader) io.Reader {
	switch strings.ToLower(strings.TrimSpace(enc)) {
	case "base64":
		return base64.NewDecoder(base64.StdEncoding, newlineStripper{r})
	case "quoted-printable":
		return quotedprintable.NewReader(r)
	default:
		return r
	}
}

// newlineStripper drops CR and LF so base64 lines decode as one stream.
type newlineStripper struct{ r io.Reader }

func (n newlineStripper) Read(p []byte) (int, error) {
	for {
		k, err := n.r.Read(p)
		j := 0
		for _, b := range p[:k] {
			if b != '\r' && b != '\n' && b != ' ' && b != '\t' {
				p[j] = b
				j++
			}
		}
		if j > 0 || err != nil {
			return j, err
		}
	}
}

func toUTF8(data []byte, charset string) string {
	r, err := charsetReader(charset, bytes.NewReader(data))
	if err == nil {
		if out, err := io.ReadAll(r); err == nil {
			data = out
		}
	}
	if !utf8.Valid(data) {
		return strings.ToValidUTF8(string(data), "�")
	}
	return string(data)
}

func decodeHeader(s string) string {
	out, err := wordDecoder.DecodeHeader(s)
	if err != nil {
		return s
	}
	return strings.TrimSpace(out)
}

func parseAddressList(s string) ([]string, error) {
	if strings.TrimSpace(s) == "" {
		return nil, nil
	}
	p := mail.AddressParser{WordDecoder: wordDecoder}
	list, err := p.ParseList(s)
	if err != nil {
		// Be lenient: pull out anything that looks like an address.
		var out []string
		for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' || r == '<' || r == '>' || r == ' ' }) {
			if strings.Contains(f, "@") {
				out = append(out, strings.ToLower(strings.Trim(f, `"'`)))
			}
		}
		if len(out) == 0 {
			return nil, err
		}
		return out, nil
	}
	out := make([]string, len(list))
	for i, a := range list {
		out[i] = strings.ToLower(a.Address)
	}
	return out, nil
}

func firstID(s string) string {
	ids := allIDs(s)
	if len(ids) == 0 {
		return ""
	}
	return ids[0]
}

// allIDs returns the <...> message IDs in a header, in order.
func allIDs(s string) []string {
	var out []string
	for {
		i := strings.IndexByte(s, '<')
		if i < 0 {
			return out
		}
		j := strings.IndexByte(s[i:], '>')
		if j < 0 {
			return out
		}
		out = append(out, s[i:i+j+1])
		s = s[i+j+1:]
	}
}

func isAutoReply(h mail.Header) bool {
	if v := strings.ToLower(h.Get("Auto-Submitted")); v != "" && v != "no" {
		return true
	}
	if h.Get("X-Autoreply") != "" || h.Get("X-Autorespond") != "" {
		return true
	}
	p := strings.ToLower(h.Get("Precedence"))
	return p == "auto_reply" || p == "bulk" || p == "junk"
}

// htmlToText is a small fallback for HTML-only replies: tags out, line breaks
// for block elements, entities for the common characters.
func htmlToText(s string) string {
	var b strings.Builder
	inTag := false
	var tag strings.Builder
	for _, r := range s {
		switch {
		case r == '<':
			inTag = true
			tag.Reset()
		case r == '>' && inTag:
			inTag = false
			t := strings.ToLower(strings.Fields(tag.String() + " ")[0])
			switch strings.TrimPrefix(t, "/") {
			case "br", "p", "div", "tr", "li", "blockquote", "h1", "h2", "h3":
				b.WriteByte('\n')
			}
		case inTag:
			tag.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	return strings.NewReplacer("&nbsp;", " ", "&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", `"`, "&#39;", "'").Replace(b.String())
}
