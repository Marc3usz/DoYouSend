// Package conversations keeps the two-way threads: every campaign message, reply
// from the app and answer from a parent or student lives in the conversation of
// one recipient with one staff member (the owner). It correlates inbound
// e-mails and SMS with their conversation, sends 1:1 replies through the outbox,
// tracks what each user has read, lets an administrator reassign threads and
// records opt-outs (an SMS "STOP").
//
// Visibility: the owner and administrators. A sender never sees an address or a
// number (ADR-0013); an unknown sender's address is shown to administrators only.
package conversations

import (
	"errors"
	"time"

	"github.com/Marc3usz/DoYouSend/backend/internal/providers"
)

// Errors.
var (
	ErrNotFound = errors.New("conversation not found")
	// ErrEmptyBody means a reply without text.
	ErrEmptyBody = errors.New("reply is empty")
	// ErrNoChannel means the recipient cannot be reached on any requested channel.
	ErrNoChannel = errors.New("recipient cannot be reached on the requested channel")
	// ErrOptedOut means the recipient opted out of the only requested channel.
	ErrOptedOut = errors.New("recipient opted out of this channel")
	// ErrTooLong means the reply needs more SMS parts than allowed. It is never
	// shortened (the body is the same on every channel).
	ErrTooLong = errors.New("reply is too long for an SMS")
	// ErrIdempotencyConflict means the key was used for another reply.
	ErrIdempotencyConflict = errors.New("idempotency key reused with a different reply")
	// ErrStaffNotAuthenticated means a reply sent from a staff mailbox failed
	// SPF and DKIM, so it could be forged and is not passed on.
	ErrStaffNotAuthenticated = errors.New("staff reply by e-mail failed SPF/DKIM")
)

// Conversation states.
const (
	StateOpen     = "open"
	StateClosed   = "closed"
	StateArchived = "archived"
)

// Summary is one row of the inbox.
type Summary struct {
	ID             string     `json:"id"`
	RecipientID    string     `json:"recipientId,omitempty"`
	RecipientName  string     `json:"recipientName"`
	RecipientType  string     `json:"recipientType,omitempty"`
	OwnerID        string     `json:"ownerId,omitempty"`
	OwnerName      string     `json:"ownerName,omitempty"`
	State          string     `json:"state"`
	UnknownAddress string     `json:"unknownAddress,omitempty"`
	AutoAssigned   bool       `json:"autoAssigned"`
	LastMessageAt  time.Time  `json:"lastMessageAt"`
	LastInboundAt  *time.Time `json:"lastInboundAt"`
	LastPreview    string     `json:"lastPreview"`
	LastDirection  string     `json:"lastDirection"`
	Unread         bool       `json:"unread"`
	CanEmail       bool       `json:"canEmail"`
	CanSMS         bool       `json:"canSms"`
	EmailOptedOut  bool       `json:"emailOptedOut"`
	SMSOptedOut    bool       `json:"smsOptedOut"`
	// LastInboundChannel is the channel of the latest answer: the default for a reply.
	LastInboundChannel string `json:"lastInboundChannel,omitempty"`
}

// DeliveryState is how one channel of an outbound message went.
type DeliveryState struct {
	Channel   string `json:"channel"`
	Status    string `json:"status"`
	Error     string `json:"error,omitempty"`
	Simulated bool   `json:"simulated,omitempty"`
}

// Attachment is the metadata of a received attachment (content is dropped).
type Attachment struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Size int    `json:"size"`
}

// Message is one entry of a thread.
type Message struct {
	ID           string          `json:"id"`
	Direction    string          `json:"direction"`
	Kind         string          `json:"kind"`
	CampaignID   string          `json:"campaignId,omitempty"`
	AuthorID     string          `json:"authorId,omitempty"`
	AuthorName   string          `json:"authorName,omitempty"`
	Channel      string          `json:"channel,omitempty"`
	Subject      string          `json:"subject,omitempty"`
	Body         string          `json:"body"`
	BodyStripped string          `json:"bodyStripped,omitempty"`
	Attachments  []Attachment    `json:"attachments,omitempty"`
	Deliveries   []DeliveryState `json:"deliveries,omitempty"`
	CreatedAt    time.Time       `json:"createdAt"`
	Redacted     bool            `json:"redacted,omitempty"`
}

