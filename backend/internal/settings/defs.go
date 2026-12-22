// Package settings keeps the sending configuration that administrators edit in
// the panel (ADR-0018): operators, sender, SMS price, test modes, DRY_RUN and
// the operators' API keys. A value saved in the panel wins over the
// environment variable of the same setting, which wins over the default, so an
// installation configured through .env keeps working unchanged.
//
// Secrets are stored encrypted (AES-256-GCM, see Cipher) and never leave the
// package in a response: the panel only learns whether a secret is set.
//
// Owner: Marc3usz (domain D). The provider settings mirror
// providers/setup.Config (MichalK252, domain C).
package settings

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/Marc3usz/DoYouSend/backend/internal/integrations/notion"
	"github.com/Marc3usz/DoYouSend/backend/internal/messaging"
	"github.com/Marc3usz/DoYouSend/backend/internal/providers/sms/smsplanet"
	"github.com/Marc3usz/DoYouSend/backend/internal/retention"
)

// Kind is how a setting is edited and validated.
type Kind string

// Setting kinds.
const (
	KindText   Kind = "text"
	KindBool   Kind = "bool"
	KindEnum   Kind = "enum"
	KindSecret Kind = "secret"
	KindPrice  Kind = "price" // PLN with up to 3 decimals, e.g. "0.08"
	KindPort   Kind = "port"
	KindInt    Kind = "int"     // whole number 0..1000
	KindEmail  Kind = "address" // RFC 5322 address, e.g. "Szkola <a@example.test>"
)

// Groups of settings, in the order the panel shows them.
const (
	GroupGeneral = "general"
	GroupEmail   = "email"
	GroupSMS     = "sms"
	// GroupReplies is two-way communication: where answers go and who is told.
	GroupReplies = "replies"
	// GroupNotion is the Notion database the recipients import reads
	// (ADR-0017). It never affects sending.
	GroupNotion = "notion"
)

// Def describes one setting.
type Def struct {
	Key     string
	Env     string // environment variable used when the panel has no value
	Group   string
	Kind    Kind
	Default string
	Options []string // KindEnum only
	// Normalize, when set, checks a non-empty value further and returns
	// its stored form, e.g. a Notion URL reduced to the ID.
	Normalize func(string) (string, error)
}

// Setting keys. They are part of the HTTP contract (docs/api/openapi.yaml).
const (
	KeyDryRun                = "dry_run"
	KeyEmailProvider         = "email_provider"
	KeyEmailFrom             = "email_from"
	KeyEmailReplyTo          = "email_reply_to"
	KeyEmailSenderDefault    = "email_sender_default"
	KeySMSMaxParts           = "sms_max_parts"
	KeySMTPHost              = "smtp_host"
	KeySMTPPort              = "smtp_port"
	KeySMTPUsername          = "smtp_username"
	KeySMTPPassword          = "smtp_password"
	KeySendGridAPIKey        = "sendgrid_api_key"
	KeySendGridSandbox       = "sendgrid_sandbox"
	KeySendGridRegion        = "sendgrid_region"
	KeySendGridWebhookKey    = "sendgrid_webhook_public_key"
	KeySenderAddress         = "sendgrid_sender_address"
	KeySenderCity            = "sendgrid_sender_city"
	KeySenderZip             = "sendgrid_sender_zip"
	KeySenderCountry         = "sendgrid_sender_country"
	KeySMSProvider           = "sms_provider"
	KeySMSPlanetToken        = "smsplanet_api_token"
	KeySMSPlanetBaseURL      = "smsplanet_base_url"
	KeySMSPlanetWebhookKey   = "smsplanet_webhook_key"
	KeySMSPlanetInboundToken = "smsplanet_inbound_token"
	KeySMSTwoWayNumber       = "sms_two_way_number"
	KeySMSSenderName         = "sms_sender_name"
	KeySMSTestMode           = "sms_test_mode"
	KeySMSPricePerPart       = "sms_price_per_part_pln"
	KeySMSChunkSize          = "sms_chunk_size"
	KeyAppURL                = "app_url"
	KeyAllowRepliesDefault   = "allow_replies_default"
	KeyReplyRoutingDefault   = "reply_routing_default"
	KeyNotifyOnReplyDefault  = "notify_on_reply_default"
	KeyInboundEmailDomain    = "inbound_email_domain"
	KeyInboundEmailToken     = "inbound_email_token"
	KeyInboundSpamThreshold  = "inbound_spam_threshold"
	KeyReplyWindowDays       = "reply_window_days"
	KeySMSReplyWindowDays    = "sms_reply_window_days"
	KeySMSAmbiguousReply     = "sms_ambiguous_reply"
	KeySMSOptOutKeywords     = "sms_optout_keywords"
	KeySMSOptOutConfirmation = "sms_optout_confirmation"
	KeyMessageRetentionDays  = "message_retention_days"
	KeyAdminReassignOnReply  = "admin_reassign_on_reply"
	KeyNotionToken           = "notion_token"
	KeyNotionDatabaseID      = "notion_database_id"
	KeyNotionDataSourceID    = "notion_data_source_id"
	KeyNotionPropertyMap     = "notion_property_map"
)

