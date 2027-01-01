package identity

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"go.opentelemetry.io/otel/metric"

	"github.com/vantigo-io/vantigo/server/internal/config"
	"github.com/vantigo-io/vantigo/server/internal/contracts"
	"github.com/vantigo-io/vantigo/server/internal/db"
	"github.com/vantigo-io/vantigo/server/internal/httpx"
	"github.com/vantigo-io/vantigo/server/internal/identity/store"
	"github.com/vantigo-io/vantigo/server/internal/module"
	"github.com/vantigo-io/vantigo/server/internal/netguard"
	"github.com/vantigo-io/vantigo/server/internal/ratelimit"
	"github.com/vantigo-io/vantigo/server/internal/secrets"
	"github.com/vantigo-io/vantigo/server/internal/usage"
)

// maxActivityWriteInterval caps how long a session may go without its idle
// window sliding: last_seen_at is rewritten once it is min(idle/4, 5 min)
// old, not on every request (SV/SessionValidationService.cs:50, :204-208).
const maxActivityWriteInterval = 5 * time.Minute

// maxUserAgentLength is identity.sessions.user_agent's CHECK bound.
const maxUserAgentLength = 512

// Access is identity's contracts.Access. On every request it resolves the
// vantigo.session cookie to a row in identity.sessions and evaluates the
// operation's x-vantigo-access rule against that row and the user's current
// roles, so a revocation, a disable or a role change applies to the very
// next request.
type Access struct {
	cfg *config.Config
	q   *store.Queries
	// pool begins the transactions Access writes in itself: an operator
	// session it ends, with its audit.
	pool db.TxBeginner
	now  func() time.Time
	// sso is the single sign-on settings through their 20-second cache:
	// whether SCIM is on, its token digests, and the OIDC provider. The
	// server reads it too, and the import evicts it.
	sso *ssoSettingsReader
	// catalog is the composed permission catalog, which decides whether a
	// delegation's keys may be delegated. Compose builds it before any
	// module mounts, and identity's mount sets it here.
	catalog map[string]contracts.Permission
	// oidcHTTPClient is what workforce OIDC's discovery, key and token
	// requests go through; nil means a client with oidcHTTPTimeout. Only a
	// test sets it (SetOIDCHTTPClient), before the module mounts, to reach a
	// fake provider.
	oidcHTTPClient *http.Client
	// webhookResolver is what a webhook endpoint's save resolves its host
	// with (outgoing webhooks design W11); nil means net.DefaultResolver.
	// Only a test sets it (SetWebhookResolver), so no test touches DNS.
	webhookResolver netguard.Resolver
	// webhookNet is what the webhook sender resolves, dials and trusts with;
	// nil means the process's guarded transport. Only a test sets it, and
	// every send still goes through netguard (webhookNetwork).
	webhookNet *webhookNetwork
	// ai is the Owner's choice of model per AI task through its cache
	// (ai_models.go). The AIModels slot hands it to the platform AI client and
	// the settings endpoints read and evict the same one, so a save is in
	// effect at once in this process. It is built on first use, from the Deps
	// of whichever of the two asks first.
	ai     *aiModels
	aiOnce sync.Once
	// log takes the warnings a request is not failed for, such as an API
	// key's use that could not be recorded; nil discards them.
	log *slog.Logger
	// dbPool is the pool the API request log's writer takes its connections
	// from, and requests the writer while it runs (StartRequestLog); nil
	// before it starts and after it stops, when Record keeps nothing.
	dbPool   *pgxpool.Pool
	requests atomic.Pointer[apiRequestLog]
	// box seals the answers the Idempotency-Key store keeps (idempotency.go).
	box *secrets.Box
	// brandNet is what the brand logo import resolves and dials with; nil
	// means the process's guarded transport. Only a test sets it.
	brandNet *webhookNetwork
	// brandAssets is the embedded frontend build a same-origin APP_LOGO_URL
	// path is read from (UseBrandAssets); nil means there is none to read.
	brandAssets fs.FS
	// brandMP is the meter provider the brand counters are built on; nil
	// means the global one. Only a test sets it.
	brandMP   metric.MeterProvider
	brandOnce sync.Once
	brandMtr  *brandMetrics
	// oauthNet is what a client metadata document's fetch resolves, dials and
	// trusts with (OAuth connections design A2); nil means the process's
	// guarded transport. Only a test sets it (UseOAuthNetwork).
	oauthNet   *oauthNetwork
	oauthOnce  sync.Once
	oauthFetch *oauthFetcher
	// revalidations are the client document revalidations running in the
	// background (oauth_revalidate.go); revalidating holds the client hosts
	// each runs for, at most one each.
	revalidations  sync.WaitGroup
	revalidatingMu sync.Mutex
	revalidating   map[string]bool
	// limiter counts the token endpoint's requests per client address (C15).
	limiter *ratelimit.Limiter
	// usage counts the people active, the seats and the integrations'
	// requests (usage.go); nil counts nothing.
	usage *usage.Meter
}

