package smsplanet

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Product selects which sender fields SenderFields lists.
type Product string

// Products of the SMSPlanet account.
const (
	ProductSMS  Product = "SMS"  // approved alphanumeric sender names
	Product2WAY Product = "2WAY" // numbers that can receive replies
	ProductMMS  Product = "MMS"
)

// Balance returns the PrePaid balance in points (getBalance). PostPaid accounts
// have no balance; the gateway then answers with an error.
func (c *Client) Balance(ctx context.Context) (float64, error) {
	const op = "balance"
	raw, err := c.do(ctx, op, http.MethodPost, "/getBalance", nil, false)
	if err != nil {
		return 0, err
	}
	var reply struct {
		Balance json.Number `json:"balance"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&reply); err != nil {
		return 0, badResponse(op, false, err)
	}
	v, err := strconv.ParseFloat(strings.Trim(reply.Balance.String(), `"`), 64)
	if err != nil {
		return 0, badResponse(op, false, fmt.Errorf("balance %q: %w", reply.Balance, err))
	}
	return v, nil
}

// SenderFields lists the sender names or 2WAY numbers available for product.
// The gateway returns them as one comma-separated string.
func (c *Client) SenderFields(ctx context.Context, product Product) ([]string, error) {
	const op = "sender_fields"
	raw, err := c.do(ctx, op, http.MethodPost, "/getSenderFields", url.Values{"product": {string(product)}}, false)
	if err != nil {
		return nil, err
	}
	var reply struct {
		SenderFields json.RawMessage `json:"senderFields"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, badResponse(op, false, err)
	}
	var joined string
	var list []string
	switch {
	case len(reply.SenderFields) == 0 || string(reply.SenderFields) == "null":
		return nil, nil
	case json.Unmarshal(reply.SenderFields, &joined) == nil:
		list = strings.Split(joined, ",")
	case json.Unmarshal(reply.SenderFields, &list) == nil:
		// tolerate an array, in case the API starts returning one
	default:
		return nil, badResponse(op, false, fmt.Errorf("senderFields is neither a string nor a list"))
	}
	out := make([]string, 0, len(list))
	for _, s := range list {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out, nil
}

// PartsCount asks the gateway how many parts text takes (GET /sms/parts-count,
// a bare integer reply). Useful to cross-check messaging.MeasureSMS.
func (c *Client) PartsCount(ctx context.Context, text string) (int, error) {
	const op = "parts_count"
	raw, err := c.do(ctx, op, http.MethodGet, "/sms/parts-count", url.Values{"content": {text}}, false)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.Trim(strings.TrimSpace(string(raw)), `"`))
	if err != nil {
		return 0, badResponse(op, false, err)
	}
	return n, nil
}

// BlacklistAdd blocks a number at the gateway (used for SMS opt-outs).
func (c *Client) BlacklistAdd(ctx context.Context, msisdn string) error {
	const op = "blacklist_add"
	raw, err := c.do(ctx, op, http.MethodPost, "/blacklist/add", url.Values{"msisdn": {msisdn}}, false)
	if err != nil {
		return err
	}
	return resultOK(op, raw)
}

// BlacklistRemove unblocks a number at the gateway.
func (c *Client) BlacklistRemove(ctx context.Context, msisdn string) error {
	const op = "blacklist_remove"
	raw, err := c.do(ctx, op, http.MethodPost, "/blacklist/remove", url.Values{"msisdn": {msisdn}}, false)
	if err != nil {
		return err
	}
	return resultOK(op, raw)
}