// defs lists every setting, in display order. Defaults match .env.example and
// keep the system inert (DRY_RUN, Mailpit, fake SMS).
var defs = []Def{
	{Key: KeyDryRun, Env: "DRY_RUN", Group: GroupGeneral, Kind: KindBool, Default: "true"},
	// Address of the web app, for links in reply notifications.
	{Key: KeyAppURL, Env: "APP_URL", Group: GroupGeneral, Kind: KindText, Default: "http://localhost:3000", Normalize: httpURL},

	{Key: KeyEmailProvider, Env: "EMAIL_PROVIDER", Group: GroupEmail, Kind: KindEnum, Default: "mailpit", Options: []string{"mailpit", "sendgrid"}},
	{Key: KeyEmailFrom, Env: "EMAIL_FROM", Group: GroupEmail, Kind: KindEmail, Default: "DoYouSend <no-reply@example.test>"},
	// Where replies to e-mails sent from the shared EMAIL_FROM go (ADR-0021);
	// empty: to EMAIL_FROM itself.
	{Key: KeyEmailReplyTo, Env: "EMAIL_REPLY_TO", Group: GroupEmail, Kind: KindEmail},
	// Which sender the composer preselects (ADR-0021): the user's own address
	// when the operator accepts it, or always the shared EMAIL_FROM.
	{Key: KeyEmailSenderDefault, Env: "EMAIL_SENDER_DEFAULT", Group: GroupEmail, Kind: KindEnum, Default: "own", Options: []string{"own", "shared"}},
	{Key: KeySMTPHost, Env: "SMTP_HOST", Group: GroupEmail, Kind: KindText, Default: "localhost"},
	{Key: KeySMTPPort, Env: "SMTP_PORT", Group: GroupEmail, Kind: KindPort, Default: "1025"},
	{Key: KeySMTPUsername, Env: "SMTP_USERNAME", Group: GroupEmail, Kind: KindText},
	{Key: KeySMTPPassword, Env: "SMTP_PASSWORD", Group: GroupEmail, Kind: KindSecret},
	{Key: KeySendGridAPIKey, Env: "SENDGRID_API_KEY", Group: GroupEmail, Kind: KindSecret},
	{Key: KeySendGridSandbox, Env: "SENDGRID_SANDBOX", Group: GroupEmail, Kind: KindBool, Default: "false"},
	{Key: KeySendGridRegion, Env: "SENDGRID_REGION", Group: GroupEmail, Kind: KindEnum, Default: "global", Options: []string{"global", "eu"}},
	{Key: KeySendGridWebhookKey, Env: "SENDGRID_WEBHOOK_PUBLIC_KEY", Group: GroupEmail, Kind: KindText},
	{Key: KeySenderAddress, Env: "SENDGRID_SENDER_ADDRESS", Group: GroupEmail, Kind: KindText},
	{Key: KeySenderCity, Env: "SENDGRID_SENDER_CITY", Group: GroupEmail, Kind: KindText},
	{Key: KeySenderZip, Env: "SENDGRID_SENDER_ZIP", Group: GroupEmail, Kind: KindText},
	{Key: KeySenderCountry, Env: "SENDGRID_SENDER_COUNTRY", Group: GroupEmail, Kind: KindText},

	{Key: KeySMSProvider, Env: "SMS_PROVIDER", Group: GroupSMS, Kind: KindEnum, Default: "fake", Options: []string{"fake", "smsplanet"}},
	{Key: KeySMSPlanetToken, Env: "SMSPLANET_API_TOKEN", Group: GroupSMS, Kind: KindSecret},
	// Empty: the production API. Locally the smsplanet-mock container.
	{Key: KeySMSPlanetBaseURL, Env: "SMSPLANET_BASE_URL", Group: GroupSMS, Kind: KindText, Normalize: httpURL},
	// Key of the HMAC signature of delivery notifications (panel: Webhooki).
	{Key: KeySMSPlanetWebhookKey, Env: "SMSPLANET_WEBHOOK_KEY", Group: GroupSMS, Kind: KindSecret},
	// Secret part of the URL the gateway forwards SMS answers to.
	{Key: KeySMSPlanetInboundToken, Env: "SMSPLANET_INBOUND_TOKEN", Group: GroupSMS, Kind: KindSecret},
	// The 2WAY number: SMS that allow answers are sent from it. Empty: no SMS answers.
	{Key: KeySMSTwoWayNumber, Env: "SMS_TWO_WAY_NUMBER", Group: GroupSMS, Kind: KindText, Normalize: phoneNumber},
	// Sender name of SMS that do not allow answers.
	{Key: KeySMSSenderName, Env: "SMS_SENDER_NAME", Group: GroupSMS, Kind: KindText, Default: "SZKOLA-TEST"},
	{Key: KeySMSTestMode, Env: "SMS_TEST_MODE", Group: GroupSMS, Kind: KindBool, Default: "false"},
	{Key: KeySMSPricePerPart, Env: "SMS_PRICE_PER_PART_PLN", Group: GroupSMS, Kind: KindPrice, Default: "0.08"},
	// A longer message is refused before sending. 0: no limit.
	{Key: KeySMSMaxParts, Env: "SMS_MAX_PARTS", Group: GroupSMS, Kind: KindInt, Default: "0"},
	// Numbers per gateway request; 1 sends each number on its own.
	{Key: KeySMSChunkSize, Env: "SMS_CHUNK_SIZE", Group: GroupSMS, Kind: KindInt, Default: "100", Normalize: positive},

	{Key: KeyAllowRepliesDefault, Env: "ALLOW_REPLIES_DEFAULT", Group: GroupReplies, Kind: KindBool, Default: "true"},
	// Where answers go unless a user's or a sender address's setting says otherwise.
	{Key: KeyReplyRoutingDefault, Env: "REPLY_ROUTING_DEFAULT", Group: GroupReplies, Kind: KindEnum, Default: "app_and_mailbox",
		Options: []string{"app_only", "app_and_mailbox", "mailbox_only"}},
	{Key: KeyNotifyOnReplyDefault, Env: "NOTIFY_ON_REPLY_DEFAULT", Group: GroupReplies, Kind: KindEnum, Default: "notice",
		Options: []string{"none", "notice", "full_copy"}},
	// Domain whose MX points at SendGrid Inbound Parse; answers go to r+<token>@ it.
	// Empty: e-mail answers go straight to the sender's mailbox.
	{Key: KeyInboundEmailDomain, Env: "INBOUND_EMAIL_DOMAIN", Group: GroupReplies, Kind: KindText, Normalize: domainName},
	{Key: KeyInboundEmailToken, Env: "INBOUND_EMAIL_TOKEN", Group: GroupReplies, Kind: KindSecret},
	// SendGrid spam score at which an answer is dropped; 0 keeps every answer.
	{Key: KeyInboundSpamThreshold, Env: "INBOUND_SPAM_THRESHOLD", Group: GroupReplies, Kind: KindInt, Default: "5"},
	// How long after a message an answer from the same address still belongs to it.
	{Key: KeyReplyWindowDays, Env: "REPLY_WINDOW_DAYS", Group: GroupReplies, Kind: KindInt, Default: "30", Normalize: positive},
	{Key: KeySMSReplyWindowDays, Env: "SMS_REPLY_WINDOW_DAYS", Group: GroupReplies, Kind: KindInt, Default: "14", Normalize: positive},
	// An SMS answer when several staff members wrote to the number recently.
	{Key: KeySMSAmbiguousReply, Env: "SMS_AMBIGUOUS_REPLY", Group: GroupReplies, Kind: KindEnum, Default: "last_sender",
		Options: []string{"last_sender", "admin_queue"}},
	{Key: KeySMSOptOutKeywords, Env: "SMS_OPTOUT_KEYWORDS", Group: GroupReplies, Kind: KindText, Default: "STOP,REZYGNUJE", Normalize: keywordList},
	// SMS sent once to somebody who opted out with a keyword. Empty: none.
	{Key: KeySMSOptOutConfirmation, Env: "SMS_OPTOUT_CONFIRMATION", Group: GroupReplies, Kind: KindText, Normalize: shortSMS},
	// After how many days the text of answers and replies is removed. 0: never.
	{Key: KeyMessageRetentionDays, Env: "MESSAGE_RETENTION_DAYS", Group: GroupReplies, Kind: KindInt, Default: "0", Normalize: retentionDays},
	{Key: KeyAdminReassignOnReply, Env: "ADMIN_REASSIGN_ON_REPLY", Group: GroupReplies, Kind: KindBool, Default: "false"},

	{Key: KeyNotionToken, Env: "NOTION_TOKEN", Group: GroupNotion, Kind: KindSecret},
	{Key: KeyNotionDatabaseID, Env: "NOTION_DATABASE_ID", Group: GroupNotion, Kind: KindText, Normalize: notionID},
	{Key: KeyNotionDataSourceID, Env: "NOTION_DATA_SOURCE_ID", Group: GroupNotion, Kind: KindText, Normalize: notionID},
	{Key: KeyNotionPropertyMap, Env: "NOTION_PROPERTY_MAP", Group: GroupNotion, Kind: KindText, Normalize: notionMapping},
}

