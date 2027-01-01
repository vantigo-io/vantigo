package browsertelemetry

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// What a report may hold (Kubernetes readiness KR24, KR26, KR28). Every field
// is written by whoever sent the request, so a field is either one of a fixed
// set of shapes, and dropped when it is not, or a message, which scrubMessage
// cleans. The shell cleans the same way before it sends
// (apps/host/frontend/src/lib/browser-telemetry-scrub.ts);
// testdata/scrub.json holds the cases both must pass.

const (
	maxMessageBytes = 1 << 10
	maxStackBytes   = 8 << 10
	maxRouteBytes   = 200
	maxPathBytes    = 300
)

var (
	errorTypeShape = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$.]{0,63}$`)
	releaseShape   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$`)
	// routeShape is a TanStack route: literal words and $params, never a
	// param's value.
	routeShape = regexp.MustCompile(`^/$|^(?:/(?:[a-z][a-z-]{0,39}|\$[A-Za-z]{0,40}))+/?$`)
	// pathShape is an API path the shell has reduced: words, versions and {id}.
	pathShape   = regexp.MustCompile(`^/api(?:/(?:[a-z][a-z.-]{0,59}|v[0-9]{1,2}|2fa|\{id\}))+$`)
	traceShape  = regexp.MustCompile(`^[0-9a-f]{32}$`)
	spanShape   = regexp.MustCompile(`^[0-9a-f]{16}$`)
	frameShape  = regexp.MustCompile(`^at (?:(?:async |new )?[A-Za-z_$<][A-Za-z0-9_$.#<>/]{0,127}) \((?:/assets/[A-Za-z0-9_.-]{1,128}|<other>):[0-9]{1,7}:[0-9]{1,7}\)$`)
	knownMethod = map[string]bool{"GET": true, "HEAD": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true}
)

var (
	jsonError = regexp.MustCompile(`(?i)json`)
	// engineQuote is the quoted name of a property, or the expression Safari
	// names one by, in the forms the engines write: the only quoted text kept.
	engineQuote = regexp.MustCompile("(?:\\((?:reading|setting|evaluating)|access property) (?:\"[A-Za-z_$][A-Za-z0-9_$.]{0,63}\"|'[A-Za-z_$][A-Za-z0-9_$.]{0,63}'|`[A-Za-z_$][A-Za-z0-9_$.]{0,63}`)")
	urlText     = regexp.MustCompile("[A-Za-z][A-Za-z0-9+.-]*://[^\\s\"'`<>]+")
	assetURL    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://[^/?#]+(?:/[A-Za-z0-9_.-]+)*?(/assets/[A-Za-z0-9_.-]{1,128})(?:[?#].*)?$`)
	queryText   = regexp.MustCompile(`\?\S*=\S*`)
	emailText   = regexp.MustCompile(`[^\s"'<>(),;:=]+(?:@|%(?:25)*40)[^\s"'<>(),;:]+`)
	valueText   = regexp.MustCompile(`([A-Za-z_][A-Za-z0-9_.-]*)=[^\s,;&)=>][^\s,;&)]*`)
	uuidText    = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	pathText    = regexp.MustCompile(`([^\s<>(),;:?#=/]*)((?:/[^\s<>(),;:?#=/]+)+)(?:#\S*)?`)
	assetPath   = regexp.MustCompile(`^/assets/[A-Za-z0-9_.-]{1,128}\.(?:m?js|css)$`)
	pathWord    = regexp.MustCompile(`^(?:[a-z][a-z.-]{0,39}|v[0-9]{1,2}|2fa|\$[A-Za-z]{0,40}|\{[a-z]+\})$`)
	tokenText   = regexp.MustCompile(`[A-Za-z0-9_+=-]{32,}`)
	numberText  = regexp.MustCompile(`\+?[0-9](?:[ .-]?[0-9]){5,}`)
)

// scrubMessage is an error's message with what is recognisably data taken
// out: what is quoted (an engine quotes the data it choked on) except a
// property's name, web and e-mail addresses, query strings, the value of a
// key=value, a path's values, UUIDs, tokens and long numbers. A name written
// into a message without quotes cannot be told from any other word and stays.
func scrubMessage(s string) string {
	s = cutQuotes(cleanText(s))
	s = urlText.ReplaceAllStringFunc(s, func(u string) string {
		if m := assetURL.FindStringSubmatch(u); m != nil {
			return m[1]
		}
		return "{url}"
	})
	s = queryText.ReplaceAllString(s, "?{query}")
	s = emailText.ReplaceAllString(s, "{email}")
	s = valueText.ReplaceAllString(s, "$1={value}")
	s = uuidText.ReplaceAllString(s, "{id}")
	s = pathText.ReplaceAllStringFunc(s, scrubPath)
	s = tokenText.ReplaceAllString(s, "{token}")
	s = numberText.ReplaceAllString(s, "{number}")
	return truncate(s, maxMessageBytes)
}

