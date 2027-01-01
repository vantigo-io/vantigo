package management

import (
	"crypto/sha256"
	"crypto/subtle"
	"net/http"

	"github.com/vantigo-io/vantigo/server/internal/httpx"
)

// scope is what a token reaches, each scope including the ones below it.
type scope int

const (
	scopeNone  scope = iota
	scopeUsage       // the status and the usage (MANAGEMENT_USAGE_TOKEN)
	scopeAll         // every route (MANAGEMENT_TOKEN)
)

// guard holds the configured tokens as digests.
type guard struct {
	tokens []guardToken
}

type guardToken struct {
	digest [sha256.Size]byte
	scope  scope
}

func newGuard(tokens, usageTokens []string) guard {
	var g guard
	add := func(values []string, s scope) {
		for _, v := range values {
			// An empty token is no token: it must never match a request
			// that presents none.
			if v != "" {
				g.tokens = append(g.tokens, guardToken{sha256.Sum256([]byte(v)), s})
			}
		}
	}
	add(tokens, scopeAll)
	add(usageTokens, scopeUsage)
	return g
}

// scopeOf is what the request's "Authorization: Bearer <token>" reaches.
// Digests are compared in constant time and every token is compared every
// time, so neither a token's length, its content nor which of them matched
// leaks through timing.
func (g guard) scopeOf(r *http.Request) scope {
	presented, ok := bearerToken(r.Header.Get("Authorization"))
	digest := sha256.Sum256([]byte(presented))
	found := scopeNone
	for _, t := range g.tokens {
		match := subtle.ConstantTimeCompare(digest[:], t.digest[:])
		found = max(found, scope(subtle.ConstantTimeSelect(match, int(t.scope), int(scopeNone))))
	}
	if !ok || presented == "" {
		return scopeNone
	}
	return found
}

// admit serves next to a token that reaches need. No token, or an unknown
// one, is 401; a usage token on a route it does not reach is 403, whether or
// not the route exists.
func (g guard) admit(need scope, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch have := g.scopeOf(r); {
		case have == scopeNone:
			w.Header().Set("WWW-Authenticate", "Bearer")
			httpx.WriteProblem(w, r, http.StatusUnauthorized, "A valid bearer token is required.")
		case have < need:
			httpx.WriteProblem(w, r, http.StatusForbidden, "This token reads the status and the usage only.")
		default:
			next.ServeHTTP(w, r)
		}
	})
}