// notionID accepts a Notion ID or a URL copied from Notion and keeps the ID.
func notionID(v string) (string, error) {
	id, err := notion.ParseID(v)
	if err != nil {
		return "", errors.New("must be a Notion ID or a link copied from Notion")
	}
	return id, nil
}

// notionMapping checks a "Notion property=column,..." list.
func notionMapping(v string) (string, error) {
	if _, err := notion.ParseMapping(v); err != nil {
		return "", err
	}
	return v, nil
}

// httpURL accepts an http(s) address without a trailing slash.
func httpURL(v string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(v))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("must be an http:// or https:// address")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// phoneNumber keeps a number in E.164.
func phoneNumber(v string) (string, error) {
	n := smsplanet.NormalizeMSISDN(v)
	if len(n) < 8 || len(n) > 16 || n[0] != '+' {
		return "", errors.New("must be a phone number, e.g. +48500100199")
	}
	for _, r := range n[1:] {
		if r < '0' || r > '9' {
			return "", errors.New("must be a phone number, e.g. +48500100199")
		}
	}
	return n, nil
}

// domainName accepts a bare domain such as odpowiedzi.szkola.example.test.
func domainName(v string) (string, error) {
	d := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(v), "."))
	if !strings.Contains(d, ".") || strings.ContainsAny(d, "@/: ") {
		return "", errors.New("must be a domain name, e.g. odpowiedzi.szkola.pl")
	}
	return d, nil
}

