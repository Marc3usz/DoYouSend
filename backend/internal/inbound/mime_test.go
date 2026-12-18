package inbound

import (
	"bytes"
	"mime/multipart"
	"os"
	"slices"
	"testing"
)

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseEmailGmail(t *testing.T) {
	e, err := ParseEmail(readFixture(t, "gmail.eml"))
	if err != nil {
		t.Fatalf("ParseEmail() error = %v", err)
	}
	if e.From != "rodzic1@example.test" {
		t.Errorf("From = %q", e.From)
	}
	if e.Subject != "Re: Zebranie w piątek" {
		t.Errorf("Subject = %q", e.Subject)
	}
	if e.MessageID != "<CAF-gmail-1@mail.example.test>" {
		t.Errorf("MessageID = %q", e.MessageID)
	}
	if e.InReplyTo != "<m-11111111-2222-4333-8444-555555555555@odp.szkola.example.test>" || len(e.References) != 1 {
		t.Errorf("InReplyTo = %q, References = %v", e.InReplyTo, e.References)
	}
	if !slices.Contains(e.Recipients, "r+abcdefghijklmnopqrstuvwxyz234567@odp.szkola.example.test") {
		t.Errorf("Recipients = %v", e.Recipients)
	}
	if got := StripQuote(e.Text); got != "Dziękuję, będę na zebraniu." {
		t.Errorf("StripQuote(Text) = %q", got)
	}
}

func TestParseEmailOutlookWindows1250WithAttachment(t *testing.T) {
	e, err := ParseEmail(readFixture(t, "outlook.eml"))
	if err != nil {
		t.Fatalf("ParseEmail() error = %v", err)
	}
	if got := StripQuote(e.Text); got != "Nie dam rady być, proszę o inny termin." {
		t.Errorf("StripQuote(Text) = %q", got)
	}
	if len(e.Attachments) != 1 || e.Attachments[0].Name != "zgoda.pdf" || e.Attachments[0].Type != "application/pdf" {
		t.Errorf("Attachments = %+v", e.Attachments)
	}
}

func TestParseSendGridInbound(t *testing.T) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	_ = w.WriteField("email", string(readFixture(t, "gmail.eml")))
	_ = w.WriteField("SPF", "pass")
	_ = w.WriteField("dkim", "{@example.test : pass}")
	_ = w.WriteField("spam_score", "0.4")
	_ = w.WriteField("envelope", `{"to":["r+abcdefghijklmnopqrstuvwxyz234567@odp.szkola.example.test"],"from":"rodzic1@example.test"}`)
	_ = w.Close()
	in, err := ParseSendGridInbound(w.FormDataContentType(), buf.Bytes())
	if err != nil {
		t.Fatalf("ParseSendGridInbound() error = %v", err)
	}
	if !in.Authenticated() || in.SpamScore == nil || *in.SpamScore != 0.4 || len(in.EnvelopeTo) != 1 {
		t.Errorf("meta = SPF %q DKIM %q spam %v envelope %v", in.SPF, in.DKIM, in.SpamScore, in.EnvelopeTo)
	}
	if in.Email.From != "rodzic1@example.test" {
		t.Errorf("From = %q", in.Email.From)
	}
	if _, err := ParseSendGridInbound("application/json", []byte("{}")); err == nil {
		t.Error("JSON body accepted")
	}
}

func TestStripQuote(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"plain", "Dziękuję.", "Dziękuję."},
		{"gmail pl", "Tak.\n\nW dniu pon., 1 gru 2026 o 10:00 Szkoła <a@b> napisał(a):\n> Treść", "Tak."},
		{"gmail en", "Yes.\n\nOn Mon, Dec 1, 2026 at 10:00 AM School <a@b> wrote:\n> Body", "Yes."},
		{"outlook separator", "OK\n-----Original Message-----\nFrom: a", "OK"},
		{"polish separator", "OK\n----- Wiadomość oryginalna -----\nOd: a", "OK"},
		{"outlook header block", "Zgoda\n\nOd: Szkoła\nWysłano: piątek\nDo: Jan\nTemat: Zebranie\n\nTreść", "Zgoda"},
		{"od in text is kept", "Od: jutro mogę\nprzyjść", "Od: jutro mogę\nprzyjść"},
		{"signature", "Będę.\n-- \nJan Kowalski", "Będę."},
		{"quoted lines", "Odpowiedź\n> stara treść\n> dalej", "Odpowiedź"},
		{"inline quote kept", "> pytanie?\nodpowiedź\nwięcej odpowiedzi\njeszcze", "> pytanie?\nodpowiedź\nwięcej odpowiedzi\njeszcze"},
		{"only quote", "> wszystko cytat", "> wszystko cytat"},
		{"mobile", "Ok\n\nWysłano z mojego iPhone'a", "Ok"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := StripQuote(tt.in); got != tt.want {
				t.Errorf("StripQuote() = %q, want %q", got, tt.want)
			}
		})
	}
}