// UseBrandAssets gives the brand logo import the application's own files, the
// embedded frontend build: a same-origin APP_LOGO_URL path such as /logo.png
// is read from them in process, not fetched from this server's address.
func (a *Access) UseBrandAssets(assets fs.FS) { a.brandAssets = assets }

// brandMetricsFor is the one set of brand counters of this Access.
func (a *Access) brandMetricsFor() *brandMetrics {
	a.brandOnce.Do(func() { a.brandMtr = newBrandMetrics(a.brandMP) })
	return a.brandMtr
}

// aiModelsFor is the one resolver of this Access, built over d the first time.
func (a *Access) aiModelsFor(d module.Deps) *aiModels {
	a.aiOnce.Do(func() { a.ai = newAIModels(d) })
	return a.ai
}

var _ contracts.Access = (*Access)(nil)

// NewAccess returns identity's Access over d's configuration, pool, clock
// and secrets box. It is built from Deps and then put into them:
//
//	deps := module.Deps{...}
//	a := identity.NewAccess(deps)
//	deps.Access = a
//	handler, err := module.Compose(deps, identity.Module(a))
func NewAccess(d module.Deps) *Access {
	return &Access{cfg: d.Config, q: store.New(d.Pool), pool: d.Pool, now: d.Clock, sso: newSSOSettingsReader(d.Pool, d.Clock, d.Secrets), log: d.Logger, dbPool: d.Pool, box: d.Secrets, limiter: d.Limiter, usage: d.Usage}
}

// Check evaluates rule for r. The scim rule admits a request that presents
// the SCIM bearer token (scimBearer, scimTokenValid), with a principal that
// names no user, and answers ErrUnauthenticated otherwise. Every other rule
// first resolves the session; anonymous admits a request without one and
// returns the caller when there is one. Any other rule answers
// ErrUnauthenticated without a live session and ErrForbidden when the
// session's user fails a requirement.
//
// A compound rule requires every name it lists, for policies and permissions
// alike. The contract's "+" stands for .NET's stacked RequireAuthorization
// calls: the /owner group's Owner policy plus each endpoint's
// OwnerManagement (EA/AuthAccountEndpoints.cs:22-27), or an endpoint's
// several RequirePermission calls
// (apps/products/backend/Products.Module/Endpoints/ProductsEndpoints.cs:16-21).
// ASP.NET Core authorizes such an endpoint only when every one of its
// policies succeeds.
//
// A request that presents an integration's API key (Authorization: Bearer
// vtg_…) is resolved by checkAPIKey, and one that presents an OAuth access
// token (Bearer vta_…) by checkConnection; no cookie is read for either.
//
// A request whose context carries a grant (contracts.WithGrant, set only by
// the operations dispatcher, never from a header or a cookie) is resolved by
// checkGrant, for an assistant grant, or checkAgentGrant, for an agent grant,
// instead, and no cookie is read. A grant of a kind this method does not know
// is no caller at all.
func (a *Access) Check(r *http.Request, rule contracts.Rule) (contracts.Principal, error) {
	if ref, ok := contracts.GrantFrom(r.Context()); ok {
		switch ref.Kind {
		case contracts.GrantAssistant:
			return a.checkGrant(r.Context(), ref.ID, rule)
		case contracts.GrantAgent:
			return a.checkAgentGrant(r.Context(), ref.ID, rule)
		default:
			return contracts.Principal{}, contracts.ErrUnauthenticated
		}
	}
	if rule.Kind == contracts.RuleSCIM {
		token, ok := scimBearer(r)
		if !ok {
			return contracts.Principal{}, contracts.ErrUnauthenticated
		}
		valid, err := a.scimTokenValid(r.Context(), token, a.now())
		if err != nil {
			return contracts.Principal{}, err
		}
		if !valid {
			return contracts.Principal{}, contracts.ErrUnauthenticated
		}
		return contracts.Principal{SCIM: true}, nil
	}

	ctx := r.Context()
	now := a.now()
	// An API key takes precedence too (API access design K16): a request
	// whose one Authorization header is Bearer vtg_… is judged as the key's
	// only, and no session cookie it also carries is read. Several
	// Authorization headers are no caller at all, whatever they say, so a
	// key is never judged ambiguously.
	if auth := r.Header.Values("Authorization"); len(auth) > 1 {
		return contracts.Principal{}, contracts.ErrUnauthenticated
	} else if len(auth) == 1 {
		if key, ok := apiKeyFrom(auth[0]); ok {
			return a.checkAPIKey(ctx, r, rule, key, now)
		}
		// An OAuth access token is judged the same way, as its connection's
		// alone (OAuth connections design A15): never by the cookie.
		if token, ok := bearerWithPrefix(auth[0], accessTokenPrefix); ok {
			return a.checkConnection(ctx, r, rule, token, now)
		}
	}
	// Station credentials take precedence: a request presenting an operator
	// token is judged as a station's only, never by a session cookie it also
	// carries (manufacturing phase 2 M134).
	if isStationRequest(r) {
		return a.checkStation(ctx, r, rule, now)
	}
	s, ok, err := a.authenticate(ctx, r, now)
	if err != nil {
		return contracts.Principal{}, err
	}
	if !ok {
		if rule.Kind == contracts.RuleAnonymous {
			return contracts.Principal{}, nil
		}
		return contracts.Principal{}, contracts.ErrUnauthenticated
	}
	return a.evaluate(ctx, sessionPrincipal(s), sessionSubject(s), rule, now)
}