// Thread is a conversation with its messages, oldest first.
type Thread struct {
	Summary
	Messages []Message `json:"messages"`
}

// Filter selects inbox rows.
type Filter struct {
	ViewerID      string
	ViewerIsAdmin bool
	// Owner is "me" (default), "unassigned" or "all" (the last two: admins only).
	Owner string
	// State limits to one state; empty means open and closed (not archived).
	State string
	// UnreadOnly keeps conversations with an answer the viewer has not read.
	UnreadOnly bool
	// IncludeQuiet also lists conversations nobody answered yet (every campaign
	// opens one per recipient; by default the inbox shows only real exchanges).
	IncludeQuiet bool
	// Query matches the recipient's name.
	Query  string
	Limit  int
	Offset int
}

// SendDefaults are what a reply or a notification is sent with when the
// conversation itself does not say (from the settings).
type SendDefaults struct {
	// EmailFrom is the school's sender for notifications and for replies in
	// conversations that no campaign started.
	EmailFrom providers.Address
	// ReplyDomain receives e-mail replies (r+<token>@ReplyDomain); empty when
	// inbound e-mail is not set up.
	ReplyDomain string
	// SMSFrom is the default 2WAY number or sender name.
	SMSFrom string
	// SMSMaxParts is the part limit of one SMS; 0 means no limit.
	SMSMaxParts                int
	EmailProvider, SMSProvider string
	// DryRun pins simulation on the deliveries enqueued with these defaults.
	DryRun bool
	// ReassignOnAdminReply moves a thread to an administrator who replies in it.
	ReassignOnAdminReply bool
}

// ReplyInput is a 1:1 reply from the app.
type ReplyInput struct {
	ConversationID string
	AuthorID       string
	AuthorIsAdmin  bool
	IdempotencyKey string
	// EventID links a reply a staff member sent from their mailbox to the
	// provider event it came in (see Inbound.EventID).
	EventID int64
	Subject string
	Body    string
	// Channels empty means the channel of the latest answer, or every channel
	// the recipient can be reached on.
	Channels []providers.Channel
	Defaults SendDefaults
}

// Inbound is a received answer, already parsed.
type Inbound struct {
	Channel providers.Channel
	// From is E.164 for SMS and a lower-case address for e-mail.
	From string
	// To is our 2WAY number for SMS, when the gateway says.
	To string
	// Recipients are the e-mail To/Cc/Delivered-To addresses (reply token).
	Recipients   []string
	Subject      string
	Body         string
	BodyStripped string
	RFCMessageID string
	InReplyTo    string
	References   []string
	ReceivedAt   time.Time
	Attachments  []Attachment
	// Authenticated: the e-mail passed SPF or DKIM aligned with From.
	Authenticated bool
	// EventID is the stored provider event the answer came in; processing the
	// same event again finds the message it made instead of making another.
	EventID int64
}

// ReceivePolicy are the settings that steer correlation and notifications.
type ReceivePolicy struct {
	// ReplyWindowDays and SMSReplyWindowDays bound how old a sent message may be
	// for an answer from the same address or number to belong to it.
	ReplyWindowDays    int
	SMSReplyWindowDays int
	// SMSAmbiguous decides an SMS that several staff members' messages could
	// explain: "last_sender" (latest wins, marked auto-assigned) or "admin_queue".
	SMSAmbiguous string
	// OptOutKeywords are compared with the whole SMS, trimmed, case and
	// diacritics ignored (STOP, REZYGNUJE).
	OptOutKeywords []string
	// OptOutConfirmation is the SMS sent once to somebody who just opted out;
	// empty sends nothing.
	OptOutConfirmation string
	// DefaultRouting and DefaultNotify apply when neither the campaign nor the
	// owner says.
	DefaultRouting string
	DefaultNotify  string
	// AppURL is the address of the web app for links in notifications.
	AppURL   string
	Defaults SendDefaults
}

// ReceiveResult says where an answer went.
type ReceiveResult struct {
	MessageID      string
	ConversationID string
	OwnerID        string
	Duplicate      bool
	OptedOut       bool
	// StaffReply: the e-mail came from a staff mailbox (a copy answered) and was
	// passed on to the recipient as a reply.
	StaffReply bool
	// Notified counts what was queued besides: e-mails to staff (copy or
	// notice) and the opt-out confirmation.
	Notified int
}
