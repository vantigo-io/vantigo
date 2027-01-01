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
	jsonError  = regexp.MustCompile(`(?i)json`)
	urlText    = regexp.MustCompile("[A-Za-z][A-Za-z0-9+.-]*://[^\\s\"'`<>]+")
	assetPath  = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://[^/?#]+(?:/[A-Za-z0-9_.-]+)*?(/assets/[A-Za-z0-9_.-]{1,128})(?:[?#].*)?$`)
	queryText  = regexp.MustCompile(`\?\S*=\S*`)
	emailText  = regexp.MustCompile(`[^\s"'<>(),;:]+@[^\s"'<>(),;:]+`)
	quotedText = regexp.MustCompile("(\\(reading |\\(setting |\\(evaluating |access property |^|[^A-Za-z0-9_])(\"[^\"]*(?:\"|$)|'[^']*(?:'|$)|`[^`]*(?:`|$))")
	// identifier is a property, or the expression Safari names one by.
	identifier = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$.]{0,63}$`)
	uuidText   = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	numberText = regexp.MustCompile(`\+?[0-9](?:[ .-]?[0-9]){5,}`)
	tokenText  = regexp.MustCompile(`[A-Za-z0-9_+=-]{32,}`)
)

// scrubMessage is an error's message with everything in it that could have
// come from a person or a record taken out: what is quoted (an engine quotes
// the data it choked on) except a property's name, everything a JSON parse
// error quotes, addresses, e-mail addresses, query strings, long numbers,
// UUIDs and tokens. What is left is the words of whoever wrote the error.
func scrubMessage(s string) string {
	s = cleanText(s)
	if jsonError.MatchString(s) {
		if i := strings.IndexAny(s, "\"'`"); i >= 0 {
			s = s[:i] + "…"
		}
	}
	s = urlText.ReplaceAllStringFunc(s, func(u string) string {
		if m := assetPath.FindStringSubmatch(u); m != nil {
			return m[1]
		}
		return "{url}"
	})
	s = queryText.ReplaceAllString(s, "?{query}")
	s = emailText.ReplaceAllString(s, "{email}")
	s = quotedText.ReplaceAllStringFunc(s, func(q string) string {
		m := quotedText.FindStringSubmatch(q)
		prefix, quoted := m[1], m[2]
		if strings.HasSuffix(prefix, " ") && len(prefix) > 1 && len(quoted) > 2 && identifier.MatchString(quoted[1:len(quoted)-1]) {
			return q
		}
		return prefix + quoted[:1] + "…" + quoted[:1]
	})
	s = uuidText.ReplaceAllString(s, "{id}")
	s = tokenText.ReplaceAllString(s, "{token}")
	s = numberText.ReplaceAllString(s, "{number}")
	return truncate(strings.Join(strings.Fields(s), " "), maxMessageBytes)
}

// cleanText is s as valid UTF-8 on one line: every control, format (the
// bidirectional overrides among them) and line-separating character is a
// space, so no value can forge a log line or reorder how one reads. It is
// cut well past the cap first, so the expressions never see a long input.
func cleanText(s string) string {
	s = truncate(strings.ToValidUTF8(s, ""), 4*maxMessageBytes)
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp, unicode.Co) {
			return ' '
		}
		return r
	}, s)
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
