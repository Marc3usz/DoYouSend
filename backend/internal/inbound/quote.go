package inbound

import (
	"regexp"
	"strings"
)

// quoteMarkers start the quoted original in common Polish and English mail
// clients (Gmail, Outlook, Apple Mail, Thunderbird, Onet/WP/Interia).
var quoteMarkers = []*regexp.Regexp{
	regexp.MustCompile(`(?i)^\s*w dniu .{0,200}(pisze|napisał|napisała|napisał\(a\))\s*:\s*$`),
	regexp.MustCompile(`(?i)^\s*.{0,200}(napisał|napisała|napisał\(a\))\s*:\s*$`),
	regexp.MustCompile(`(?i)^\s*on .{0,200}wrote\s*:\s*$`),
	regexp.MustCompile(`(?i)^\s*-{2,}\s*(original message|wiadomość oryginalna|oryginalna wiadomość|forwarded message|wiadomość przekazana dalej)\s*-{2,}\s*$`),
	regexp.MustCompile(`(?i)^\s*_{5,}\s*$`),
	regexp.MustCompile(`(?i)^\s*(od|from)\s*:\s*.+$`),
	regexp.MustCompile(`(?i)^\s*(wysłano z|sent from) (mojego|my) .{0,60}$`),
}

// signatureMarker is the standard "-- " signature separator.
var signatureMarker = regexp.MustCompile(`^--\s?$`)

// StripQuote returns the new text of a reply: everything before the quoted
// original, the signature separator or a block of "> " lines. The full text is
// always stored as well; this only makes threads readable.
func StripQuote(text string) string {
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	cut := len(lines)
	for i, line := range lines {
		if signatureMarker.MatchString(line) {
			cut = i
			break
		}
		if strings.HasPrefix(strings.TrimSpace(line), ">") && quotedFromHere(lines[i:]) {
			cut = i
			break
		}
		if matchesMarker(line) {
			// "Od:"/"From:" only count when a header block follows (Outlook).
			if isHeaderLine(line) && !headerBlock(lines[i:]) {
				continue
			}
			cut = i
			break
		}
	}
	out := strings.TrimSpace(strings.Join(lines[:cut], "\n"))
	if out == "" {
		// A reply that is all quote (or starts with one): keep everything.
		return strings.TrimSpace(text)
	}
	return out
}

func matchesMarker(line string) bool {
	for _, re := range quoteMarkers {
		if re.MatchString(line) {
			return true
		}
	}
	return false
}

var headerRe = regexp.MustCompile(`(?i)^\s*(od|from|do|to|wysłano|sent|data|date|temat|subject|dw|cc)\s*:`)

func isHeaderLine(line string) bool {
	l := strings.ToLower(strings.TrimSpace(line))
	return strings.HasPrefix(l, "od:") || strings.HasPrefix(l, "from:")
}

// headerBlock reports whether at least two of the next four lines look like
// mail headers (From/Sent/To/Subject), as in an Outlook quote.
func headerBlock(lines []string) bool {
	n := 0
	for i := 0; i < len(lines) && i < 5; i++ {
		if headerRe.MatchString(lines[i]) {
			n++
		}
	}
	return n >= 2
}

// quotedFromHere reports whether the rest of the text is mostly "> " quote,
// so a single quoted line inside the reply does not cut it.
func quotedFromHere(lines []string) bool {
	quoted, other := 0, 0
	for _, l := range lines {
		t := strings.TrimSpace(l)
		switch {
		case t == "":
		case strings.HasPrefix(t, ">"):
			quoted++
		default:
			other++
		}
	}
	return quoted > 0 && other <= quoted/2
}