// subject is who a rule is evaluated for: a user, the roles they hold and the
// state the predicates read — and whether the way they came in verified a
// second factor. A person's subject is their live session's (sessionSubject);
// an agent's is its user's alone (checkAgentGrant), with no session behind it.
type subject struct {
	userID      uuid.UUID
	roles       []string
	disabled    bool
	lockoutEnd  *time.Time
	mfaVerified bool
	// apiKey marks an integration's API key (checkAPIKey): permitted refuses
	// it every key in contracts.APINever, and, when narrowed is set, every
	// key its narrowing does not list.
	apiKey    bool
	narrowed  bool
	narrowing []string
}

// sessionSubject is the subject a live session is.
func sessionSubject(s store.GetSessionByTokenHashRow) subject {
	return subject{
		userID:      s.UserID,
		roles:       s.RoleNames,
		disabled:    s.IsDisabled,
		lockoutEnd:  s.LockoutEnd,
		mfaVerified: s.MfaVerifiedAt != nil,
	}
}

// sessionPrincipal is the caller a live session is.
func sessionPrincipal(s store.GetSessionByTokenHashRow) contracts.Principal {
	return contracts.Principal{
		UserID:      s.UserID,
		SessionID:   s.ID,
		Roles:       orderRoles(s.RoleNames),
		MFAVerified: s.MfaVerifiedAt != nil,
	}
}

// evaluate decides rule for the subject sub, whose caller is p, and returns p
// when it is met. Check evaluates a cookie's session with it, checkGrant an
// assistant grant's, so a grant is held to exactly the rule the session itself
// would be, and checkAgentGrant an agent's.
func (a *Access) evaluate(ctx context.Context, p contracts.Principal, sub subject, rule contracts.Rule, now time.Time) (contracts.Principal, error) {
	switch rule.Kind {
	case contracts.RuleAnonymous, contracts.RuleSession:
		return p, nil
	case contracts.RulePolicy:
		if len(rule.Names) == 0 {
			return contracts.Principal{}, contracts.ErrForbidden // ParseRule admits no empty rule; fail closed regardless
		}
		for _, name := range rule.Names {
			ok, err := a.policySatisfied(ctx, name, sub, now)
			if err != nil {
				return contracts.Principal{}, err
			}
			if !ok {
				return contracts.Principal{}, contracts.ErrForbidden
			}
		}
		return p, nil
	case contracts.RulePermission:
		if len(rule.Names) == 0 {
			return contracts.Principal{}, contracts.ErrForbidden // as for policies: an empty rule grants nothing
		}
		allowed, err := a.permitted(ctx, sub, rule.Names, now)
		if err != nil {
			return contracts.Principal{}, err
		}
		if !allowed {
			return contracts.Principal{}, contracts.ErrForbidden
		}
		return p, nil
	default:
		return contracts.Principal{}, contracts.ErrForbidden
	}
}