// positive rejects 0 where it would turn a feature off by accident.
func positive(v string) (string, error) {
	if n, err := strconv.Atoi(v); err != nil || n < 1 {
		return "", errors.New("must be at least 1")
	}
	return v, nil
}

// shortSMS refuses a text over two SMS parts: a longer one is an oversight, and
// past the gateway's limit it would never go out, with nobody to notice.
func shortSMS(v string) (string, error) {
	if messaging.MeasureSMS(v).Parts > 2 {
		return "", errors.New("must fit in 2 SMS parts")
	}
	return v, nil
}

// retentionDays accepts 0 (keep everything) or at least retention.MinDays.
func retentionDays(v string) (string, error) {
	n, err := strconv.Atoi(v)
	if err != nil || (n != 0 && n < retention.MinDays) {
		return "", fmt.Errorf("must be 0 (keep everything) or at least %d", retention.MinDays)
	}
	return strconv.Itoa(n), nil
}

// keywordList tidies "stop, nie" into "STOP,NIE".
func keywordList(v string) (string, error) {
	var out []string
	for _, k := range strings.Split(v, ",") {
		if k = strings.ToUpper(strings.TrimSpace(k)); k != "" {
			out = append(out, k)
		}
	}
	if len(out) == 0 {
		return "", errors.New("list at least one word")
	}
	return strings.Join(out, ","), nil
}

// Defs returns every setting definition in display order.
func Defs() []Def {
	out := make([]Def, len(defs))
	copy(out, defs)
	return out
}

func defByKey(key string) (Def, bool) {
	for _, d := range defs {
		if d.Key == key {
			return d, true
		}
	}
	return Def{}, false
}