// scrubPath keeps a path's words and replaces its values with {id}.
func scrubPath(p string) string {
	m := pathText.FindStringSubmatch(p)
	first, rest := m[1], m[2]
	if first == "" && assetPath.MatchString(rest) {
		return rest
	}
	if strings.ContainsAny(first, "0123456789") && !pathWord.MatchString(first) {
		first = "{id}"
	}
	segments := strings.Split(rest[1:], "/")
	for i, seg := range segments {
		if !pathWord.MatchString(seg) {
			segments[i] = "{id}"
		}
	}
	return first + "/" + strings.Join(segments, "/")
}

// quoteMate is what closes each quotation mark. A mark that only closes is
// its own: text can begin in the middle of a quotation.
var quoteMate = map[rune]rune{'"': '"', '\'': '\'', '`': '`', '«': '»', '»': '»', '“': '”', '”': '”', '„': '”', '‘': '’', '’': '’', '‹': '›', '›': '›'}

// cutQuotes takes out everything from the first quotation mark to the last,
// since quotes inside quotes, escaped or not, leave no pair to trust. What an
// engine quotes as a property's name ahead of the first is kept. With a mark
// left over, or a last one that opens a word, the quotation was cut off and
// goes to the end; so does all a JSON parse error quotes.
func cutQuotes(s string) string {
	var kept strings.Builder
	for {
		first, last, count := quoteMarks(s)
		if count == 0 {
			break
		}
		if loc := engineQuote.FindStringIndex(s); loc != nil && loc[0] < first && first < loc[1] {
			kept.WriteString(s[:loc[1]])
			s = s[loc[1]:]
			continue
		}
		if jsonError.MatchString(kept.String() + s) {
			s = s[:first] + "…"
			break
		}
		open, _ := utf8.DecodeRuneInString(s[first:])
		_, size := utf8.DecodeRuneInString(s[last:])
		tail := s[last+size:]
		if next, _ := utf8.DecodeRuneInString(tail); count%2 == 1 || wordRune(next) {
			tail = ""
		}
		s = s[:first] + string(open) + "…" + string(quoteMate[open]) + tail
		break
	}
	return kept.String() + s
}

// quoteMarks finds the first and the last quotation mark in s and counts
// them. An apostrophe between two letters ("can't", "O'Brien") is none.
func quoteMarks(s string) (first, last, count int) {
	prev := rune(-1)
	for i, r := range s {
		if _, ok := quoteMate[r]; ok {
			next, _ := utf8.DecodeRuneInString(s[i+utf8.RuneLen(r):])
			if (r != '\'' && r != '’') || !wordRune(prev) || !wordRune(next) {
				if count == 0 {
					first = i
				}
				last = i
				count++
			}
		}
		prev = r
	}
	return first, last, count
}

func wordRune(r rune) bool {
	return r != utf8.RuneError && (unicode.IsLetter(r) || unicode.IsNumber(r) || r == '_')
}

// cleanText is s as valid UTF-8 on one line, with single spaces: every
// control, format (the bidirectional overrides among them) and
// line-separating character is a space, so no value can forge a log line or
// reorder how one reads, and no spacing hides a number. It is cut well past
// the cap first, so the expressions never see a long input.
func cleanText(s string) string {
	s = truncate(strings.ToValidUTF8(s, ""), 4*maxMessageBytes)
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp, unicode.Co) {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// scrubStack keeps the lines that are a frame as the shell writes one,
// "at name (/assets/file.js:line:column)", and drops every other.
func scrubStack(s string) string {
	var b strings.Builder
	for line := range strings.SplitSeq(s, "\n") {
		if len(line) > 320 || !frameShape.MatchString(line) {
			continue
		}
		if b.Len()+len(line)+1 > maxStackBytes {
			break
		}
		if b.Len() > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(line)
	}
	return b.String()
}

// wholeLines cuts s to at most limit bytes at the end of a line.
func wholeLines(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	return s[:max(strings.LastIndexByte(s[:limit+1], '\n'), 0)]
}

// shaped is s when shape admits it, else empty.
func shaped(s string, limit int, shape *regexp.Regexp) string {
	if len(s) > limit || !shape.MatchString(s) {
		return ""
	}
	return s
}

// truncate cuts s to at most limit bytes without splitting a character.
func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}

// browserFamily names the browser of a User-Agent header, and nothing more of
// it: the full header narrows a person down.
func browserFamily(ua string) string {
	for _, f := range []struct{ token, family string }{
		{"Edg", "edge"}, {"OPR/", "opera"}, {"SamsungBrowser/", "samsung"}, {"Firefox/", "firefox"}, {"FxiOS/", "firefox"},
		{"CriOS/", "chrome"}, {"Chrome/", "chrome"}, {"Safari/", "safari"},
	} {
		if strings.Contains(ua, f.token) {
			return f.family
		}
	}
	return "other"
}