// Reject answers a failed Check: an API key's refusal with its own code
// (rejectAPIKey), a station's refusal with its own status and
// code (station_unknown, operator_session_ended, station_has_session,
// station_scope), 403 forbidden when the caller is signed in
// but a requirement failed, else 401 unauthenticated, both as
// AuthErrorResponse, as .NET's cookie events answer every module
// (EA/AuthServiceCollectionExtensions.cs:114-125). A 401 to a request that
// presented a session cookie also clears the cookie, as .NET signs a
// rejected cookie out (SV/SessionValidationService.cs:194-199). A scim rule
// answers with the SCIM 401 body.
func (a *Access) Reject(w http.ResponseWriter, r *http.Request, rule contracts.Rule, err error) {
	if rule.Kind == contracts.RuleSCIM {
		scimUnauthorized(w)
		return
	}
	// An API key's refusal is the key's (API access design K18, K19): its own
	// code, WWW-Authenticate on a 401, and the session cookie a browser on
	// the reference may also hold is left alone.
	if isAPIKeyRequest(r) {
		rejectAPIKey(w, err)
		return
	}
	// An access token's refusal is its connection's (OAuth connections
	// design C21, A15): the session cookie is left alone too.
	if isConnectionRequest(r) {
		a.rejectConnection(w, err)
		return
	}
	var station *stationRefusal
	if errors.As(err, &station) {
		authError(w, station.status, station.code, station.message, nil)
		return
	}
	if errors.Is(err, contracts.ErrStationScope) {
		authError(w, http.StatusForbidden, "station_scope", stationScopeMessage, nil)
		return
	}
	if errors.Is(err, contracts.ErrForbidden) {
		authError(w, http.StatusForbidden, "forbidden", forbiddenMessage, nil)
		return
	}
	// A station request's 401 is about the station's credentials, never the
	// session cookie the browser may also hold.
	if _, ok := sessionTokenFrom(r); ok && !isStationRequest(r) {
		a.clearSessionCookie(w)
	}
	authError(w, http.StatusUnauthorized, "unauthenticated", unauthenticatedMessage, nil)
}

// UserHolds reports whether userID holds every key at the clock's now, for a
// read made on the user's behalf with no request behind it — the calendar
// feed, whose token has named the person (calendar feed design D5). First the
// person must be one who may act at all (UserMayAct): the user predicates a
// session is resolved under — not disabled, not pending (invited and never
// signed in, so nothing can have been handed a token on their behalf), and
// while SCIM is on not deactivated by the directory unless they hold
// Owner — and not locked out, as permitted requires; a user who does not
// exist may not. Then the Owner role, and EffectivePermissionForUser per key.
// One query carries the person's predicates so they cannot drift from the
// session's: a token outlives nothing a session would not. businessSatisfied
// is not applied: holding an Owner to MFA is a rule about a session, which
// signed in with a second factor or did not, and here there is none. No key
// at all is false, as an empty permission rule is for Check. Any failure to
// read is an error, never a false.
func (a *Access) UserHolds(ctx context.Context, userID uuid.UUID, keys ...string) (bool, error) {
	if len(keys) == 0 {
		return false, nil
	}
	sso, err := a.sso.get(ctx)
	if err != nil {
		return false, fmt.Errorf("identity: read whether the user may act: %w", err)
	}
	return userHoldsOn(ctx, a.q, sso.SCIM != nil, userID, a.now(), keys...)
}

// userHoldsOn is UserHolds on q at now, for a caller that already holds a
// transaction (an operator's sign-in, which must not wait for a second
// connection while it holds one) and has read whether SCIM is on.
func userHoldsOn(ctx context.Context, q *store.Queries, scimEnabled bool, userID uuid.UUID, now time.Time, keys ...string) (bool, error) {
	if len(keys) == 0 {
		return false, nil
	}
	mayAct, err := q.UserMayAct(ctx, store.UserMayActParams{UserID: userID, Now: now, ScimEnabled: scimEnabled})
	if err != nil {
		return false, fmt.Errorf("identity: read whether the user may act: %w", err)
	}
	if !mayAct {
		return false, nil
	}
	owner, err := q.UserHasRoleByName(ctx, store.UserHasRoleByNameParams{UserID: userID, Name: RoleOwner})
	if err != nil {
		return false, fmt.Errorf("identity: read user's roles: %w", err)
	}
	if owner {
		return true, nil
	}
	for _, key := range keys {
		ok, err := q.EffectivePermissionForUser(ctx, store.EffectivePermissionForUserParams{
			UserID:        userID,
			PermissionKey: key,
			Now:           now,
		})
		if err != nil {
			return false, fmt.Errorf("identity: check permission: %w", err)
		}
		if !ok {
			return false, nil
		}
	}
	return true, nil
}

