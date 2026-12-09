package smsplanet

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// MaxInfoIDs is the documented limit of message IDs in one getMessageInfo call.
const MaxInfoIDs = 1000

// RecipientStatus is one recipient's row in a getMessageInfo reply.
type RecipientStatus struct {
	MessageID   MessageID
	To          string // E.164
	Delivered   bool
	DeliveredAt time.Time
	// Reason is the gateway's non-delivery reason as written (text or code).
	Reason string
	// Charged reports "Pobrano opłatę".
	Charged bool
}

// MessageInfo polls delivery state (POST /getMessageInfo). The gateway allows
// one call every 3 minutes; an earlier call fails with Reason ReasonInfoTooSoon
// and RetryAfter set, without contacting the gateway.
//
// Reply format: per message, 7 header lines (sender, name, content, date, sent,
// delivered, returns), then a CSV header row ("Numer telefonu";"Dostarczono";
// "Data dostarczenia";"Powód odrzucenia";"Pobrano opłatę") and one row per
// number. The rows carry no message ID, so with several IDs the client relies
// on the sections coming in request order and fails with ReasonAmbiguousInfo
// when the section count does not match; the caller then asks one ID at a time.
// Numbers the gateway skipped (invalid, duplicate) have no row.
func (c *Client) MessageInfo(ctx context.Context, ids []MessageID) ([]RecipientStatus, error) {
	const op = "message_info"
	if len(ids) == 0 {
		return nil, nil
	}
	if len(ids) > MaxInfoIDs {
		return nil, &Error{Op: op, Class: ClassPermanent, Reason: ReasonBadRequest, Err: fmt.Errorf("%d ids, limit %d", len(ids), MaxInfoIDs)}
	}
	if wait := c.reserveInfoCall(); wait > 0 {
		return nil, &Error{Op: op, Class: ClassTransient, Reason: ReasonInfoTooSoon, RetryAfter: wait}
	}

	form := url.Values{"responseType": {"json"}}
	for _, id := range ids {
		form.Add("messageId", string(id))
	}
	raw, err := c.do(ctx, op, http.MethodPost, "/getMessageInfo", form, false)
	if err != nil {
		return nil, err
	}
	var reply struct {
		Result  string `json:"result"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, badResponse(op, false, err)
	}
	sections, err := parseInfoSections(reply.Message)
	if err != nil {
		return nil, badResponse(op, false, err)
	}

	var out []RecipientStatus
	switch {
	case len(ids) == 1:
		for _, s := range sections {
			out = append(out, withID(s, ids[0])...)
		}
	case len(sections) == len(ids):
		for i, s := range sections {
			out = append(out, withID(s, ids[i])...)
		}
	default:
		return nil, &Error{Op: op, Class: ClassPermanent, Reason: ReasonAmbiguousInfo,
			Err: fmt.Errorf("%d sections for %d message ids", len(sections), len(ids))}
	}
	return out, nil
}

// reserveInfoCall returns how long to wait, or 0 after recording this call.
func (c *Client) reserveInfoCall() time.Duration {
	if c.infoGap < 0 {
		return 0
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if !c.lastInfo.IsZero() {
		if wait := c.lastInfo.Add(c.infoGap).Sub(now); wait > 0 {
			return wait
		}
	}
	c.lastInfo = now
	return 0
}

func withID(rows []RecipientStatus, id MessageID) []RecipientStatus {
	for i := range rows {
		rows[i].MessageID = id
	}
	return rows
}

// parseInfoSections splits the CSV text into per-message row groups. A section
// starts at each header row ("Numer telefonu" in the first column).
func parseInfoSections(text string) ([][]RecipientStatus, error) {
	var sections [][]RecipientStatus
	inRows := false
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			inRows = false
			continue
		}
		fields, err := csvFields(line)
		if err != nil || len(fields) == 0 {
			inRows = false
			continue
		}
		if strings.Contains(strings.ToLower(fields[0]), "numer telefonu") {
			sections = append(sections, []RecipientStatus{})
			inRows = true
			continue
		}
		if !inRows || len(fields) < 2 || !looksLikeNumber(fields[0]) {
			inRows = false
			continue
		}
		row := RecipientStatus{To: NormalizeMSISDN(fields[0]), Delivered: parseBool(fields[1])}
		if len(fields) > 2 {
			row.DeliveredAt = parseDate(strings.TrimSpace(fields[2]))
		}
		if len(fields) > 3 {
			row.Reason = strings.TrimSpace(fields[3])
		}
		if len(fields) > 4 {
			row.Charged = parseBool(strings.TrimSpace(fields[4]))
		}
		sections[len(sections)-1] = append(sections[len(sections)-1], row)
	}
	if len(sections) == 0 && strings.TrimSpace(text) != "" {
		return nil, errors.New("no recipient table in message info")
	}
	return sections, nil
}

func csvFields(line string) ([]string, error) {
	r := csv.NewReader(strings.NewReader(line))
	r.Comma = ';'
	r.LazyQuotes = true
	r.FieldsPerRecord = -1
	return r.Read()
}

func looksLikeNumber(s string) bool {
	s = strings.TrimPrefix(strings.TrimSpace(s), "+")
	if len(s) < 7 {
		return false
	}
	_, err := strconv.ParseUint(s, 10, 64)
	return err == nil
}