// UserSatisfies reports whether userID meets rule at the clock's now, for a
// decision made on a person's authority with no request behind the question: a
// reviewer approving what an agent proposes (virtual employees design V20).
// The person must be one who may act (UserMayAct, as for UserHolds). A
// permission rule is UserHolds. A policy rule is each of its names decided for
// the user's roles as they stand: ActiveAccount and Business are met by anyone
// who may act (Business's second factor is a session's), Owner, OwnerManagement
// and SystemAdmin need their role, and AuthorizationManagement the Owner role or
// an active delegation. A second factor is never assumed, so a name that
// requires one is not met while owners are required to use it. A session rule is
// met by anyone who may act, an anonymous one by anyone, and a SCIM rule by no
// one. Any failure to read is an error, never a false.
func (a *Access) UserSatisfies(ctx context.Context, userID uuid.UUID, rule contracts.Rule) (bool, error) {
	switch rule.Kind {
	case contracts.RuleAnonymous:
		return true, nil
	case contracts.RulePermission:
		return a.UserHolds(ctx, userID, rule.Names...)
	case contracts.RuleSession, contracts.RulePolicy:
	default:
		return false, nil // a SCIM rule is a directory's, never a person's
	}
	now := a.now()
	sso, err := a.sso.get(ctx)
	if err != nil {
		return false, fmt.Errorf("identity: read whether the user may act: %w", err)
	}
	mayAct, err := a.q.UserMayAct(ctx, store.UserMayActParams{UserID: userID, Now: now, ScimEnabled: sso.SCIM != nil})
	if err != nil {
		return false, fmt.Errorf("identity: read whether the user may act: %w", err)
	}
	if !mayAct || rule.Kind == contracts.RuleSession {
		return mayAct, nil
	}
	if len(rule.Names) == 0 {
		return false, nil
	}
	u, err := a.q.GetAgentPrincipal(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("identity: read the user's roles: %w", err)
	}
	sub := subject{userID: userID, roles: orderRoles(u.RoleNames), disabled: u.IsDisabled, lockoutEnd: u.LockoutEnd}
	for _, name := range rule.Names {
		var ok bool
		switch name {
		case "ActiveAccount", "Business":
			ok = true // the user may act; Business's second factor is a session's
		default:
			if ok, err = a.policySatisfied(ctx, name, sub, now); err != nil {
				return false, err
			}
		}
		if !ok {
			return false, nil
		}
	}
	return true, nil
}

// SessionLive reports whether the session sessionID is live at the clock's
// now and whose it is, through GetSessionByID, which rejects every state
// GetSessionByTokenHash rejects. It never slides the idle window: the live
// hub asks it every 60 seconds of an open socket (live design L11), and a
// read that slid would keep a hidden tab's session alive for ever.
func (a *Access) SessionLive(ctx context.Context, sessionID uuid.UUID) (uuid.UUID, bool, error) {
	sso, err := a.sso.get(ctx)
	if err != nil {
		return uuid.Nil, false, fmt.Errorf("identity: read whether the session is live: %w", err)
	}
	bounds := a.cfg.Sessions
	row, err := a.q.GetSessionByID(ctx, store.GetSessionByIDParams{
		ID:                 sessionID,
		ScimEnabled:        sso.SCIM != nil,
		Now:                a.now(),
		Idle:               interval(bounds.Idle),
		PrivilegedIdle:     interval(bounds.PrivilegedIdle),
		Absolute:           interval(bounds.Absolute),
		PrivilegedAbsolute: interval(bounds.PrivilegedAbsolute),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, false, nil
	}
	if err != nil {
		return uuid.Nil, false, fmt.Errorf("identity: read whether the session is live: %w", err)
	}
	return row.UserID, true, nil
}

// authenticate resolves r's session cookie at now. It reports false, with no
// error, when there is no cookie or its session is not (or no longer) live;
// GetSessionByTokenHash lists everything that ends a session. A live
// session's idle window slides once the session has been idle for
// min(idle/4, 5 min), with idle the bound that applies to the user right now
// (SV/SessionValidationService.cs:107-111).
func (a *Access) authenticate(ctx context.Context, r *http.Request, now time.Time) (store.GetSessionByTokenHashRow, bool, error) {
	s, ok, err := a.liveSession(ctx, r, now)
	if err != nil || !ok {
		return store.GetSessionByTokenHashRow{}, false, err
	}
	if err := a.slide(ctx, s, now); err != nil {
		return store.GetSessionByTokenHashRow{}, false, err
	}
	// A locked-out person keeps the session they have but is no seat (KR43).
	if s.LockoutEnd == nil || !s.LockoutEnd.After(now) {
		a.usage.Active(ctx, s.UserID)
	}
	return s, true, nil
}

// SessionUser is the person whose live session cookie r carries. Like
// SessionLive and unlike Check it never slides the idle window: it is for the
// browser error reports (srv/browsertelemetry), which a page sends by itself,
// and for the same reason it does not count the person as active (KR43).
// An API key, a station and a grant are nobody here.
func (a *Access) SessionUser(r *http.Request) (uuid.UUID, bool, error) {
	s, ok, err := a.liveSession(r.Context(), r, a.now())
	return s.UserID, ok, err
}

// liveSession is authenticate without the slide and without counting the person
// as active.
func (a *Access) liveSession(ctx context.Context, r *http.Request, now time.Time) (store.GetSessionByTokenHashRow, bool, error) {
	var none store.GetSessionByTokenHashRow
	raw, ok := sessionTokenFrom(r)
	if !ok {
		return none, false, nil
	}
	hash, ok := parseToken(raw)
	if !ok {
		return none, false, nil
	}

	sso, err := a.sso.get(ctx)
	if err != nil {
		return none, false, fmt.Errorf("identity: resolve session: %w", err)
	}
	bounds := a.cfg.Sessions
	s, err := a.q.GetSessionByTokenHash(ctx, store.GetSessionByTokenHashParams{
		TokenHash:          hash,
		ScimEnabled:        sso.SCIM != nil,
		Now:                now,
		Idle:               interval(bounds.Idle),
		PrivilegedIdle:     interval(bounds.PrivilegedIdle),
		Absolute:           interval(bounds.Absolute),
		PrivilegedAbsolute: interval(bounds.PrivilegedAbsolute),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return none, false, nil
	}
	if err != nil {
		return none, false, fmt.Errorf("identity: resolve session: %w", err)
	}
	return s, true, nil
}

// slide slides a live session's idle window once the session has been idle for
// min(idle/4, 5 min), with idle the bound that applies to the user right now.
func (a *Access) slide(ctx context.Context, s store.GetSessionByTokenHashRow, now time.Time) error {
	idle := a.cfg.Sessions.Idle
	if s.Privileged {
		idle = a.cfg.Sessions.PrivilegedIdle
	}
	if now.Sub(s.LastSeenAt) >= min(idle/4, maxActivityWriteInterval) {
		if err := a.q.TouchSession(ctx, store.TouchSessionParams{ID: s.ID, Now: now}); err != nil {
			return fmt.Errorf("identity: slide session: %w", err)
		}
	}
	return nil
}

func interval(d time.Duration) pgtype.Interval {
	return pgtype.Interval{Microseconds: d.Microseconds(), Valid: true}
}

// policySatisfied evaluates one name of a policy: rule for the subject
// sub, with the requirements each .NET policy carries
// (EA/AuthServiceCollectionExtensions.cs:281-304). Roles are the user's
// current ones, read with the session, where .NET read them from a cookie
// principal refreshed every 15 minutes.
func (a *Access) policySatisfied(ctx context.Context, name string, sub subject, now time.Time) (bool, error) {
	// ActiveAccountRequirement checks IsDisabled only, not lockout or SCIM
	// state (EA/AuthAuthorization.cs:44-45). Session validation already
	// refused a disabled user; it is spelled out so each policy reads as
	// its .NET definition.
	active := !sub.disabled
	switch name {
	case "ActiveAccount":
		return active, nil
	case "Owner", "OwnerManagement":
		// Two names, one definition: role Owner + ActiveAccount + MFA (:294-298).
		return hasRole(sub, RoleOwner) && active && a.mfaSatisfied(sub), nil
	case "SystemAdmin":
		return hasRole(sub, RoleSystemAdmin) && active && a.mfaSatisfied(sub), nil
	case "AuthorizationManagement":
		// ActiveAccount + MFA + AuthorizationManagementRequirement (:301-303).
		// The MFA requirement binds a delegate as it binds an Owner.
		if !active || !a.mfaSatisfied(sub) {
			return false, nil
		}
		return a.managesAuthorization(ctx, sub, now)
	case "Business":
		// ActiveAccount + BusinessAccessRequirement (:299-300).
		return active && a.businessSatisfied(sub), nil
	default:
		return false, nil // ParseRule admits no other name; fail closed regardless
	}
}

// managesAuthorization is AuthorizationManagementHandler
// (EA/AuthAuthorization.cs:104-174), evaluated afresh on every request with
// no cache: the user holds Owner (:115-125), or holds a delegation active at
// now that is valid (:127-173), one whose stewarded roles all exist and are
// custom and whose keys the catalog all lets be delegated (loadScopes). A
// revoked, expired or malformed delegation is refused at the very next
// request.
func (a *Access) managesAuthorization(ctx context.Context, sub subject, now time.Time) (bool, error) {
	if hasRole(sub, RoleOwner) {
		return true, nil
	}
	scopes, err := activeScopes(ctx, a.q, a.catalog, sub.userID, now)
	if err != nil {
		return false, err
	}
	return len(scopes) > 0, nil
}

// mfaSatisfied is MfaAuthenticatedRequirement (EA/AuthAuthorization.cs:80-97):
// met while owners are not required to use MFA, or when this session's
// sign-in verified a second factor. It binds every caller of a policy that
// carries it (SystemAdmins and delegates too), not only Owners.
func (a *Access) mfaSatisfied(sub subject) bool {
	return !a.cfg.OwnersRequireMFA || sub.mfaVerified
}

// businessSatisfied is BusinessAccessRequirement
// (EA/AuthAuthorization.cs:52-78): only an Owner is ever held to MFA here,
// and only while owners are required to use it.
func (a *Access) businessSatisfied(sub subject) bool {
	return !hasRole(sub, RoleOwner) || a.mfaSatisfied(sub)
}

// permitted evaluates a permission: rule's keys for the subject sub.
// Every .NET permission policy is PermissionRequirement + ActiveAccount +
// Business (AZ/PermissionAuthorization.cs:36). The handler denies a
// disabled or locked-out user (:56-61), then allows an Owner every key
// without consulting the permission table (:70-74); anyone else needs each
// key through an effective role (EffectivePermissionForUser). A key missing
// from the catalog (:48-49) never gets here: the router refuses to mount it.
func (a *Access) permitted(ctx context.Context, sub subject, keys []string, now time.Time) (bool, error) {
	if !isActive(sub.disabled, sub.lockoutEnd, now) || !a.businessSatisfied(sub) {
		return false, nil
	}
	// An API key never holds what APINever names, whatever its roles grant
	// (API access design K7, K51), nor a key its narrowing leaves out (K9).
	if sub.apiKey {
		for _, key := range keys {
			if a.apiNever(key) || (sub.narrowed && !slices.Contains(sub.narrowing, key)) {
				return false, nil
			}
		}
	}
	if hasRole(sub, RoleOwner) {
		return true, nil
	}
	for _, key := range keys {
		ok, err := a.q.EffectivePermissionForUser(ctx, store.EffectivePermissionForUserParams{
			UserID:        sub.userID,
			PermissionKey: key,
			Now:           now,
		})
		if err != nil {
			return false, fmt.Errorf("identity: check permission: %w", err)
		}
		if !ok {
			return false, nil
		}
	}
	return true, nil
}

func hasRole(sub subject, role string) bool {
	return slices.Contains(sub.roles, role)
}

// isLockedOut reports whether a lockout is in force at now
// (EA/AuthAccountState.cs:11-12).
func isLockedOut(lockoutEnd *time.Time, now time.Time) bool {
	return lockoutEnd != nil && lockoutEnd.After(now)
}

// isActive is .NET's AuthAccountState.IsActive (EA/AuthAccountState.cs:14-15):
// neither disabled nor locked out. It is one of .NET's three notions of
// "active" (inventory §15, item 3): the ActiveAccount policy ignores lockout,
// and session validation ignores lockout but rejects a SCIM-inactive
// non-Owner.
func isActive(disabled bool, lockoutEnd *time.Time, now time.Time) bool {
	return !disabled && !isLockedOut(lockoutEnd, now)
}

// createSession starts a new session for userID on tx and returns its token,
// which the caller hands to the browser with setSessionCookie. Every sign-in
// creates one, so a token planted before sign-in never becomes a session.
// mfa records that the sign-in verified a second factor (TOTP, a recovery
// code, a passkey); password-only sign-in passes false. persistent is
// rememberMe. Running on the caller's transaction means a sign-in that fails
// later leaves no session behind.
//
// Each sign-in also purges the user's dead sessions before creating the new
// one (PurgeDeadUserSessions: revoked, or past the standard absolute
// lifetime at now), so a user's rows stay bounded by the sessions that
// could still be valid, and a stamp rotation's revocation updates no long
// history. The purge runs in the same transaction as the insert only when
// the caller passes one: 2FA, passkey and invitation accept. Password
// login, OIDC and bootstrap pass the pool, so there the purge is a separate
// autocommit statement before the insert; that is harmless, since it only
// deletes dead rows.
func (a *Access) createSession(ctx context.Context, tx store.DBTX, userID uuid.UUID, persistent, mfa bool, r *http.Request) (token string, err error) {
	now := a.now()
	var mfaVerifiedAt *time.Time
	if mfa {
		mfaVerifiedAt = &now
	}
	var ip *string
	if v := httpx.ClientIP(r); v != "" {
		ip = &v
	}
	q := store.New(tx)
	if err := q.PurgeDeadUserSessions(ctx, store.PurgeDeadUserSessionsParams{
		UserID: userID, Now: now, Absolute: interval(a.cfg.Sessions.Absolute),
	}); err != nil {
		return "", fmt.Errorf("identity: purge dead sessions: %w", err)
	}
	raw, hash := newToken()
	if err := q.InsertSession(ctx, store.InsertSessionParams{
		ID:            uuid.New(),
		UserID:        userID,
		TokenHash:     hash,
		Persistent:    persistent,
		MfaVerifiedAt: mfaVerifiedAt,
		Now:           now,
		Ip:            ip,
		UserAgent:     userAgent(r),
	}); err != nil {
		return "", fmt.Errorf("identity: create session: %w", err)
	}
	return raw, nil
}

// userAgent is r's User-Agent as identity.sessions stores it: valid UTF-8,
// at most maxUserAgentLength characters, or nil when absent.
func userAgent(r *http.Request) *string {
	ua := strings.ToValidUTF8(r.UserAgent(), "")
	if ua == "" {
		return nil
	}
	if runes := []rune(ua); len(runes) > maxUserAgentLength {
		ua = string(runes[:maxUserAgentLength])
	}
	return &ua
}

// revokeOtherSessions ends every live session of userID except keep, the
// caller's own, which survives a change the user made themselves (spec
// *Sessions*, Revocation). q is the caller's transaction, so the revocation
// commits or rolls back with the change that caused it.
func (a *Access) revokeOtherSessions(ctx context.Context, q *store.Queries, userID, keep uuid.UUID) error {
	if err := q.RevokeUserSessionsExcept(ctx, store.RevokeUserSessionsExceptParams{UserID: userID, Keep: keep, Now: a.now()}); err != nil {
		return fmt.Errorf("identity: revoke other sessions: %w", err)
	}
	return a.signOutOperator(ctx, q, userID)
}

// signOutOperator ends the person's operator sessions at shared stations
// with their sessions (manufacturing phase 2 M136): whatever signs a person
// out everywhere — a password reset or change, a disable, signing out
// everywhere — signs them out at every station too, on the same transaction.
func (a *Access) signOutOperator(ctx context.Context, q *store.Queries, userID uuid.UUID) error {
	r, _ := contracts.RequestFrom(ctx)
	return endUserOperatorSessions(ctx, q, r, principalUser(ctx), userID, endSignedOut, a.now())
}

// revokeAllSessions ends every live session of userID, the caller's
// included, on the caller's transaction q.
func (a *Access) revokeAllSessions(ctx context.Context, q *store.Queries, userID uuid.UUID) error {
	if err := q.RevokeUserSessions(ctx, store.RevokeUserSessionsParams{UserID: userID, Now: a.now()}); err != nil {
		return fmt.Errorf("identity: revoke sessions: %w", err)
	}
	return a.signOutOperator(ctx, q, userID)
}

// rotateSecurityStamp does what rotating .NET's security stamp did beyond
// the cookie, on the caller's transaction q: it ends every live session of
// userID except keep, the caller's own (uuid.Nil keeps none), and spends
// every password-reset link the user holds, since .NET's reset tokens were
// bound to the stamp and died with it.
func (a *Access) rotateSecurityStamp(ctx context.Context, q *store.Queries, userID, keep uuid.UUID) error {
	var err error
	if keep == uuid.Nil {
		err = a.revokeAllSessions(ctx, q, userID)
	} else {
		err = a.revokeOtherSessions(ctx, q, userID, keep)
	}
	if err != nil {
		return err
	}
	if err := q.DeleteUserPasswordResetTokens(ctx, userID); err != nil {
		return fmt.Errorf("identity: spend reset links: %w", err)
	}
	return nil
}
