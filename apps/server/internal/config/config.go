// Package config loads and validates the process configuration from
// environment variables. It is parsed once at startup and reports every
// problem at once, so a misconfigured container fails its first boot with the
// complete list instead of one restart per mistake.
//
// Add new settings here, never by reading os.Getenv at a call site.
package config

import (
	"fmt"
	"log/slog"
	"net"
	"net/mail"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/vantigo-io/vantigo/server/internal/netguard"
	"github.com/vantigo-io/vantigo/server/internal/openapi"
)

// Env is the deployment environment. Only development relaxes anything.
type Env string

const (
	Production  Env = "production"
	Development Env = "development"
)

// Branding is the whitelabeling the SPA index document is templated with.
type Branding struct {
	Title        string
	LogoURL      string
	SupportEmail string
	SupportPhone string
	SupportURL   string
}

// SessionConfig bounds the application cookie session. The idle timeout is
// what the cookie itself enforces; the absolute lifetime is enforced on every
// validation so an actively used session cannot renew indefinitely.
// Privileged sessions (Owner, SystemAdmin) get the tighter pair of bounds.
type SessionConfig struct {
	Idle               time.Duration
	PrivilegedIdle     time.Duration
	Absolute           time.Duration
	PrivilegedAbsolute time.Duration
}

// MailConfig is where application mail (invitations, password resets) is
// sent. Driver "smtp" dials Host; driver "cloudflare" posts to Cloudflare
// Email Service's REST API for CloudflareAccountID with CloudflareAPIToken;
// driver "log" writes mail to the log instead of sending it, and is rejected
// outside development because those mails carry bearer links. From is the
// sender address for either sending driver.
type MailConfig struct {
	Driver   string // "smtp" | "cloudflare" | "log"
	Host     string
	Port     int
	Username string
	Password string
	From     string
	TLS      string // "implicit" | "starttls" | "none"

	CloudflareAccountID string
	CloudflareAPIToken  string
}

// OIDCConfig is the one startup-bound workforce OpenID Connect provider. A
// nil *OIDCConfig on Config means OIDC is disabled.
type OIDCConfig struct {
	Provider          string // "entra" | "google"
	Authority         string
	ClientID          string
	ClientSecret      string
	WorkloadTokenFile string
	AllowedDomains    []string
	DisplayName       string
}

// SCIMConfig is the static bearer credential for the SCIM endpoint. A nil
// *SCIMConfig on Config means SCIM is disabled. PreviousToken lets a token
// rotation overlap briefly instead of breaking every in-flight client at once.
type SCIMConfig struct {
	Token                  string
	PreviousToken          string
	PreviousTokenExpiresAt time.Time
}

// ManagementConfig enables the management listener: a second, private HTTP
// listener a control plane polls. A nil *ManagementConfig on Config means it
// is disabled. It is bearer-authenticated and has no host filter, so it must
// never be published or routed from the internet.
//
// Tokens reach every route and UsageTokens the status and the usage only
// (Kubernetes readiness design KR40). Each holds at most two values, either
// of which is accepted, so a token can be changed without downtime (KR41).
type ManagementConfig struct {
	Port        int
	Tokens      []string
	UsageTokens []string
}

// Config is the validated process configuration. Load populates every field;
// there is no partial state.
type Config struct {
	Env Env
	// DatabaseURL is the runtime connection (the least-privilege role).
	DatabaseURL string
	// MigrationsDatabaseURL is the connection `migrate` uses: the owner role
	// where a deployment separates the two, otherwise DatabaseURL.
	MigrationsDatabaseURL string
	// AppOrigin is APP_URL as scheme://host[:port], lower-case, no trailing slash.
	AppOrigin string
	// AppHostname is AppOrigin's host without port or IPv6 brackets.
	AppHostname string
	// BasePath is "" at the domain root, otherwise "/prefix" with no trailing slash.
	BasePath string
	// PublicBaseURL is PUBLIC_BASE_URL (payments port design D14): the https
	// URL the pay page is reachable at from the internet — PublicOrigin
	// followed by BasePath, no trailing slash — or "" when unset, and with it
	// pay links and webhooks are unavailable. Its path is BasePath, because
	// the SPA's index is rendered once for that base path and StripBasePath
	// strips only it.
	PublicBaseURL string
	// PublicOrigin is PublicBaseURL's scheme://host[:port], lower-case.
	PublicOrigin string
	// PublicHostname is PublicOrigin's host without port or IPv6 brackets.
	// When it differs from AppHostname the host filter admits it too and, on
	// it, the public host gate serves only the pay page's allowlist. It is
	// never AppHostname on another port: both compare host names without the
	// port, so the two could never be told apart.
	PublicHostname   string
	Port             int
	TrustedProxyHops int
	CSPReportOnly    bool
	ShutdownTimeout  time.Duration
	// ShutdownDrainDelay is SHUTDOWN_DRAIN_DELAY: how long, after the first
	// signal, the process keeps serving with readiness failing before it
	// closes the live sockets and starts the shutdown that SHUTDOWN_TIMEOUT
	// bounds. 0 (the default) starts it at once.
	ShutdownDrainDelay time.Duration
	// ClockMaxSkew is CLOCK_MAX_SKEW: an offset between this host's clock and
	// the database's above it logs a warning, at most once an hour.
	ClockMaxSkew time.Duration
	LogLevel     slog.Level
	Branding     Branding
	// TenantID is VANTIGO_TENANT_ID (Kubernetes readiness KR17): the slug
	// the operator gives this installation, equal to its namespace. It
	// becomes the vantigo.tenant.id resource attribute on every exported
	// signal and the tenant field on every stdout log line. Empty when unset.
	TenantID string
	// BrowserTelemetryEnabled is BROWSER_TELEMETRY_ENABLED (Kubernetes
	// readiness KR28): the web app reports its errors and failed requests to
	// the server, which logs them. Unset, it is on when logs are exported
	// over OTLP.
	BrowserTelemetryEnabled bool

	// AppSecret is the process-wide key material (CSRF tokens, cookie
	// signing, encryption of TOTP secrets). At least 32 bytes.
	AppSecret []byte
	Sessions  SessionConfig

	OwnersRequireMFA         bool
	OwnersAllowInsecureNoMFA bool
	MFAIssuer                string

	InvitationLifetime  time.Duration
	InvitationAcceptURL string
	PasswordResetURL    string

	Mail MailConfig
	OIDC *OIDCConfig
	SCIM *SCIMConfig
	// WorkloadTokenDir is OIDC_WORKLOAD_IDENTITY_TOKEN_DIR, cleaned: the
	// directory a workload identity token file saved on the Single sign-on
	// card must lie in. An Owner names the file; the deployment bounds
	// where on the filesystem the server will stat, open and read on their
	// word. See workloadTokenDir for the default.
	WorkloadTokenDir string

	// BootstrapOwnerEmail, when set, replaces the anonymous /setup bootstrap:
	// POST /identity/bootstrap is disabled and, while no Owner exists, startup
	// mails an Owner invitation to this address (BOOTSTRAP_OWNER_EMAIL).
	BootstrapOwnerEmail string

	// Management is the private management listener (MANAGEMENT_PORT, and
	// MANAGEMENT_TOKEN and MANAGEMENT_USAGE_TOKEN for its protected routes).
	// Nil disables it.
	Management *ManagementConfig

	TrustedProxyCIDRs []netip.Prefix

	// Modules are the business modules MODULES enables (trimmed, lower-cased
	// names from the known set). Identity is always mounted and never
	// appears here; module.Compose mounts only the modules this list enables
	// plus identity.
	Modules []string

	// WorkersInProcess is WORKERS_IN_PROCESS: whether api mode also runs
	// every enabled module's background workers in-process, alongside
	// serving. worker mode always runs them and server mode never does,
	// regardless of this setting (design §3.2). Defaults on, for the
	// single-container deployment shape; a deployment that splits api and
	// worker into separate replicas sets it to 0 on the api ones.
	WorkersInProcess bool

	// LiveEnabled is LIVE_ENABLED (live design L2): whether api and server
	// mode serve the live endpoint, GET /api/v1/live. Defaults on; off, the
	// endpoint answers 404 and every screen keeps its fallback polling.
	LiveEnabled bool
	// MCPEnabled is MCP_ENABLED (MCP server design M4): whether api and server
	// mode serve the MCP endpoint, POST /api/mcp. Defaults on; off, the path
	// answers the 404 every unknown API path does, whatever an integration's
	// MCP setting says.
	MCPEnabled bool
	// IdempotencyEnabled is IDEMPOTENCY_ENABLED (idempotency design I9, I21):
	// whether the router honours an Idempotency-Key on the creating POSTs it
	// covers, and whether identity's worker prunes the stored keys. Defaults
	// on; off, the header is ignored everywhere (the operations that declare
	// their own keep theirs) and nothing is stored.
	IdempotencyEnabled bool
	// OAuthEnabled is OAUTH_ENABLED (OAuth connections design C24, A24):
	// whether api and server mode let an MCP client or app connect by
	// signing in — the discovery documents, the token endpoint, the consent
	// page's operations and the access tokens they issue. Defaults on; off,
	// every one of them answers 404, an access token is refused 401, and the
	// connections already made are kept.
	OAuthEnabled bool
	// OAuthIssuer is the authorization server's issuer (C12, A12): AppOrigin
	// with a default port dropped, then BasePath, no trailing slash.
	OAuthIssuer string
	// OAuthResource is the protected resource an access token is for (C5):
	// OAuthIssuer followed by /api/mcp.
	OAuthResource string
	// OAuthResourceMetadata is the URL of the protected resource's metadata
	// (C21, A13): the host-root well-known form, suffixed with the resource's
	// path, which every WWW-Authenticate challenge names.
	OAuthResourceMetadata string
	// LiveDatabaseURL is LIVE_DATABASE_URL (live design L7): the connection
	// the live hub's two dedicated connections (the listener and the presence
	// publisher) open, for a deployment whose DATABASE_URL goes through a
	// transaction-mode pooler, where LISTEN does not work. Empty when unset;
	// the hub then uses DatabaseURL.
	LiveDatabaseURL string

	// BrregBaseURL is the origin the customers module's Brreg lookup client
	// calls (BRREG_BASE_URL, customers inventory §5, CFG/BrregLookupOptions.cs:11);
	// no trailing slash. The module's only outbound HTTP dependency.
	BrregBaseURL string
	// BrregTimeout bounds one lookup end to end, retries included
	// (BRREG_TIMEOUT); .NET's total-request timeout.
	BrregTimeout time.Duration

	// AccountingSaftImportMaxBytes is the largest SAF-T file Accounting's
	// import takes (ACCOUNTING_SAFT_IMPORT_MAX_BYTES, default 512 MiB, from 1
	// MiB to 4 GiB): the file a company brings from another system to set
	// up its books (accounting design A25).
	AccountingSaftImportMaxBytes int64
	// AccountingSaftSplitBytes is the size past which a SAF-T export is
	// split by period into parts, each a valid file alone
	// (ACCOUNTING_SAFT_SPLIT_BYTES, default 2 000 000 000 — Skatteetaten
	// takes files of up to 2 GB — at least 1024, so a test can force a
	// split; accounting design A24).
	AccountingSaftSplitBytes int64
	// AccountingSaftExportRetentionDays is how many days a SAF-T export's
	// files are kept after it is written (ACCOUNTING_SAFT_EXPORT_RETENTION_DAYS,
	// default 90, 0 keeps them): they carry personal data, and the worker
	// deletes them after it; the export's record and hash stay.
	AccountingSaftExportRetentionDays int

	// PeppolLookupEnabled is the on/off switch for the customers module's
	// Peppol lookup (PEPPOL_LOOKUP_ENABLED, can-this-customer-receive-EHF
	// design D3, D5), default on. false answers the operation 503 without
	// ever consulting Deps.PeppolLookup or building the real client.
	PeppolLookupEnabled bool
	// PeppolSMLZone is the SML zone a lookup hashes a participant identifier
	// into (PEPPOL_SML_ZONE, internal/peppol.Options.Zone's own doc: "a
	// hard-coded default in this package would be a second place for it to
	// be wrong"), default the production network
	// (participant.sml.prod.tech.peppol.org); the test network is
	// participant.sml.test.tech.peppol.org.
	PeppolSMLZone string
	// PeppolDNSServer is the host:port of a resolver the Peppol client uses
	// instead of the server's own name servers (PEPPOL_DNS_SERVER), empty by
	// default (meaning /etc/resolv.conf).
	PeppolDNSServer string
	// PeppolTimeout bounds one Peppol lookup end to end, DNS and SMP together
	// (PEPPOL_TIMEOUT), default 10s.
	PeppolTimeout time.Duration

	// CustomersRegistryFeedEnabled is the on/off switch for the customers
	// module's Brreg update-feed worker (CUSTOMERS_REGISTRY_FEED_ENABLED,
	// registry workers design D7). Default ON: the worker is what keeps a
	// registry record, the dashboard's attention list and the billing warnings
	// from going quietly stale, so an installation that says nothing gets it.
	// A 0 means the worker is never handed to the runner at all, so no
	// scheduled request is made to Brreg.
	CustomersRegistryFeedEnabled bool
	// CustomersRegistryFeedPoll is how often that worker runs a cycle
	// (CUSTOMERS_REGISTRY_FEED_POLL, default 15 minutes). The feed is one small
	// request per poll, so this is about how soon a change is noticed rather
	// than about load.
	CustomersRegistryFeedPoll time.Duration
	// CustomersPeppolRecheckEnabled is the on/off switch for the Peppol
	// re-check worker (CUSTOMERS_PEPPOL_RECHECK_ENABLED, design D6, D7).
	// Effective only alongside PeppolLookupEnabled: with the lookup itself off
	// there is no network to ask, and the worker is not started either way.
	CustomersPeppolRecheckEnabled bool
	// CustomersPeppolRecheckPoll is how often that worker runs a cycle
	// (CUSTOMERS_PEPPOL_RECHECK_POLL, default 24 hours). A Peppol registration
	// is not a thing that changes hourly, and each cycle is up to a hundred
	// network lookups.
	CustomersPeppolRecheckPoll time.Duration
	// CustomersPeppolRecheckAge is how old a stored lookup must be before the
	// worker asks again (CUSTOMERS_PEPPOL_RECHECK_AGE, default 720 hours — 30
	// days). It is deliberately a duration rather than a day count, so an
	// installation can shorten it to something a test or a pilot can observe.
	CustomersPeppolRecheckAge time.Duration
	// IdentityIntegrationsWorkerEnabled is the on/off switch for identity's API keys
	// worker, identity.api-keys (IDENTITY_API_KEYS_ENABLED, API access design
	// K15): it audits each key's expiry once and deletes a key's row 90 days
	// after it expired. Default ON, like the other housekeeping workers; a 0
	// means the worker is never handed to the runner, and an expired key is
	// still refused, only not audited or deleted.
	IdentityIntegrationsWorkerEnabled bool
	// IdentityIntegrationsWorkerPoll is how often that worker runs a cycle
	// (IDENTITY_API_KEYS_POLL, default 1 hour).
	IdentityIntegrationsWorkerPoll time.Duration
	// IdentityWebhooksEnabled is the on/off switch for identity's webhook
	// sender, identity.webhook-sender (IDENTITY_WEBHOOKS_ENABLED, outgoing
	// webhooks design W15, W29): it sends what the fan-out queued, retries,
	// disables a failing endpoint and expires and prunes deliveries. Default
	// ON. A 0 means the worker is never handed to the runner: events are still
	// queued for the endpoints, nothing is sent, and a delivery still pending
	// after 3 days expires once the worker runs again. It is independent of
	// the API keys worker's switch.
	IdentityWebhooksEnabled bool
	// IdentityWebhooksPoll is how often the sender claims due deliveries
	// (IDENTITY_WEBHOOKS_POLL, default 2 seconds).
	IdentityWebhooksPoll time.Duration
	// CustomersAnonymisationEnabled is the on/off switch for the customers
	// module's anonymisation worker (CUSTOMERS_ANONYMISATION_ENABLED,
	// customers GDPR design D4). Default ON, like the registry workers, and for
	// a stronger reason: the worker does what a person scheduled for a date, and
	// an installation that says nothing must still keep that promise. A 0 means
	// the worker is never handed to the runner, and scheduled dates simply wait.
	CustomersAnonymisationEnabled bool
	// CustomersAnonymisationPoll is how often that worker runs a cycle
	// (CUSTOMERS_ANONYMISATION_POLL, default 24 hours): a schedule is a day, so
	// once a day is on time. Each cycle is at most fifty customers, a constant.
	CustomersAnonymisationPoll time.Duration
	// CustomersImportEnabled is the on/off switch for the customers module's
	// import worker (CUSTOMERS_IMPORT_ENABLED, customers import wizard design
	// D6), the one that checks and runs the files people upload. Default ON:
	// with it off an import queues and waits, and the page says so. A 0 means
	// the worker is never handed to the runner.
	CustomersImportEnabled bool
	// CustomersImportPoll is how often that worker looks for a queued import
	// (CUSTOMERS_IMPORT_POLL, default 5 seconds — the outbox's figure, because a
	// person is watching this one). In the default deployment the handlers also
	// nudge the worker in-process, so the poll is the split deployment's bound.
	CustomersImportPoll time.Duration
	// CustomersImportRetention is how long a finished or abandoned import and
	// its rows are kept before the worker's sweep removes them
	// (CUSTOMERS_IMPORT_RETENTION, default 720 hours — 30 days): the rows are
	// personal data in flight, not a record to keep.
	CustomersImportRetention time.Duration

	// EnergyImportEnabled is the on/off switch for the energy module's import
	// worker (ENERGY_IMPORT_ENABLED, energy import design D6), the one that
	// checks, runs and attaches the metering-point files people upload.
	// Default ON, as the customers import's: with it off an import queues and
	// waits, and the page says so. A 0 means the worker is never handed to
	// the runner.
	EnergyImportEnabled bool
	// EnergyImportPoll is how often that worker looks for a queued import
	// (ENERGY_IMPORT_POLL, default 5 seconds, the customers import's figure:
	// a person is watching). The handlers also nudge the worker in-process,
	// so the poll is the split deployment's bound.
	EnergyImportPoll time.Duration
	// EnergyImportRetention is how long a finished or abandoned import and
	// its rows are kept before the worker's sweep removes them
	// (ENERGY_IMPORT_RETENTION, default 720 hours — 30 days).
	EnergyImportRetention time.Duration

	// EnergySpotPriceFeedEnabled is the on/off switch for the energy module's
	// spot price worker (ENERGY_SPOT_PRICE_FEED_ENABLED, energy consumption
	// billing design D2), which fetches each day's day-ahead prices per
	// price area from a public feed. Default OFF: an installation opts in to
	// an outbound call of its own; prices can always be imported from a file.
	EnergySpotPriceFeedEnabled bool
	// EnergySpotPriceFeedURL is the feed's address as a template
	// (ENERGY_SPOT_PRICE_FEED_URL) with {year}, {month}, {day} and {area},
	// rendered per area and civil day with the month and day zero-padded;
	// https only. The default is the public feed hvakosterstrommen.no.
	EnergySpotPriceFeedURL string
	// EnergySpotPriceFeedPoll is how often the worker's cycle runs
	// (ENERGY_SPOT_PRICE_FEED_POLL, default 15 minutes, at least a minute):
	// each cycle fetches the days that are missing, so the poll only bounds
	// how soon tomorrow's prices arrive after they are published.
	EnergySpotPriceFeedPoll time.Duration
	// EnergySpotPriceServiceURL is the shared spot-price service's base URL
	// (ENERGY_SPOT_PRICE_SERVICE_URL, spot-price service design S3),
	// http://vantigo-spotprices:8080 in our hosted environments. Set, it
	// turns the spot price worker on with the service as its source; it and
	// ENERGY_SPOT_PRICE_FEED_ENABLED are never both on. Absolute http or
	// https, no user info, no query or fragment, the path empty or "/". An
	// http URL is dialled only to a private address (design S7).
	EnergySpotPriceServiceURL string
	// EnergySpotPriceServiceKey is the installation's bearer key for the
	// service (ENERGY_SPOT_PRICE_SERVICE_KEY), required with the URL. A
	// secret: redacted wherever the configuration is printed.
	EnergySpotPriceServiceKey string
	// EnergySpotPriceHistoryFrom is the oldest civil day the service sync
	// copies (ENERGY_SPOT_PRICE_HISTORY_FROM, YYYY-MM-DD), the zero time when
	// unset: everything the service holds for an area.
	EnergySpotPriceHistoryFrom time.Time

	// InvoicesEhfEnabled is the on/off switch for sending invoices as EHF over
	// Peppol (INVOICES_EHF_ENABLED, EHF and KID design D1). Default ON, like
	// PEPPOL_LOOKUP_ENABLED: an installation still needs access-point
	// credentials and the seller's Peppol id before anything is sent. A 0
	// turns the feature off: the send answers 503 ehf_unavailable and the EHF
	// workers are never handed to the runner. Effective only alongside
	// PeppolLookupEnabled — a send that cannot re-check its receiver does not
	// send.
	InvoicesEhfEnabled bool
	// InvoicesStorecoveBaseURL is the origin and path the Storecove
	// access-point adapter calls (INVOICES_STORECOVE_BASE_URL, design D1),
	// default the production API; no trailing slash. The operator's, never the
	// tenant's: an operator points it at the sandbox or a mock host, and an
	// invoices:manage holder cannot aim the client anywhere.
	InvoicesStorecoveBaseURL string
	// InvoicesEfakturaEnabled is the live switch for eFaktura and AvtaleGiro
	// through Mastercard Payment Services (INVOICES_EFAKTURA_ENABLED,
	// invoices phase 6 design I29, plan D3). Default OFF: Vantigo must be an
	// MPS submitter, with MPS's client certificate and user, before anything
	// is sent. Off, the send answers 503 efaktura_unavailable and the
	// invoices-efaktura worker is never handed to the runner.
	InvoicesEfakturaEnabled bool
	// InvoicesMpsEfakturaBaseURL is the Kombo submitter service's endpoint
	// (INVOICES_MPS_EFAKTURA_BASE_URL) and InvoicesMpsMandateBaseURL the
	// creditor Mandate API's base (INVOICES_MPS_MANDATE_BASE_URL), both
	// https and the operator's, never the tenant's (plan reading 5): an
	// operator points them at MPS's test environment.
	InvoicesMpsEfakturaBaseURL string
	InvoicesMpsMandateBaseURL  string
	// InvoicesMpsClientCertFile and InvoicesMpsClientKeyFile are the PEM
	// client certificate MPS issued Vantigo as submitter and its key;
	// InvoicesMpsUsername and InvoicesMpsPasswordFile the WS-Security user
	// MPS created and the file holding its password (plan reading 6).
	// Absolute, readable paths, required while the switch is on. Only the
	// paths are configuration: the key and the password are read from the
	// files when the adapter is opened, and never held here.
	InvoicesMpsClientCertFile string
	InvoicesMpsClientKeyFile  string
	InvoicesMpsUsername       string
	InvoicesMpsPasswordFile   string
	// InvoicesVippsEnabled is the on/off switch for Vipps MobilePay payments
	// (INVOICES_VIPPS_ENABLED, payments port design D1). Default ON, like
	// INVOICES_EHF_ENABLED: an installation still needs the sales unit's
	// credentials, and pay links PUBLIC_BASE_URL, before anything is paid. A 0
	// turns the feature off: every operation that would call the provider
	// answers 503 payments_unavailable and the payment worker is never handed
	// to the runner.
	InvoicesVippsEnabled bool
	// InvoicesVippsBaseURL is the origin the Vipps MobilePay adapter calls
	// (INVOICES_VIPPS_BASE_URL), default the production API; no trailing
	// slash. The operator's, never the tenant's: an operator points it at
	// Vipps' test environment or a mock host.
	InvoicesVippsBaseURL string
	// InvoicesBankFeedEnabled is the on/off switch for the bank feed
	// (INVOICES_BANK_FEED_ENABLED, invoices bank feed design F3, F5). Default
	// ON: nothing is read until a workspace connects its bank and switches an
	// account on. On, the invoices-bank-feed worker runs. Off sends no
	// request to any bank — the worker is not handed to the runner — and
	// keeps what is stored: a key is refused 409 bank_feed_disabled and the
	// bank's accounts are not read.
	InvoicesBankFeedEnabled bool
	// InvoicesFolioBaseURL is the origin Folio's bank feed adapter calls
	// (INVOICES_FOLIO_BASE_URL, F3), default Folio's API; no trailing slash.
	// The operator's, never the workspace's, and https only — the adapter
	// sends the API key on every request and refuses anything else.
	InvoicesFolioBaseURL string
	// InvoicesBankFeedInterval is how often the invoices-bank-feed worker
	// reads each account the feed is switched on for
	// (INVOICES_BANK_FEED_INTERVAL, invoices bank feed design F5): 30
	// minutes by default, at least 5 minutes — every read is a call to the
	// bank — and at most 24 hours. Fetch now makes an account due at once.
	InvoicesBankFeedInterval time.Duration
	// InvoicesRatesEnabled is the on/off switch for Norges Bank's exchange
	// rates (INVOICES_RATES_ENABLED, invoices phase 6 design I18). Default
	// ON: nothing is fetched until a workspace turns a foreign currency on.
	// On, the invoices-rates worker runs and turning a currency on fetches its
	// last 30 days. Off, no request goes to Norges Bank: the worker is not
	// handed to the runner, Fetch now fetches nothing, and a manual rate is
	// the only rate a document in currency can be issued at.
	InvoicesRatesEnabled bool
	// InvoicesRatesURL is the base Norges Bank's data API is called at
	// (INVOICES_RATES_URL, I18), default https://data.norges-bank.no/api/data;
	// https only, no trailing slash. The operator's, never the workspace's:
	// the request goes through the guarded fetch client to that host only.
	InvoicesRatesURL string

	// ShippingCarriers are the carrier adapters this installation allows
	// (SHIPPING_CARRIERS, orders design O51), a comma-separated list of known
	// adapters, default "bring". An empty value withholds every carrier: no
	// carrier account can be added, booked on or polled. Orders reads it.
	ShippingCarriers []string
	// ShippingBringBaseURL is the origin the Bring adapter calls
	// (SHIPPING_BRING_BASE_URL), default https://api.bring.com; https only, no
	// trailing slash. The operator's, never the tenant's: an operator points
	// it at a mock host; Bring's test mode is a carrier account's test flag.
	ShippingBringBaseURL string

	// StaffImportMaxRows is how many people one Staff import takes and one
	// Staff export writes (STAFF_IMPORT_MAX_ROWS, staff records plan Task 3),
	// default 5000 and never fewer — one number for both, so a file the
	// export wrote always fits the import, and never under the five thousand
	// the import template promises. At most 20000: the import's body is
	// capped at 5 MiB, and an export row runs to some 150 to 250 bytes, so
	// past about twenty thousand people the export would outgrow the file the
	// import takes and no longer import back. Every row is also its own
	// transaction, and a run at five thousand already takes most of the
	// minute and a half a proxy in front of a hosted installation allows.
	StaffImportMaxRows int
	// StaffRetentionEnabled is the on/off switch for the Staff module's
	// retention worker, staff-retention (STAFF_RETENTION_ENABLED, staff
	// foundation design S15 and §8.5). Default ON, as the customers
	// anonymisation worker's is and for its reason: the erase is what the law
	// asks of the register, and an installation that says nothing must still
	// keep it. A 0 means the worker is never handed to the runner: nothing is
	// erased on a schedule, and objects queued for deletion wait — POST
	// /retention/run still runs both by hand.
	StaffRetentionEnabled bool
	// StaffAccountsEnabled is the on/off switch for the Staff module's
	// accounts worker, staff-accounts (STAFF_ACCOUNTS_ENABLED, staff
	// foundation design §8.5; accounts plan reading 17). Default ON, as the
	// retention worker's is: nothing happens until HR turns a person's
	// account flag on — from then the person's pending, disabled user is
	// created ahead of the start even before an Owner names the employee
	// roles, and nobody is enabled until they are named. A 0 means the
	// worker is never handed to the runner: no account is prepared, enabled
	// or disabled on a schedule — leavers included — until it is on again.
	StaffAccountsEnabled bool
	// StaffCompetenceEnabled is the on/off switch for the Staff module's
	// competence worker, staff-competence (STAFF_COMPETENCE_ENABLED, staff
	// competence design S7). Default ON, as the other two Staff workers' are:
	// a certificate that lapses unnoticed is what the register is kept to
	// prevent. A 0 means the worker is never handed to the runner: nobody is
	// mailed ahead of a certificate's expiry or on it, while the dashboard's
	// expiring and expired items, computed on read, still show.
	StaffCompetenceEnabled bool
	// StaffWorkersPoll is how often the Staff workers run a cycle
	// (STAFF_WORKERS_POLL, default 1 hour, never under a minute): each poll
	// takes the retention lease for an erase cycle — at most fifty people, a
	// constant — and makes a pass over the deletion ledger; the accounts
	// worker claims at most fifty due links, and retries a failed one at the
	// next poll. The erase is
	// idempotent, so an hourly poll is "once per civil day" kept however the
	// clock changes; a minute is the floor because every poll asks the object
	// store about every due row.
	StaffWorkersPoll time.Duration

	// CalendarCancellationsEnabled is the on/off switch for the calendar
	// module's cancellations worker, calendar-cancellations
	// (CALENDAR_CANCELLATIONS_ENABLED, calendar invitations design D6).
	// Default ON: a cancelled appointment is kept only so its CANCEL can name
	// what it cancels, and an installation that says nothing must still erase
	// it once its last day has passed. A 0 means the worker is never handed to
	// the runner: cancelled appointments stay until it is on again.
	CalendarCancellationsEnabled bool
	// CalendarWorkersPoll is how often the calendar's workers run a cycle
	// (CALENDAR_WORKERS_POLL, default 1 hour, never under a minute): each poll
	// takes the cancellations lease and erases at most two hundred cancelled
	// appointments whose last day has passed — a constant in the worker. The
	// erase is idempotent and nothing waits on it, so an hourly poll is ample;
	// a minute is the floor so a typo is not a hot loop against the database.
	CalendarWorkersPoll time.Duration
	// CalendarSubscriptionsEnabled is the on/off switch for the calendar
	// module's subscriptions worker, calendar-subscriptions
	// (CALENDAR_SUBSCRIPTIONS_ENABLED, calendar feed design D7). Default ON: a
	// person who subscribed to a calendar expects it to follow its source, and
	// an installation that says nothing must still fetch it. A 0 means the
	// worker is never handed to the runner: every subscription shows its last
	// read until it is on again, and a save or Refresh now still fetches once.
	CalendarSubscriptionsEnabled bool
	// CalendarSubscriptionsPoll is how often each subscription is fetched
	// (CALENDAR_SUBSCRIPTIONS_POLL, default 30 minutes, never under five):
	// after an attempt the next is due a poll later, or later still when the
	// feed asks for it with its REFRESH-INTERVAL (capped at a day), plus a
	// jitter of up to a tenth of the poll. The worker itself wakes every five
	// minutes — a constant — so a shorter poll would promise what it cannot
	// keep, and five minutes is the floor.
	CalendarSubscriptionsPoll time.Duration
	// CalendarMailboxSyncEnabled is the on/off switch for the calendar
	// module's Outlook sync worker, calendar-mailbox-sync
	// (CALENDAR_MAILBOX_SYNC_ENABLED, calendar Outlook sync design O7).
	// Default ON: a person who turned the sync on expects their copies kept,
	// and an installation that says nothing must still keep them. A 0 means
	// the worker is never handed to the runner: nothing is written to or
	// removed from anyone's mailbox until it is on again.
	CalendarMailboxSyncEnabled bool
	// CalendarMailboxSyncPoll is how often each person's copies are synced
	// when nothing nudged them (CALENDAR_MAILBOX_SYNC_POLL, default 15
	// minutes, never under one): an appointment write makes its people due at
	// once, so the poll is what catches the providers' items and a change of
	// rights. The worker wakes every minute — a constant — which is the floor.
	CalendarMailboxSyncPoll time.Duration
	// CalendarMailboxNotificationsEnabled is the switch for the change
	// notifications from Outlook (CALENDAR_MAILBOX_NOTIFICATIONS_ENABLED,
	// calendar Outlook sync design O11.1). Default ON: they are asked for
	// only while PUBLIC_BASE_URL is set too, Microsoft needing a public HTTPS
	// address. A 0 is the operator's off switch for a public host Microsoft
	// cannot reach: nothing is subscribed, and the poll alone runs.
	CalendarMailboxNotificationsEnabled bool

	// StorageProvider selects the internal/storage backend: "" (unset,
	// STORAGE_PROVIDER), "fs" or "s3". When unset, internal/storage.New still
	// returns a store rather than failing to start; every operation on it
	// reports storage as not configured (docs/src/content/docs/en/admin/object-storage.md, design §2).
	StorageProvider string
	// StorageFSRoot is the fs driver's root directory (STORAGE_FS_ROOT),
	// required and validated as an absolute path only when StorageProvider
	// is "fs".
	StorageFSRoot string
	// StorageFSAllowInsecureRoot relaxes the fs driver's group/world-writable
	// root check (STORAGE_FS_ALLOW_INSECURE_ROOT). Accepted only when Env is
	// Development; set outside development it is a configuration error, the
	// same shape as MAIL_DRIVER=log and OWNERS_ALLOW_INSECURE_NO_MFA.
	StorageFSAllowInsecureRoot bool
	// The s3 driver's settings (STORAGE_S3_*, Kubernetes readiness design
	// KR11), valid only when StorageProvider is "s3". StorageS3Endpoint is
	// the host[:port] of STORAGE_S3_ENDPOINT, and StorageS3Secure whether
	// its scheme is https (http is accepted only in development).
	StorageS3Endpoint string
	StorageS3Secure   bool
	StorageS3Region   string
	// StorageS3Bucket is the tenant's bucket; the app never creates it.
	StorageS3Bucket string
	// StorageS3Prefix is an optional key prefix inside the bucket: one or
	// more canonical scope-shaped segments joined by "/".
	StorageS3Prefix string
	// StorageS3AccessKeyID and StorageS3SecretAccessKey are static
	// credentials, from the variable or its _FILE variant (a mounted
	// secret). The secret key is redacted wherever the configuration is
	// printed.
	StorageS3AccessKeyID     string
	StorageS3SecretAccessKey string
	// StorageS3ForcePathStyle addresses the bucket in the path rather than
	// as a subdomain (STORAGE_S3_FORCE_PATH_STYLE, default on: UpCloud and
	// MinIO want it).
	StorageS3ForcePathStyle bool

	// CommunicationsAttachmentMaxBytes bounds one staged attachment
	// (COMMUNICATIONS_ATTACHMENT_MAX_BYTES), moved here from .NET's removed
	// scanner options (communications design doc D3: "the size limit moves
	// to communications config"). Clamped to [1, 50 MiB], the same bound
	// .NET's own `Math.Clamp(options.MaxBytes, 1, 50 * 1024 * 1024)`
	// (EP/ConversationEndpoints.cs:117) applies to its configured value.
	CommunicationsAttachmentMaxBytes int64
	// CommunicationsUploadExpiry is how long a staged attachment stays valid
	// before the retention worker sweeps it (COMMUNICATIONS_UPLOAD_EXPIRY,
	// communications design doc D3: "expiry moves to the retention worker").
	// Staging sets attachment_uploads.expires_at to now+this value, and
	// communications' RetentionWorker.ExpireStagedUploads is what acts on it.
	CommunicationsUploadExpiry time.Duration
	// CommunicationsInboundMaxBytes is the largest inbound message, in bytes
	// of MIME, the communications-mailbox-sync worker imports
	// (COMMUNICATIONS_INBOUND_MAX_BYTES, default 25 MiB): a larger one is
	// recorded skipped as too_large and never read. Bounded to [1 MiB,
	// 150 MiB], Graph's attachment ceiling (Outlook connection design M14).
	CommunicationsInboundMaxBytes int64

	// CommunicationsRetentionDays is how old terminal communication history
	// must be before the retention worker deletes it
	// (COMMUNICATIONS_RETENTION_DAYS, .NET's Communications:Retention:Days,
	// default 365 — the conservative twelve months the operator guidance
	// recommends; communications inventory §12.1). .NET silently clamps its
	// configured value with max(1, days); this file rejects a value outside
	// [1, 36500] instead, the same treatment
	// COMMUNICATIONS_ATTACHMENT_MAX_BYTES gets, so a typo is a startup error
	// rather than a retention window nobody asked for. The upper bound is
	// this port's own: .NET has none, and a hundred years is well past any
	// real policy.
	CommunicationsRetentionDays int
	// CommunicationsRetentionBatchSize is how many messages one retention
	// batch may delete (COMMUNICATIONS_RETENTION_BATCH_SIZE,
	// Communications:Retention:BatchSize, default 100). .NET's
	// Math.Clamp(value, 1, 1000) becomes the same bound, enforced here.
	CommunicationsRetentionBatchSize int
	// CommunicationsRetentionPoll is how often the retention worker runs a
	// cycle (COMMUNICATIONS_RETENTION_POLL, Communications:Retention:PollMinutes,
	// default 60 minutes). .NET's max(1, minutes) floor exists because its
	// unit is whole minutes; here the unit is a duration and the equivalent
	// rule is duration()'s own "must be positive".
	CommunicationsRetentionPoll time.Duration

	// AIProvider names the AI provider the platform calls (AI_PROVIDER, AI as a
	// platform provider design T11). "openai" today; empty is the unavailable
	// state: no client is built, every AI operation answers 503 ai_unavailable
	// and the AI models page does not exist. Instance tier: the operator sets
	// it, no screen edits it. The three renamed COMMUNICATIONS_AI_* variables
	// map onto it for one release (see Renamed).
	AIProvider string
	// AIAPIKey is the provider credential (AI_API_KEY), required with
	// AIProvider. It never leaves srv/ai, is redacted by redact.go's mirror
	// and is never shown by any screen: the AI models page says only that one
	// is configured.
	AIAPIKey string
	// AIBaseURL is the provider's base URL (AI_BASE_URL), an absolute https URL
	// with no query or fragment, for an OpenAI-compatible endpoint. Empty means
	// the provider's own address.
	AIBaseURL string
	// AITimeout is the budget of one AI chat call (AI_TIMEOUT, a Go duration,
	// default 120s, at most 10m): local models are slow. Complete keeps its own
	// 30 s.
	AITimeout time.Duration
	// AIContextTokens is the size, in tokens, the assistant keeps a
	// conversation's context within before it summarises older tool results
	// (AI_CONTEXT_TOKENS, from 2000 to 1000000; default 16000, or 150000 for
	// anthropic): local models have small windows, and a Claude conversation
	// past it is summarised, which must not happen a few turns in. It is an
	// estimate, four characters to a token.
	AIContextTokens int
	// AgentsConcurrency is how many agent runs one API replica carries at once
	// (AGENTS_CONCURRENCY, from 1 to 32; default 4; virtual employees design V14).
	AgentsConcurrency int
	// AIEffort is how hard a thinking model thinks (AI_EFFORT: low, medium,
	// high, xhigh or max; default medium). Anthropic uses it as
	// output_config.effort; the OpenAI-compatible providers ignore it.
	AIEffort string
	// AIFallbacks says whether Anthropic's server-side fallbacks are asked for
	// (AI_FALLBACKS: on or off; default on), so a request its classifiers
	// decline is re-run on a fallback model. The OpenAI-compatible providers
	// ignore it.
	AIFallbacks bool
	// AIModels are the models the plan allows (AI_MODELS), in the order the
	// operator wrote them, the first being the plan's default. At least one
	// when AIProvider is set, none otherwise.
	AIModels []string
	// CommunicationsAIModel is COMMUNICATIONS_AI_MODEL as the operator wrote
	// it, or empty. It has no default and no reader but identity's one-time
	// import into identity.ai_task_models (T12): once the table has rows the
	// variable is ignored. It is also the one allowed model while the provider
	// itself comes from the renamed variables and AI_MODELS is unset.
	CommunicationsAIModel string
	// Renamed lists the renamed variables the operator still sets, for
	// cmd/vantigo to name in one log line at boot. Empty when only the current
	// names are in use.
	Renamed []RenamedVariable
}

// IsDevelopment reports whether APP_ENV=development.
func (c *Config) IsDevelopment() bool { return c.Env == Development }

// UsesHTTPS reports whether APP_URL is an https origin. Transport is the
// operator's choice per deployment — http or https, a TLS or plaintext
// database connection, TLS or plaintext SMTP — and nothing in Load judges
// it; what does follow from the choice is the Secure attribute on every
// cookie, which a browser never sends to an http origin.
func (c *Config) UsesHTTPS() bool { return strings.HasPrefix(c.AppOrigin, "https://") }

// FromOS loads configuration from the process environment.
func FromOS() (*Config, error) {
	env := make(map[string]string)
	for _, kv := range os.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	return Load(env)
}

// Load parses and validates configuration from a plain map, the shape both a
// real environment and a test fixture share. It reports every problem in one
// error.
func Load(env map[string]string) (*Config, error) {
	var p problems
	c := &Config{}

	switch env["APP_ENV"] {
	case "", string(Production):
		c.Env = Production
	case string(Development):
		c.Env = Development
	default:
		p.add("APP_ENV", `must be "production" or "development"`)
		c.Env = Production
	}

	c.CSPReportOnly = flag(&p, env, "CSP_REPORT_ONLY")

	c.DatabaseURL = databaseURL(&p, env, "DATABASE_URL", true)
	c.MigrationsDatabaseURL = databaseURL(&p, env, "MIGRATIONS_DATABASE_URL", false)
	if c.MigrationsDatabaseURL == "" {
		c.MigrationsDatabaseURL = c.DatabaseURL
	}

	c.AppOrigin, c.AppHostname = appOrigin(&p, env)
	c.BasePath = basePath(&p, env)
	c.PublicBaseURL, c.PublicOrigin, c.PublicHostname = publicBaseURL(&p, env, c.AppOrigin, c.BasePath)
	c.Port = integer(&p, env, "PORT", 8080, 1, 65535)
	c.TrustedProxyHops = integer(&p, env, "TRUSTED_PROXY_HOPS", 0, 0, 10)
	c.ShutdownTimeout = duration(&p, env, "SHUTDOWN_TIMEOUT", 30*time.Second)
	c.ShutdownDrainDelay = drainDelay(&p, env)
	c.ClockMaxSkew = duration(&p, env, "CLOCK_MAX_SKEW", 5*time.Second)
	c.LogLevel = logLevel(&p, env)
	c.TenantID = tenantID(&p, env)
	c.BrowserTelemetryEnabled = boolean(&p, env, "BROWSER_TELEMETRY_ENABLED", logsExported(env))
	c.Branding = branding(&p, env)

	c.AppSecret = appSecret(&p, env)
	c.Sessions = sessions(&p, env)

	c.OwnersRequireMFA = ownersRequireMFA(&p, env, c)
	c.OwnersAllowInsecureNoMFA = flag(&p, env, "OWNERS_ALLOW_INSECURE_NO_MFA")
	c.MFAIssuer = env["MFA_ISSUER"]
	if c.MFAIssuer == "" {
		c.MFAIssuer = "Vantigo"
	}
	if !c.IsDevelopment() && !c.OwnersRequireMFA && !c.OwnersAllowInsecureNoMFA {
		p.add("OWNERS_REQUIRE_MFA", "must not be 0 outside development unless OWNERS_ALLOW_INSECURE_NO_MFA=1 (accepts that a compromised Owner or SystemAdmin password alone reaches every identity and tenant control-plane endpoint)")
	}

	c.InvitationLifetime = boundedDuration(&p, env, "INVITATION_LIFETIME", 168*time.Hour, 24*time.Hour, 720*time.Hour)
	c.InvitationAcceptURL = templatedURL(&p, env, "INVITATION_ACCEPT_URL", c.AppOrigin+c.BasePath+"/invitations/accept?token={token}", "{token}")
	c.PasswordResetURL = templatedURL(&p, env, "PASSWORD_RESET_URL", c.AppOrigin+c.BasePath+"/password-reset?email={email}&token={token}", "{token}", "{email}")

	c.Mail = mailConfig(&p, env, c)
	c.OIDC = oidc(&p, env)
	c.SCIM = scim(&p, env)
	c.WorkloadTokenDir = workloadTokenDir(&p, env, c.OIDC)

	c.BootstrapOwnerEmail = bootstrapOwnerEmail(&p, env)
	c.Management = management(&p, env, c)

	c.TrustedProxyCIDRs = trustedProxyCIDRs(&p, env, c)

	c.Modules = modules(&p, env)
	c.WorkersInProcess = workersInProcess(&p, env)
	c.LiveEnabled = boolean(&p, env, "LIVE_ENABLED", true)
	c.MCPEnabled = boolean(&p, env, "MCP_ENABLED", true)
	c.IdempotencyEnabled = boolean(&p, env, "IDEMPOTENCY_ENABLED", true)
	c.OAuthEnabled = boolean(&p, env, "OAUTH_ENABLED", true)
	c.OAuthIssuer, c.OAuthResource, c.OAuthResourceMetadata = oauthURLs(c.AppOrigin, c.BasePath)
	c.LiveDatabaseURL = databaseURL(&p, env, "LIVE_DATABASE_URL", false)

	c.BrregBaseURL = httpBaseURL(&p, env, "BRREG_BASE_URL", defaultBrregBaseURL)
	c.BrregTimeout = duration(&p, env, "BRREG_TIMEOUT", 15*time.Second)

	identityAPIKeys(&p, env, c)
	peppolLookup(&p, env, c)
	customersRegistryWorkers(&p, env, c)
	customersAnonymisation(&p, env, c)
	customersImport(&p, env, c)
	energyImport(&p, env, c)
	energySpotPrices(&p, env, c)
	energySpotPriceService(&p, env, c)
	invoicesEhf(&p, env, c)
	invoicesEfaktura(&p, env, c)
	invoicesVipps(&p, env, c)
	invoicesBankFeed(&p, env, c)
	invoicesRates(&p, env, c)
	shippingCarriers(&p, env, c)
	c.StaffImportMaxRows = integer(&p, env, "STAFF_IMPORT_MAX_ROWS", 5000, 5000, 20000)
	staffWorkers(&p, env, c)
	calendarWorkers(&p, env, c)

	objectStorage(&p, env, c)
	communicationsAttachments(&p, env, c)
	accountingSaft(&p, env, c)
	communicationsRetention(&p, env, c)
	aiConfig(&p, env, c)
	c.AIContextTokens = integer(&p, env, "AI_CONTEXT_TOKENS", defaultAIContextTokens(c.AIProvider), 2000, 1000000)
	c.AgentsConcurrency = integer(&p, env, "AGENTS_CONCURRENCY", 4, 1, 32)
	aiThinking(&p, env, c)

	if len(p) > 0 {
		return nil, fmt.Errorf("invalid configuration:\n  %s", strings.Join(p, "\n  "))
	}
	return c, nil
}

// NormalizeBasePath returns raw as "/prefix" (leading slash, no trailing
// slash), or "" when it is empty or "/" — serve at the domain root. Mirrors
// the .NET AppBasePathOptions.Normalized.
func NormalizeBasePath(raw string) string {
	v := strings.Trim(strings.TrimSpace(raw), "/")
	if v == "" {
		return ""
	}
	return "/" + v
}

// problems accumulates every validation failure instead of stopping at the first.
type problems []string

func (p *problems) add(field, format string, args ...any) {
	*p = append(*p, field+": "+fmt.Sprintf(format, args...))
}

// databaseURL returns the connection string after pgx's own parse of it has
// accepted it, so a malformed string fails configuration rather than the
// first connection. What transport the string asks for — TLS and which
// sslmode, a TCP host, a Unix domain socket — is the operator's choice per
// deployment; nothing here judges it. Like pgx, the parse reads PG*
// variables (PGSSLMODE, a service file) from the process environment.
func databaseURL(p *problems, env map[string]string, field string, required bool) string {
	v := env[field]
	if v == "" {
		if required {
			p.add(field, "is required")
		}
		return ""
	}
	// The parser's own error is not echoed: it can quote the connection string.
	if _, err := pgconn.ParseConfig(v); err != nil {
		p.add(field, "is not a valid PostgreSQL connection string")
		return ""
	}
	return v
}

func appOrigin(p *problems, env map[string]string) (origin, hostname string) {
	v := env["APP_URL"]
	if v == "" {
		p.add("APP_URL", "is required")
		return "", ""
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		p.add("APP_URL", "must be an absolute http or https URL")
		return "", ""
	}
	if u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		p.add("APP_URL", "must be an origin only (scheme, host and optional port); put a path prefix in APP_BASE_PATH")
		return "", ""
	}
	return strings.ToLower(u.Scheme + "://" + u.Host), strings.ToLower(u.Hostname())
}

// oauthURLs are the OAuth issuer, the protected resource and the resource's
// metadata URL for origin and basePath (OAuth connections design A12, A13):
// origin, already lower-cased, with the scheme's default port dropped, so
// the issuer a client compares is the one string every document carries.
func oauthURLs(origin, basePath string) (issuer, resource, metadata string) {
	if origin == "" {
		return "", "", ""
	}
	if u, err := url.Parse(origin); err == nil {
		host := u.Host
		if (u.Scheme == "https" && u.Port() == "443") || (u.Scheme == "http" && u.Port() == "80") {
			host = strings.TrimSuffix(host, ":"+u.Port())
		}
		origin = u.Scheme + "://" + host
	}
	issuer = origin + basePath
	resource = issuer + "/api/mcp"
	metadata = origin + "/.well-known/oauth-protected-resource" + basePath + "/api/mcp"
	return issuer, resource, metadata
}

func basePath(p *problems, env map[string]string) string {
	v := NormalizeBasePath(env["APP_BASE_PATH"])
	if v == "" {
		return ""
	}
	for _, seg := range strings.Split(v[1:], "/") {
		if seg == "" || seg == "." || seg == ".." || strings.IndexFunc(seg, invalidPathRune) >= 0 {
			p.add("APP_BASE_PATH", "must be a path like /vantigo made of letters, digits, '.', '_', '~' and '-'")
			return ""
		}
	}
	return v
}

// publicBaseURL validates PUBLIC_BASE_URL (payments port design D14) and
// returns it with its origin and host name, or three empty strings when it is
// unset or invalid (reported). https only; an origin and APP_BASE_PATH and
// nothing else — no user, query or fragment, its path normalised equal to
// basePath; its host APP_URL's or another, but never APP_URL's host name on
// another port: the host filter and the public host gate compare host names
// without the port, so the two could never be told apart.
func publicBaseURL(p *problems, env map[string]string, appOrigin, basePath string) (base, origin, hostname string) {
	v := env["PUBLIC_BASE_URL"]
	if v == "" {
		return "", "", ""
	}
	u, err := url.Parse(v)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		p.add("PUBLIC_BASE_URL", "must be an absolute https URL")
		return "", "", ""
	}
	if u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		p.add("PUBLIC_BASE_URL", "must carry no user, query or fragment")
		return "", "", ""
	}
	// The host filter and the gate compare the Host header's name exactly:
	// a trailing dot or a Unicode name would match no browser's Host.
	if strings.HasSuffix(u.Hostname(), ".") {
		p.add("PUBLIC_BASE_URL", "its host name must not end in a dot")
		return "", "", ""
	}
	if strings.IndexFunc(u.Hostname(), func(r rune) bool { return r > unicode.MaxASCII }) >= 0 {
		p.add("PUBLIC_BASE_URL", "its host name must be ASCII; write an internationalised name in its punycode form (xn--…)")
		return "", "", ""
	}
	if NormalizeBasePath(u.Path) != basePath {
		p.add("PUBLIC_BASE_URL", "its path must equal APP_BASE_PATH (%q)", basePath)
		return "", "", ""
	}
	origin, hostname = strings.ToLower(u.Scheme+"://"+u.Host), strings.ToLower(u.Hostname())
	if app, err := url.Parse(appOrigin); err == nil && appOrigin != "" &&
		strings.TrimSuffix(strings.ToLower(app.Hostname()), ".") == hostname && effectivePort(app) != effectivePort(u) {
		p.add("PUBLIC_BASE_URL", "must not be APP_URL's host name on another port: the host filter compares host names without the port, so the two could not be told apart; use APP_URL's origin or another host name")
		return "", "", ""
	}
	return origin + basePath, origin, hostname
}

// effectivePort is u's port, or its scheme's default when it names none.
func effectivePort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}

// defaultBrregBaseURL is data.brreg.no, Brønnøysundregisteret's public
// Enhetsregisteret API origin (customers inventory §5).
const defaultBrregBaseURL = "https://data.brreg.no"

// httpBaseURL validates an outside service's base URL (BRREG_BASE_URL,
// INVOICES_STORECOVE_BASE_URL) as appOrigin validates APP_URL: an absolute
// http or https URL. Unlike APP_URL it may carry a path, and any trailing
// slash is trimmed so the client's fixed paths never end up with a doubled
// one. Unset, or invalid (reported), it is def, trimmed the same way.
func httpBaseURL(p *problems, env map[string]string, key, def string) string {
	def = strings.TrimSuffix(def, "/")
	v := env[key]
	if v == "" {
		return def
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		p.add(key, "must be an absolute http or https URL")
		return def
	}
	return strings.TrimSuffix(v, "/")
}

// defaultPeppolSMLZone is the production Peppol network's SML zone
// (can-this-customer-receive-EHF design D5); the test network's own zone
// (participant.sml.test.tech.peppol.org) is never a default here — an
// operator who wants it sets PEPPOL_SML_ZONE explicitly.
const defaultPeppolSMLZone = "participant.sml.prod.tech.peppol.org"

// plausibleHostname is PEPPOL_SML_ZONE's own shape check (design D5's
// controller ruling): non-empty, no "://" (a caller pasted a URL, not a
// zone), none of the characters ("/", ":", any whitespace) that cannot be
// part of a DNS name — ":" specifically catches a caller who pasted a
// host:port, the shape PEPPOL_DNS_SERVER takes, not a zone — and no empty
// label (a leading or trailing ".", or two consecutive ones), which a real
// zone never has. It does not attempt to validate the zone is a real,
// resolvable one — that is what a lookup itself finds out, and failing
// there (an upstream 502) is the honest way to report it, not a startup
// refusal for a zone this process never resolves until asked to.
func plausibleHostname(v string) bool {
	if v == "" || strings.Contains(v, "://") {
		return false
	}
	if strings.ContainsAny(v, "/: \t\n\r") {
		return false
	}
	for _, label := range strings.Split(v, ".") {
		if label == "" {
			return false
		}
	}
	return true
}

// peppolLookup resolves the customers module's Peppol lookup configuration
// (PEPPOL_LOOKUP_ENABLED, PEPPOL_SML_ZONE, PEPPOL_DNS_SERVER, PEPPOL_TIMEOUT
// — can-this-customer-receive-EHF design D3, D5): the on/off switch, the SML
// zone a lookup hashes a participant identifier into, an optional resolver
// override, and the per-lookup timeout. Mirrors httpBaseURL/BrregTimeout's
// own shape: every problem reported, defaults substituted so Load can keep
// validating the rest of the environment.
func peppolLookup(p *problems, env map[string]string, c *Config) {
	c.PeppolLookupEnabled = boolean(p, env, "PEPPOL_LOOKUP_ENABLED", true)

	c.PeppolSMLZone = strings.TrimSpace(env["PEPPOL_SML_ZONE"])
	switch {
	case c.PeppolSMLZone == "":
		c.PeppolSMLZone = defaultPeppolSMLZone
	case !plausibleHostname(c.PeppolSMLZone):
		p.add("PEPPOL_SML_ZONE", "must be a plain hostname: no scheme, port, path, whitespace or empty label")
		c.PeppolSMLZone = defaultPeppolSMLZone
	}

	if v := env["PEPPOL_DNS_SERVER"]; v != "" {
		host, port, err := net.SplitHostPort(v)
		switch {
		case err != nil || host == "":
			p.add("PEPPOL_DNS_SERVER", "must be host:port")
		case !isNumericPort(port):
			p.add("PEPPOL_DNS_SERVER", "must be host:port with a numeric port")
		default:
			c.PeppolDNSServer = v
		}
	}

	c.PeppolTimeout = duration(p, env, "PEPPOL_TIMEOUT", 10*time.Second)
}

// identityAPIKeys loads the API keys worker's settings (API access design
// K15): its switch, on by default, and its cadence, an hour by default. The
// batch is a constant in the worker, not a knob.
func identityAPIKeys(p *problems, env map[string]string, c *Config) {
	c.IdentityIntegrationsWorkerEnabled = boolean(p, env, "IDENTITY_API_KEYS_ENABLED", true)
	c.IdentityIntegrationsWorkerPoll = duration(p, env, "IDENTITY_API_KEYS_POLL", time.Hour)
	// The webhook sender's (outgoing webhooks design W15): its own switch,
	// on by default, and its poll, two seconds by default.
	c.IdentityWebhooksEnabled = boolean(p, env, "IDENTITY_WEBHOOKS_ENABLED", true)
	c.IdentityWebhooksPoll = duration(p, env, "IDENTITY_WEBHOOKS_POLL", 2*time.Second)
}

// customersRegistryWorkers loads the two customers background workers'
// settings (registry workers design D7): each worker's switch and cadence, and
// the age at which a stored Peppol lookup is asked again. Both switches default
// on, like WORKERS_IN_PROCESS and PEPPOL_LOOKUP_ENABLED and unlike flag()'s
// fail-safe-off switches: these workers are the delivery, not an extra.
//
// Page size, page budget, sweep batches and the Peppol batch are constants in
// the workers themselves, not knobs (design D7): they bound one cycle's work
// against a public register, and an operator who could raise them could make
// this installation look like an attack.
func customersRegistryWorkers(p *problems, env map[string]string, c *Config) {
	c.CustomersRegistryFeedEnabled = boolean(p, env, "CUSTOMERS_REGISTRY_FEED_ENABLED", true)
	c.CustomersRegistryFeedPoll = duration(p, env, "CUSTOMERS_REGISTRY_FEED_POLL", 15*time.Minute)
	c.CustomersPeppolRecheckEnabled = boolean(p, env, "CUSTOMERS_PEPPOL_RECHECK_ENABLED", true)
	c.CustomersPeppolRecheckPoll = duration(p, env, "CUSTOMERS_PEPPOL_RECHECK_POLL", 24*time.Hour)
	c.CustomersPeppolRecheckAge = duration(p, env, "CUSTOMERS_PEPPOL_RECHECK_AGE", 720*time.Hour)
}

// customersAnonymisation loads the anonymisation worker's settings (customers
// GDPR design D4): its switch, on by default, and its cadence. The batch — at
// most fifty customers a cycle — is a constant in the worker, not a knob: each
// customer is one transaction holding its row, and a cycle is meant to finish.
func customersAnonymisation(p *problems, env map[string]string, c *Config) {
	c.CustomersAnonymisationEnabled = boolean(p, env, "CUSTOMERS_ANONYMISATION_ENABLED", true)
	c.CustomersAnonymisationPoll = duration(p, env, "CUSTOMERS_ANONYMISATION_POLL", 24*time.Hour)
}

// customersImport loads the import worker's settings (customers import wizard
// design D6): its switch, on by default, its poll and the retention of a
// finished import. The chunk — five hundred rows between progress writes —
// is a constant in the worker, not a knob.
func customersImport(p *problems, env map[string]string, c *Config) {
	c.CustomersImportEnabled = boolean(p, env, "CUSTOMERS_IMPORT_ENABLED", true)
	c.CustomersImportPoll = duration(p, env, "CUSTOMERS_IMPORT_POLL", 5*time.Second)
	c.CustomersImportRetention = duration(p, env, "CUSTOMERS_IMPORT_RETENTION", 720*time.Hour)
}

// energyImport loads the energy import worker's settings (energy import
// design D6), the customers import's three under energy's name: its switch,
// on by default, its poll and the retention of a finished import.
func energyImport(p *problems, env map[string]string, c *Config) {
	c.EnergyImportEnabled = boolean(p, env, "ENERGY_IMPORT_ENABLED", true)
	c.EnergyImportPoll = duration(p, env, "ENERGY_IMPORT_POLL", 5*time.Second)
	c.EnergyImportRetention = duration(p, env, "ENERGY_IMPORT_RETENTION", 720*time.Hour)
}

// The spot price feed's defaults and bounds (energy consumption billing
// design D2): the public feed's address, a quarter of an hour between cycles
// and no poll under a minute — the feed publishes once a day.
const (
	DefaultEnergySpotPriceFeedURL  = "https://www.hvakosterstrommen.no/api/v1/prices/{year}/{month}-{day}_{area}.json"
	defaultEnergySpotPriceFeedPoll = 15 * time.Minute
	energySpotPriceFeedMinPoll     = time.Minute
)

// energySpotPriceFeedPlaceholders are what a feed template must carry.
var energySpotPriceFeedPlaceholders = []string{"{year}", "{month}", "{day}", "{area}"}

// energySpotPrices loads the spot price worker's settings: its switch, off
// by default, the feed's template and the poll.
func energySpotPrices(p *problems, env map[string]string, c *Config) {
	c.EnergySpotPriceFeedEnabled = boolean(p, env, "ENERGY_SPOT_PRICE_FEED_ENABLED", false)
	c.EnergySpotPriceFeedURL = spotPriceFeedURL(p, env, "ENERGY_SPOT_PRICE_FEED_URL")
	c.EnergySpotPriceFeedPoll = duration(p, env, "ENERGY_SPOT_PRICE_FEED_POLL", defaultEnergySpotPriceFeedPoll)
	if c.EnergySpotPriceFeedPoll < energySpotPriceFeedMinPoll {
		p.add("ENERGY_SPOT_PRICE_FEED_POLL", "must be at least 1m")
		c.EnergySpotPriceFeedPoll = defaultEnergySpotPriceFeedPoll
	}
}

// energySpotPriceServiceKeyMax bounds the service key's length; the
// service's keys are a few dozen bytes.
const energySpotPriceServiceKeyMax = 200

// energySpotPriceService loads the spot-price service's settings (spot-price
// service design S3): its URL and key, the oldest day to copy, and the rule
// that one installation has one spot price source. The problems never echo
// the key.
func energySpotPriceService(p *problems, env map[string]string, c *Config) {
	raw := strings.TrimSpace(env["ENERGY_SPOT_PRICE_SERVICE_URL"])
	key := strings.TrimSpace(env["ENERGY_SPOT_PRICE_SERVICE_KEY"])
	if raw != "" {
		u, err := url.Parse(raw)
		switch {
		case err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Opaque != "":
			p.add("ENERGY_SPOT_PRICE_SERVICE_URL", "must be an absolute http or https URL")
		case u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/"):
			p.add("ENERGY_SPOT_PRICE_SERVICE_URL", "must be the service's base URL, with no user, path, query or fragment")
		default:
			c.EnergySpotPriceServiceURL = strings.TrimSuffix(raw, "/")
		}
		if c.EnergySpotPriceFeedEnabled {
			p.add("ENERGY_SPOT_PRICE_SERVICE_URL", "set one spot price source: the service or ENERGY_SPOT_PRICE_FEED_ENABLED, not both")
		}
		switch {
		case key == "":
			p.add("ENERGY_SPOT_PRICE_SERVICE_KEY", "is required with ENERGY_SPOT_PRICE_SERVICE_URL")
		case len(key) > energySpotPriceServiceKeyMax || strings.ContainsFunc(key, func(r rune) bool { return r <= ' ' || r == 0x7f }):
			p.add("ENERGY_SPOT_PRICE_SERVICE_KEY", "must be at most 200 bytes of printable characters with no space")
		default:
			c.EnergySpotPriceServiceKey = key
		}
	} else if key != "" {
		p.add("ENERGY_SPOT_PRICE_SERVICE_KEY", "is set without ENERGY_SPOT_PRICE_SERVICE_URL")
	}
	if v := strings.TrimSpace(env["ENERGY_SPOT_PRICE_HISTORY_FROM"]); v != "" {
		day, err := time.Parse(time.DateOnly, v)
		if err != nil {
			p.add("ENERGY_SPOT_PRICE_HISTORY_FROM", "must be a date such as 2021-12-01")
		} else {
			c.EnergySpotPriceHistoryFrom = day
		}
	}
}

// spotPriceFeedURL reads the feed template: unset is the default; set, it
// must be an absolute https URL carrying every placeholder.
func spotPriceFeedURL(p *problems, env map[string]string, field string) string {
	v := strings.TrimSpace(env[field])
	if v == "" {
		return DefaultEnergySpotPriceFeedURL
	}
	u, err := url.Parse(v)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		p.add(field, "must be an absolute https URL")
		return DefaultEnergySpotPriceFeedURL
	}
	for _, ph := range energySpotPriceFeedPlaceholders {
		if !strings.Contains(v, ph) {
			p.add(field, "must contain {year}, {month}, {day} and {area}")
			return DefaultEnergySpotPriceFeedURL
		}
	}
	return v
}

// staffWorkersMinPoll is the shortest STAFF_WORKERS_POLL accepted.
const staffWorkersMinPoll = time.Minute

// staffWorkers loads the Staff workers' settings (staff foundation design
// §8.5, staff competence design S7): the retention, the accounts and the
// competence workers' switches, each on by default, and the poll they share, an hour by default and at least a
// minute. The batch —
// at most fifty people an erase cycle and a hundred objects a ledger pass — is
// a constant in the worker, not a knob.
func staffWorkers(p *problems, env map[string]string, c *Config) {
	c.StaffRetentionEnabled = boolean(p, env, "STAFF_RETENTION_ENABLED", true)
	c.StaffAccountsEnabled = boolean(p, env, "STAFF_ACCOUNTS_ENABLED", true)
	c.StaffCompetenceEnabled = boolean(p, env, "STAFF_COMPETENCE_ENABLED", true)
	c.StaffWorkersPoll = time.Hour
	if v := env["STAFF_WORKERS_POLL"]; v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < staffWorkersMinPoll {
			p.add("STAFF_WORKERS_POLL", "must be a duration of at least 1m, such as 1h")
			return
		}
		c.StaffWorkersPoll = d
	}
}

// calendarWorkersMinPoll is the shortest CALENDAR_WORKERS_POLL accepted.
const calendarWorkersMinPoll = time.Minute

// calendarSubscriptionsMinPoll is the shortest CALENDAR_SUBSCRIPTIONS_POLL
// accepted: the subscriptions worker's own tick, below which a poll cannot be
// kept.
const calendarSubscriptionsMinPoll = 5 * time.Minute

// calendarMailboxSyncMinPoll is the shortest CALENDAR_MAILBOX_SYNC_POLL
// accepted: the mailbox sync worker's own tick.
const calendarMailboxSyncMinPoll = time.Minute

// calendarWorkers loads the calendar workers' settings (calendar invitations
// design D6, calendar feed design D7): the cancellations worker's switch, on
// by default, and the poll, an hour by default and at least a minute; the
// subscriptions worker's switch, on by default, and how often each
// subscription is fetched, half an hour by default and at least five minutes;
// the mailbox sync worker's switch, on by default, and how often each
// person's copies are synced, a quarter of an hour by default and at least a
// minute (calendar Outlook sync design O7). The batches — at most two hundred appointments, and two hundred
// subscriptions, a cycle — are constants in the workers, not knobs. Each poll
// is read on its own, so one refused leaves the other read and both are
// reported.
func calendarWorkers(p *problems, env map[string]string, c *Config) {
	c.CalendarCancellationsEnabled = boolean(p, env, "CALENDAR_CANCELLATIONS_ENABLED", true)
	c.CalendarWorkersPoll = time.Hour
	if v := env["CALENDAR_WORKERS_POLL"]; v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < calendarWorkersMinPoll {
			p.add("CALENDAR_WORKERS_POLL", "must be a duration of at least 1m, such as 1h")
		} else {
			c.CalendarWorkersPoll = d
		}
	}
	c.CalendarSubscriptionsEnabled = boolean(p, env, "CALENDAR_SUBSCRIPTIONS_ENABLED", true)
	c.CalendarSubscriptionsPoll = 30 * time.Minute
	if v := env["CALENDAR_SUBSCRIPTIONS_POLL"]; v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < calendarSubscriptionsMinPoll {
			p.add("CALENDAR_SUBSCRIPTIONS_POLL", "must be a duration of at least 5m, such as 30m")
		} else {
			c.CalendarSubscriptionsPoll = d
		}
	}
	c.CalendarMailboxSyncEnabled = boolean(p, env, "CALENDAR_MAILBOX_SYNC_ENABLED", true)
	c.CalendarMailboxSyncPoll = 15 * time.Minute
	if v := env["CALENDAR_MAILBOX_SYNC_POLL"]; v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < calendarMailboxSyncMinPoll {
			p.add("CALENDAR_MAILBOX_SYNC_POLL", "must be a duration of at least 1m, such as 15m")
		} else {
			c.CalendarMailboxSyncPoll = d
		}
	}
	c.CalendarMailboxNotificationsEnabled = boolean(p, env, "CALENDAR_MAILBOX_NOTIFICATIONS_ENABLED", true)
}

// defaultStorecoveBaseURL is Storecove's production API (EHF and KID design
// D1, the spike's OpenAPI document); the sandbox is the same host with a
// sandbox key.
const defaultStorecoveBaseURL = "https://api.storecove.com/api/v2/"

// invoicesEhf loads the Invoices e-invoicing settings (EHF and KID design D1):
// the switch, on by default, and the Storecove base URL, validated by
// httpBaseURL as BRREG_BASE_URL is — an absolute http or https URL, any
// trailing slash trimmed so the adapter's fixed paths never double one.
func invoicesEhf(p *problems, env map[string]string, c *Config) {
	c.InvoicesEhfEnabled = boolean(p, env, "INVOICES_EHF_ENABLED", true)
	c.InvoicesStorecoveBaseURL = httpBaseURL(p, env, "INVOICES_STORECOVE_BASE_URL", defaultStorecoveBaseURL)
}

// The MPS production endpoints (invoices phase 6 plan D3): the Kombo
// submitter service as its WSDL names the host — the path is UNSURE until the
// test environment confirms it — and the creditor Mandate API.
const (
	defaultMpsEfakturaBaseURL = "https://efaktura-services.nets.no/kombo-mastercard-submitter/v1"
	defaultMpsMandateBaseURL  = "https://payments.mastercard.no/creditor-mandate"
)

// invoicesEfaktura loads the eFaktura settings (plan D3): the switch, off by
// default; the two https base URLs; and, while the switch is on, the
// submitter's certificate, key and password files, absolute and readable as
// OIDC_WORKLOAD_IDENTITY_TOKEN_FILE is, and its user.
func invoicesEfaktura(p *problems, env map[string]string, c *Config) {
	c.InvoicesEfakturaEnabled = boolean(p, env, "INVOICES_EFAKTURA_ENABLED", false)
	c.InvoicesMpsEfakturaBaseURL = httpsBaseURL(p, env, "INVOICES_MPS_EFAKTURA_BASE_URL", defaultMpsEfakturaBaseURL)
	c.InvoicesMpsMandateBaseURL = httpsBaseURL(p, env, "INVOICES_MPS_MANDATE_BASE_URL", defaultMpsMandateBaseURL)
	c.InvoicesMpsUsername = strings.TrimSpace(env["INVOICES_MPS_USERNAME"])
	file := func(key string) string {
		v := env[key]
		switch {
		case v == "" && c.InvoicesEfakturaEnabled:
			p.add(key, "is required when INVOICES_EFAKTURA_ENABLED is on")
		case v == "":
		case !filepath.IsAbs(v):
			p.add(key, "must be an absolute path")
		case !readableFile(v):
			p.add(key, "must be a readable file")
		default:
			return v
		}
		return ""
	}
	c.InvoicesMpsClientCertFile = file("INVOICES_MPS_CLIENT_CERT_FILE")
	c.InvoicesMpsClientKeyFile = file("INVOICES_MPS_CLIENT_KEY_FILE")
	c.InvoicesMpsPasswordFile = file("INVOICES_MPS_PASSWORD_FILE")
	if c.InvoicesEfakturaEnabled && c.InvoicesMpsUsername == "" {
		p.add("INVOICES_MPS_USERNAME", "is required when INVOICES_EFAKTURA_ENABLED is on")
	}
}

// defaultVippsBaseURL is Vipps MobilePay's production API (payments port
// design D13); the test environment is https://apitest.vipps.no, set
// explicitly by an operator who wants it.
const defaultVippsBaseURL = "https://api.vipps.no"

// invoicesVipps loads the Invoices Vipps MobilePay settings (payments port
// design D1): the switch, on by default, and the base URL, validated by
// httpBaseURL as INVOICES_STORECOVE_BASE_URL is.
func invoicesVipps(p *problems, env map[string]string, c *Config) {
	c.InvoicesVippsEnabled = boolean(p, env, "INVOICES_VIPPS_ENABLED", true)
	c.InvoicesVippsBaseURL = httpBaseURL(p, env, "INVOICES_VIPPS_BASE_URL", defaultVippsBaseURL)
}

// defaultFolioBaseURL is Folio's API (invoices bank feed design F3).
const defaultFolioBaseURL = "https://api.folio.no/v2"

// invoicesBankFeed loads the Invoices bank feed settings (F3, F5): the
// switch, on by default; Folio's base URL, which must be https — the adapter
// refuses anything else, so the server refuses to start on it rather than
// fail every call.
func invoicesBankFeed(p *problems, env map[string]string, c *Config) {
	c.InvoicesBankFeedEnabled = boolean(p, env, "INVOICES_BANK_FEED_ENABLED", true)
	c.InvoicesFolioBaseURL = httpsBaseURL(p, env, "INVOICES_FOLIO_BASE_URL", defaultFolioBaseURL)
	c.InvoicesBankFeedInterval = defaultBankFeedInterval
	if v := env["INVOICES_BANK_FEED_INTERVAL"]; v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d < minBankFeedInterval || d > maxBankFeedInterval {
			p.add("INVOICES_BANK_FEED_INTERVAL", "must be a duration from 5m to 24h, such as 30m")
			return
		}
		c.InvoicesBankFeedInterval = d
	}
}

// defaultRatesURL is Norges Bank's data API (invoices phase 6 design I18).
const defaultRatesURL = "https://data.norges-bank.no/api/data"

// invoicesRates loads the exchange rates' settings (I18): the switch, on by
// default, and Norges Bank's base URL, which must be https.
func invoicesRates(p *problems, env map[string]string, c *Config) {
	c.InvoicesRatesEnabled = boolean(p, env, "INVOICES_RATES_ENABLED", true)
	c.InvoicesRatesURL = httpsBaseURL(p, env, "INVOICES_RATES_URL", defaultRatesURL)
}

// The bank feed worker's interval (F5): its default and its bounds.
const (
	defaultBankFeedInterval = 30 * time.Minute
	minBankFeedInterval     = 5 * time.Minute
	maxBankFeedInterval     = 24 * time.Hour
)

// httpsBaseURL is httpBaseURL for a client that sends a secret on every
// request: unset is the default; set, it must be an absolute https URL. No
// trailing slash.
func httpsBaseURL(p *problems, env map[string]string, key, def string) string {
	def = strings.TrimSuffix(def, "/")
	v := env[key]
	if v == "" {
		return def
	}
	u, err := url.Parse(v)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" {
		p.add(key, "must be an absolute https URL")
		return def
	}
	return strings.TrimSuffix(v, "/")
}

// KnownShippingCarriers are the carrier adapters this build has (orders
// design O49): SHIPPING_CARRIERS may name only these.
var KnownShippingCarriers = []string{"bring"}

// defaultBringBaseURL is Bring's API (orders design O49).
const defaultBringBaseURL = "https://api.bring.com"

// shippingCarriers loads the shipping settings (orders design O51): the
// carriers the installation allows — each a known adapter, once — and the
// Bring adapter's base URL, which must be https: the adapter sends the
// Mybring keys to it.
func shippingCarriers(p *problems, env map[string]string, c *Config) {
	raw, set := env["SHIPPING_CARRIERS"]
	if !set {
		raw = "bring"
	}
	c.ShippingCarriers = []string{}
	for _, name := range strings.Split(raw, ",") {
		name = strings.ToLower(strings.TrimSpace(name))
		switch {
		case name == "":
		case !slices.Contains(KnownShippingCarriers, name):
			p.add("SHIPPING_CARRIERS", "%q is not a known carrier (known: %s)", name, strings.Join(KnownShippingCarriers, ", "))
		case slices.Contains(c.ShippingCarriers, name):
			p.add("SHIPPING_CARRIERS", "%q is named twice", name)
		default:
			c.ShippingCarriers = append(c.ShippingCarriers, name)
		}
	}
	c.ShippingBringBaseURL = httpBaseURL(p, env, "SHIPPING_BRING_BASE_URL", defaultBringBaseURL)
	if !strings.HasPrefix(c.ShippingBringBaseURL, "https://") {
		p.add("SHIPPING_BRING_BASE_URL", "must be an https URL")
	}
}

// ShippingCarrierAllowed reports whether SHIPPING_CARRIERS allows carrier.
func (c *Config) ShippingCarrierAllowed(carrier string) bool {
	return c != nil && slices.Contains(c.ShippingCarriers, carrier)
}

// isNumericPort reports whether port is all ASCII digits, at least one:
// net.SplitHostPort already rejects a value with no colon, but accepts
// "host:" or "host:abc" alike, leaving the port itself unchecked.
func isNumericPort(port string) bool {
	if port == "" {
		return false
	}
	for _, r := range port {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// objectStorage resolves STORAGE_PROVIDER, STORAGE_FS_ROOT and
// STORAGE_FS_ALLOW_INSECURE_ROOT (design §7; docs/src/content/docs/en/admin/object-storage.md "Local
// filesystem"). STORAGE_PROVIDER is the on/off switch: unset leaves storage
// unconfigured rather than refusing to start — internal/storage.New returns
// a store whose every operation fails closed, mirroring .NET's host, which
// starts even with storage unconfigured (docs/src/content/docs/en/admin/object-storage.md).
// STORAGE_FS_ALLOW_INSECURE_ROOT follows the same shape as MAIL_DRIVER=log
// and OWNERS_ALLOW_INSECURE_NO_MFA: accepted, and meaningful, only when the
// environment truly is development; set outside development it is a
// configuration error regardless of what it would have done.
func objectStorage(p *problems, env map[string]string, c *Config) {
	switch env["STORAGE_PROVIDER"] {
	case "":
		// Unconfigured: fails closed at each operation, not at startup.
	case "fs":
		c.StorageProvider = "fs"
	case "s3":
		c.StorageProvider = "s3"
	default:
		p.add("STORAGE_PROVIDER", `must be "fs" or "s3" if set`)
	}

	c.StorageFSRoot = env["STORAGE_FS_ROOT"]
	switch {
	case c.StorageProvider == "fs" && strings.TrimSpace(c.StorageFSRoot) == "":
		p.add("STORAGE_FS_ROOT", `is required when STORAGE_PROVIDER is "fs"`)
	case c.StorageProvider == "fs" && !filepath.IsAbs(c.StorageFSRoot):
		p.add("STORAGE_FS_ROOT", "must be an absolute path")
	case c.StorageProvider != "fs" && c.StorageFSRoot != "":
		p.add("STORAGE_FS_ROOT", `is only valid when STORAGE_PROVIDER is "fs"`)
	}

	c.StorageFSAllowInsecureRoot = flag(p, env, "STORAGE_FS_ALLOW_INSECURE_ROOT")
	if c.StorageFSAllowInsecureRoot && !c.IsDevelopment() {
		p.add("STORAGE_FS_ALLOW_INSECURE_ROOT", "must not be 1 outside development")
	}

	objectStorageS3(p, env, c)
}

// storageS3Keys are the s3 driver's variables, each valid only when
// STORAGE_PROVIDER is "s3".
var storageS3Keys = []string{
	"STORAGE_S3_ENDPOINT", "STORAGE_S3_REGION", "STORAGE_S3_BUCKET", "STORAGE_S3_PREFIX",
	"STORAGE_S3_ACCESS_KEY_ID", "STORAGE_S3_ACCESS_KEY_ID_FILE",
	"STORAGE_S3_SECRET_ACCESS_KEY", "STORAGE_S3_SECRET_ACCESS_KEY_FILE",
	"STORAGE_S3_FORCE_PATH_STYLE",
}

// s3BucketName is S3's bucket naming rule, less the dotted forms that break
// TLS on a virtual-hosted address: 3–63 lowercase letters, digits and
// hyphens, starting and ending with a letter or digit.
var s3BucketName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,61}[a-z0-9]$`)

// s3PrefixSegment is one segment of STORAGE_S3_PREFIX: canonical like a
// storage scope.
var s3PrefixSegment = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]*[a-z0-9])?$`)

// objectStorageS3 resolves the STORAGE_S3_* settings (Kubernetes readiness
// design KR11). They are required when STORAGE_PROVIDER is "s3" and refused
// otherwise, the same rule STORAGE_FS_ROOT follows.
func objectStorageS3(p *problems, env map[string]string, c *Config) {
	if c.StorageProvider != "s3" {
		for _, key := range storageS3Keys {
			if env[key] != "" {
				p.add(key, `is only valid when STORAGE_PROVIDER is "s3"`)
			}
		}
		return
	}

	if raw := strings.TrimSpace(env["STORAGE_S3_ENDPOINT"]); raw == "" {
		p.add("STORAGE_S3_ENDPOINT", `is required when STORAGE_PROVIDER is "s3"`)
	} else {
		u, err := url.Parse(raw)
		switch {
		case err != nil || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "":
			p.add("STORAGE_S3_ENDPOINT", "must be an https:// URL with a host and no path")
		case u.Scheme == "https":
			c.StorageS3Endpoint, c.StorageS3Secure = u.Host, true
		case u.Scheme == "http" && c.IsDevelopment():
			c.StorageS3Endpoint = u.Host
		case u.Scheme == "http":
			p.add("STORAGE_S3_ENDPOINT", "must use https outside development")
		default:
			p.add("STORAGE_S3_ENDPOINT", "must be an https:// URL with a host and no path")
		}
	}

	c.StorageS3Region = strings.TrimSpace(env["STORAGE_S3_REGION"])
	if c.StorageS3Region == "" {
		p.add("STORAGE_S3_REGION", `is required when STORAGE_PROVIDER is "s3"`)
	} else if strings.ContainsFunc(c.StorageS3Region, unicode.IsSpace) {
		p.add("STORAGE_S3_REGION", "must not contain whitespace")
	}

	c.StorageS3Bucket = strings.TrimSpace(env["STORAGE_S3_BUCKET"])
	switch {
	case c.StorageS3Bucket == "":
		p.add("STORAGE_S3_BUCKET", `is required when STORAGE_PROVIDER is "s3"`)
	case !s3BucketName.MatchString(c.StorageS3Bucket):
		p.add("STORAGE_S3_BUCKET", "must be 3–63 lowercase letters, digits and hyphens, starting and ending with a letter or digit")
	}

	if prefix := env["STORAGE_S3_PREFIX"]; prefix != "" {
		valid := len(prefix) <= 256
		for seg := range strings.SplitSeq(prefix, "/") {
			if !s3PrefixSegment.MatchString(seg) {
				valid = false
			}
		}
		if valid {
			c.StorageS3Prefix = prefix
		} else {
			p.add("STORAGE_S3_PREFIX", `must be lowercase letters, digits and hyphens, in segments joined by "/", with no leading or trailing "/"`)
		}
	}

	c.StorageS3AccessKeyID = secretOrFile(p, env, "STORAGE_S3_ACCESS_KEY_ID")
	c.StorageS3SecretAccessKey = secretOrFile(p, env, "STORAGE_S3_SECRET_ACCESS_KEY")
	c.StorageS3ForcePathStyle = boolean(p, env, "STORAGE_S3_FORCE_PATH_STYLE", true)
}

// secretOrFile reads a required secret from key, or from the file key_FILE
// names (a mounted Kubernetes or Docker secret), never both. A file's
// trailing newline is dropped, since editors and `echo` add one.
func secretOrFile(p *problems, env map[string]string, key string) string {
	value, file := env[key], env[key+"_FILE"]
	switch {
	case value != "" && file != "":
		p.add(key, "must not be set together with %s_FILE", key)
		return ""
	case value != "" && strings.ContainsFunc(value, unicode.IsSpace):
		p.add(key, "must hold one value with no whitespace")
		return ""
	case value != "":
		return value
	case file == "":
		p.add(key, "or %s_FILE is required", key)
		return ""
	case !filepath.IsAbs(file):
		p.add(key+"_FILE", "must be an absolute path")
		return ""
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		p.add(key+"_FILE", "must be a readable file")
		return ""
	}
	secret := strings.TrimRight(string(raw), "\r\n")
	if secret == "" || strings.ContainsFunc(secret, unicode.IsSpace) {
		p.add(key+"_FILE", "must hold one value with no whitespace")
		return ""
	}
	return secret
}

// accountingSaft loads Accounting's SAF-T limits: the largest file the
// import takes and the size past which an export is split by period.
func accountingSaft(p *problems, env map[string]string, c *Config) {
	c.AccountingSaftImportMaxBytes = int64(integer(p, env, "ACCOUNTING_SAFT_IMPORT_MAX_BYTES", 512<<20, 1<<20, 4<<30))
	c.AccountingSaftSplitBytes = int64(integer(p, env, "ACCOUNTING_SAFT_SPLIT_BYTES", 2_000_000_000, 1024, 2_000_000_000))
	c.AccountingSaftExportRetentionDays = integer(p, env, "ACCOUNTING_SAFT_EXPORT_RETENTION_DAYS", 90, 0, 3650)
}

// communicationsAttachments loads the two settings communications' attachment
// staging needs that .NET carried on its now-removed scanner options
// (design doc D3): the per-file size limit and the staged-upload expiry; and
// the largest inbound message the mailbox sync imports.
func communicationsAttachments(p *problems, env map[string]string, c *Config) {
	c.CommunicationsAttachmentMaxBytes = int64(integer(p, env, "COMMUNICATIONS_ATTACHMENT_MAX_BYTES", 10*1024*1024, 1, 50*1024*1024))
	c.CommunicationsUploadExpiry = duration(p, env, "COMMUNICATIONS_UPLOAD_EXPIRY", 24*time.Hour)
	c.CommunicationsInboundMaxBytes = int64(integer(p, env, "COMMUNICATIONS_INBOUND_MAX_BYTES", 25*1024*1024, 1024*1024, 150*1024*1024))
}

// communicationsRetention loads CommunicationsOptions.Retention
// (communications inventory §12.1, design doc §7): the retention window, the
// per-batch cap and the worker's poll cadence, whose .NET defaults are 365
// days, 100 messages and 60 minutes.
func communicationsRetention(p *problems, env map[string]string, c *Config) {
	c.CommunicationsRetentionDays = integer(p, env, "COMMUNICATIONS_RETENTION_DAYS", 365, 1, 36500)
	c.CommunicationsRetentionBatchSize = integer(p, env, "COMMUNICATIONS_RETENTION_BATCH_SIZE", 100, 1, 1000)
	c.CommunicationsRetentionPoll = duration(p, env, "COMMUNICATIONS_RETENTION_POLL", time.Hour)
}

// RenamedVariable is an environment variable that was renamed. It is read as
// an alias for its replacement for one release, unless the replacement is set
// too, in which case it is ignored.
type RenamedVariable struct {
	Old string
	New string
	// Ignored is true when the replacement was set as well, or the old
	// variable switched nothing on, so it changed nothing.
	Ignored bool
}

// aiLegacyModel is the model COMMUNICATIONS_AI_MODEL defaulted to, and so the
// one model an installation configured only through the renamed variables
// allows when it never named one.
const aiLegacyModel = "gpt-4o-mini"

// aiModelMaxChars is the longest model identifier accepted, which is also
// communications.ai_interactions.model's column width.
const aiModelMaxChars = 150

// aiAPIKeyMax bounds AI_API_KEY.
const aiAPIKeyMax = 400

// aiProviders are the providers srv/ai implements. A second one is one file
// there and one word here.
//
// "openai-compatible" is "openai" under a name that reads better beside a base
// URL that is not OpenAI's (Ollama, vLLM, LM Studio): one implementation, and
// the name the operator wrote is the one reported.
var aiProviders = []string{"openai", "openai-compatible", "anthropic"}

// aiEfforts are the values AI_EFFORT accepts, Anthropic's effort levels.
var aiEfforts = []string{"low", "medium", "high", "xhigh", "max"}

// aiThinking reads AI_EFFORT and AI_FALLBACKS. They are read whatever the
// provider is, so a typo is refused at boot instead of when the operator
// switches provider; only Anthropic uses them.
func aiThinking(p *problems, env map[string]string, c *Config) {
	c.AIEffort, c.AIFallbacks = "medium", true
	if v := strings.ToLower(strings.TrimSpace(env["AI_EFFORT"])); v != "" {
		if slices.Contains(aiEfforts, v) {
			c.AIEffort = v
		} else {
			p.add("AI_EFFORT", "must be one of: %s", strings.Join(aiEfforts, ", "))
		}
	}
	switch v := strings.ToLower(strings.TrimSpace(env["AI_FALLBACKS"])); v {
	case "":
	case "on":
	case "off":
		c.AIFallbacks = false
	default:
		p.add("AI_FALLBACKS", "must be on or off")
	}
}

const (
	// aiDefaultTimeout and aiMaxTimeout bound AI_TIMEOUT.
	aiDefaultTimeout = 120 * time.Second
	aiMaxTimeout     = 10 * time.Minute
)

// AILocal reports whether the AI provider's endpoint is local to the
// installation: AI_BASE_URL names a loopback or private-network address or a
// single-label host. An unset AI_BASE_URL is the provider's own public address,
// so it is not. The assistant tells the Owner so before data leaves the
// installation. No name is resolved.
// defaultAIContextTokens is AI_CONTEXT_TOKENS when it is unset: a small
// window suits the local models the OpenAI-compatible provider mostly serves;
// Claude's window is far larger, and there the size is when a conversation is
// summarised (the Assistant design S18).
func defaultAIContextTokens(provider string) int {
	if provider == "anthropic" {
		return 150000
	}
	return 16000
}

func (c *Config) AILocal() bool {
	if c == nil || c.AIBaseURL == "" || c.AIProvider == "anthropic" {
		return false
	}
	u, err := url.Parse(c.AIBaseURL)
	return err == nil && localAIHost(u.Hostname())
}

// localAIHost reports whether host may be spoken to over plain http: a loopback
// or private-network (RFC 1918, unique-local) address, or a single-label name
// such as "ollama" or "localhost", which only resolves inside the operator's
// own network. No name is resolved: the boot must not depend on DNS, and a
// name with a dot is a public one as far as this rule can tell.
func localAIHost(host string) bool {
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.IsLoopback() || netguard.PrivateNetwork(addr)
	}
	return host != "" && !strings.Contains(host, ".") && !strings.Contains(host, ":")
}

// aiConfig loads the AI platform's instance configuration (AI as a platform
// provider design T11): AI_PROVIDER, AI_API_KEY, AI_BASE_URL and AI_MODELS,
// and the three COMMUNICATIONS_AI_* variables that were renamed to them, read
// for one release as aliases. An unset provider is the ordinary unavailable
// state and never refuses to start; a half-set AI_* configuration does. A
// problem never echoes the key.
//
// The aliases keep the old rule exactly: COMMUNICATIONS_AI_ENABLED=1 turns the
// provider on (COMMUNICATIONS_AI_PROVIDER, "openai" unless said, and any other
// provider is unavailable rather than an error), COMMUNICATIONS_AI_API_KEY is
// the key, and the one allowed model is COMMUNICATIONS_AI_MODEL (default
// "gpt-4o-mini"). An AI_* variable that is set wins, and the alias set beside
// it is named as ignored.
func aiConfig(p *problems, env map[string]string, c *Config) {
	get := func(name string) string { return strings.TrimSpace(env[name]) }
	provider, key, baseURL, models := get("AI_PROVIDER"), get("AI_API_KEY"), get("AI_BASE_URL"), get("AI_MODELS")
	timeout := get("AI_TIMEOUT")
	c.AITimeout = aiDefaultTimeout
	c.CommunicationsAIModel = get("COMMUNICATIONS_AI_MODEL")

	legacyEnabled := flag(p, env, "COMMUNICATIONS_AI_ENABLED")
	fromAliases := provider == "" && legacyEnabled
	keyFromAlias := fromAliases && key == ""
	for _, v := range []struct {
		old, now string
		used     bool
	}{
		{"COMMUNICATIONS_AI_ENABLED", "AI_PROVIDER", fromAliases},
		{"COMMUNICATIONS_AI_PROVIDER", "AI_PROVIDER", fromAliases},
		{"COMMUNICATIONS_AI_API_KEY", "AI_API_KEY", keyFromAlias},
	} {
		if get(v.old) != "" {
			c.Renamed = append(c.Renamed, RenamedVariable{Old: v.old, New: v.now, Ignored: !v.used})
		}
	}
	if fromAliases {
		provider = get("COMMUNICATIONS_AI_PROVIDER")
		if provider == "" {
			provider = "openai"
		}
		if keyFromAlias {
			key = get("COMMUNICATIONS_AI_API_KEY")
		}
	}

	if provider == "" {
		for _, v := range []struct{ name, value string }{{"AI_API_KEY", key}, {"AI_BASE_URL", baseURL}, {"AI_MODELS", models}, {"AI_TIMEOUT", timeout}} {
			if v.value != "" {
				p.add(v.name, "is set without AI_PROVIDER")
			}
		}
		return
	}
	provider = strings.ToLower(provider)
	// Anthropic has no keyless endpoint: a base URL is a gateway in front of
	// the same API, which still wants the key.
	anthropic := provider == "anthropic"
	// The renamed variables predate Anthropic and name an OpenAI model by
	// default: through them it stays unavailable, as before. Set AI_PROVIDER.
	if !slices.Contains(aiProviders, provider) || (fromAliases && anthropic) {
		if fromAliases {
			// The old rule: a provider this build does not implement leaves
			// the feature unavailable instead of refusing to start.
			return
		}
		p.add("AI_PROVIDER", "must be one of: %s", strings.Join(aiProviders, ", "))
		return
	}

	if fromAliases && key == "" {
		// The old rule again: enabled without a key is unavailable, not an error.
		return
	}
	switch {
	case key == "" && anthropic:
		p.add("AI_API_KEY", "is required with AI_PROVIDER=anthropic")
	case key == "" && baseURL == "":
		p.add("AI_API_KEY", "is required with AI_PROVIDER unless AI_BASE_URL names an endpoint that needs none")
	case key == "":
		// A local model (Ollama, vLLM, LM Studio) takes no key.
	case len(key) > aiAPIKeyMax || strings.ContainsFunc(key, func(r rune) bool { return r <= ' ' || r == 0x7f }):
		p.add("AI_API_KEY", "must be at most %d bytes of printable characters with no space", aiAPIKeyMax)
	}

	if baseURL != "" {
		u, err := url.Parse(baseURL)
		switch {
		case err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.Opaque != "":
			p.add("AI_BASE_URL", "must be an absolute https URL, or an http URL for a loopback, private or single-label host such as http://ollama:11434/v1")
		case anthropic && u.Scheme != "https":
			p.add("AI_BASE_URL", "must be an https URL with AI_PROVIDER=anthropic")
		case u.Scheme == "http" && !localAIHost(u.Hostname()):
			p.add("AI_BASE_URL", "must be an absolute https URL: http is accepted only for a loopback, private-network or single-label host, and %q is none of them", u.Hostname())
		case u.Scheme == "http" && key != "":
			p.add("AI_BASE_URL", "must be an https URL when AI_API_KEY is set: the key is never sent over http")
		case u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "":
			p.add("AI_BASE_URL", "must have no user, query or fragment")
		default:
			c.AIBaseURL = strings.TrimSuffix(baseURL, "/")
		}
	}

	if timeout != "" {
		d, err := time.ParseDuration(timeout)
		if err != nil || d <= 0 || d > aiMaxTimeout {
			p.add("AI_TIMEOUT", "must be a duration above zero and at most %s, such as 120s", aiMaxTimeout)
		} else {
			c.AITimeout = d
		}
	}

	var list []string
	switch {
	case models != "":
		for _, m := range strings.Split(models, ",") {
			if m = strings.TrimSpace(m); m != "" {
				list = append(list, m)
			}
		}
	case fromAliases:
		legacy := c.CommunicationsAIModel
		if legacy == "" {
			legacy = aiLegacyModel
		}
		list = []string{legacy}
	}
	if len(list) == 0 {
		p.add("AI_MODELS", "must name at least one model when AI_PROVIDER is set, such as gpt-4o-mini,gpt-4o or, for anthropic, claude-sonnet-5-5")
	}
	for i, m := range list {
		switch {
		case utf8.RuneCountInString(m) > aiModelMaxChars || strings.ContainsFunc(m, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }):
			p.add("AI_MODELS", "names a model longer than %d characters or holding a space or control character", aiModelMaxChars)
		case slices.Contains(list[:i], m):
			p.add("AI_MODELS", "names %q twice", m)
		}
	}

	c.AIProvider, c.AIAPIKey, c.AIModels = provider, key, list
}

func invalidPathRune(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return false
	case r == '.' || r == '_' || r == '~' || r == '-':
		return false
	}
	return true
}

func integer(p *problems, env map[string]string, field string, def, min, max int) int {
	v := env[field]
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < min || n > max {
		p.add(field, "must be an integer from %d to %d", min, max)
		return def
	}
	return n
}

func duration(p *problems, env map[string]string, field string, def time.Duration) time.Duration {
	v := env[field]
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		p.add(field, "must be a positive duration such as 30s")
		return def
	}
	return d
}

// boolean reads a strict "0"/"1" switch; unset means def. Anything else is
// rejected rather than guessed at, and the default stands.
func boolean(p *problems, env map[string]string, field string, def bool) bool {
	switch env[field] {
	case "":
		return def
	case "0":
		return false
	case "1":
		return true
	default:
		p.add(field, `must be "0" or "1"`)
		return def
	}
}

// flag is boolean with the fail-safe default: off.
func flag(p *problems, env map[string]string, field string) bool {
	return boolean(p, env, field, false)
}

// logsExported reports whether internal/telemetry's Setup will export logs: it
// reads the same standard variables, which the OpenTelemetry SDK owns.
func logsExported(env map[string]string) bool {
	return env["OTEL_SDK_DISABLED"] != "true" &&
		(env["OTEL_EXPORTER_OTLP_ENDPOINT"] != "" || env["OTEL_EXPORTER_OTLP_LOGS_ENDPOINT"] != "")
}

// tenantID validates VANTIGO_TENANT_ID (KR17): 1–63 characters of
// [a-z0-9-], not starting or ending with "-", so it doubles as a Kubernetes
// namespace name — and none of the names Kubernetes or the operator use
// themselves: "default", anything starting "kube-", and "vantigo-system".
func tenantID(p *problems, env map[string]string) string {
	v := env["VANTIGO_TENANT_ID"]
	if v == "" {
		return ""
	}
	if !ValidTenantID(v) {
		p.add("VANTIGO_TENANT_ID", `must be 1–63 characters of a–z, 0–9 and "-", not starting or ending with "-", and not "default", "vantigo-system" or a name starting "kube-"`)
		return ""
	}
	return v
}

// ValidTenantID reports whether id is a tenant ID VANTIGO_TENANT_ID accepts.
func ValidTenantID(id string) bool {
	if len(id) == 0 || len(id) > 63 || id[0] == '-' || id[len(id)-1] == '-' {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return id != "default" && id != "vantigo-system" && !strings.HasPrefix(id, "kube-")
}

func logLevel(p *problems, env map[string]string) slog.Level {
	switch strings.ToLower(env["LOG_LEVEL"]) {
	case "", "info":
		return slog.LevelInfo
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		p.add("LOG_LEVEL", `must be one of "debug", "info", "warn", "error"`)
		return slog.LevelInfo
	}
}

func branding(p *problems, env map[string]string) Branding {
	b := Branding{
		Title:        strings.TrimSpace(env["APP_TITLE"]),
		SupportPhone: strings.TrimSpace(env["APP_SUPPORT_PHONE"]),
		LogoURL:      linkField(p, env, "APP_LOGO_URL"),
		SupportURL:   linkField(p, env, "APP_SUPPORT_URL"),
	}
	if v := strings.TrimSpace(env["APP_SUPPORT_EMAIL"]); v != "" {
		if !ValidPlainAddress(v) {
			p.add("APP_SUPPORT_EMAIL", "must be a plain email address such as support@example.com")
		} else {
			b.SupportEmail = v
		}
	}
	return b
}

// ValidLink reports whether v is a value an href or src may carry: an absolute
// http(s) URL or a same-origin path. Anything else (javascript:,
// protocol-relative //host, or /\host, which a browser reads as //host) would
// end up in a link the SPA renders. Brands' support contacts use the same rule
// (brands design B37).
//
// A control character (a tab, a carriage return or a line feed among them) is
// refused anywhere in the value: browsers strip some of them from a URL, which
// turns "java\tscript:" or "/\t/host" into a different link than the one
// validated.
func ValidLink(v string) bool {
	for _, r := range v {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	if strings.HasPrefix(v, "/") && !strings.HasPrefix(v, "//") && !strings.HasPrefix(v, `/\`) {
		return true
	}
	u, err := url.Parse(v)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// ValidPlainAddress reports whether v is a plain e-mail address: one that
// equals its own parsed address, with no display name. It is also refused when
// it holds ?, & or %, which a quoted local part may legally carry but which
// would add a header or an escape to the mailto: link it ends up in.
func ValidPlainAddress(v string) bool {
	if strings.ContainsAny(v, "?&%") {
		return false
	}
	a, err := mail.ParseAddress(v)
	return err == nil && a.Address == v
}

// linkField accepts an absolute http(s) URL or a same-origin path (ValidLink).
func linkField(p *problems, env map[string]string, field string) string {
	v := strings.TrimSpace(env[field])
	if v == "" {
		return ""
	}
	if !ValidLink(v) {
		p.add(field, "must be an absolute http or https URL or a path starting with /")
		return ""
	}
	return v
}

// appSecret reads the process-wide key material. Its value is never included
// in a problem message: only its length is ever reported.
func appSecret(p *problems, env map[string]string) []byte {
	v := env["APP_SECRET"]
	if len(v) < 32 {
		p.add("APP_SECRET", "must be at least 32 bytes")
		return nil
	}
	return []byte(v)
}

// sessions parses the four session bounds and rejects a privileged bound
// looser than its standard counterpart, which would defeat the point of
// having a tighter pair for Owner and SystemAdmin sessions.
func sessions(p *problems, env map[string]string) SessionConfig {
	s := SessionConfig{
		Idle:               duration(p, env, "SESSION_IDLE_TIMEOUT", 8*time.Hour),
		PrivilegedIdle:     duration(p, env, "SESSION_PRIVILEGED_IDLE_TIMEOUT", 2*time.Hour),
		Absolute:           duration(p, env, "SESSION_ABSOLUTE_LIFETIME", 24*time.Hour),
		PrivilegedAbsolute: duration(p, env, "SESSION_PRIVILEGED_ABSOLUTE_LIFETIME", 8*time.Hour),
	}
	if s.PrivilegedIdle > s.Idle {
		p.add("SESSION_PRIVILEGED_IDLE_TIMEOUT", "must not exceed SESSION_IDLE_TIMEOUT")
	}
	if s.PrivilegedAbsolute > s.Absolute {
		p.add("SESSION_PRIVILEGED_ABSOLUTE_LIFETIME", "must not exceed SESSION_ABSOLUTE_LIFETIME")
	}
	return s
}

// ownersRequireMFA defaults to on in production and off in development: a
// compromised Owner or SystemAdmin password alone must not reach the control
// plane unless the operator has knowingly accepted that with
// OWNERS_ALLOW_INSECURE_NO_MFA (checked once both flags are parsed).
func ownersRequireMFA(p *problems, env map[string]string, c *Config) bool {
	return boolean(p, env, "OWNERS_REQUIRE_MFA", !c.IsDevelopment())
}

// boundedDuration is duration plus a [min,max] range. A syntactically valid
// duration outside the range is its own problem, reported once: duration
// already reports an unparsable or non-positive value.
func boundedDuration(p *problems, env map[string]string, field string, def, min, max time.Duration) time.Duration {
	d := duration(p, env, field, def)
	if d < min || d > max {
		p.add(field, "must be from %s to %s", min, max)
		return def
	}
	return d
}

// templatedURL falls back to def (typically derived from APP_URL) when unset,
// mirroring InvitationTokenService's same-origin default. Whichever URL is
// effective, every placeholder (such as "{token}") must appear in it
// literally, so the caller can substitute it safely.
func templatedURL(p *problems, env map[string]string, field, def string, placeholders ...string) string {
	v := env[field]
	if v == "" {
		v = def
	}
	for _, ph := range placeholders {
		if !strings.Contains(v, ph) {
			p.add(field, "must contain the %s placeholder", ph)
			return def
		}
	}
	return v
}

// mailConfig resolves the application mail driver. The "log" driver is a
// development convenience: invitation and password-reset mails carry bearer
// links, so writing them to the log anywhere else is a leak, not a feature.
// "cloudflare" reads only the CLOUDFLARE_EMAIL_* settings, "smtp" only the
// SMTP_* ones, so each driver's required settings are required only for it.
func mailConfig(p *problems, env map[string]string, c *Config) MailConfig {
	var m MailConfig
	switch env["MAIL_DRIVER"] {
	case "":
		if c.IsDevelopment() {
			m.Driver = "log"
		} else {
			m.Driver = "smtp"
		}
	case "smtp", "cloudflare":
		m.Driver = env["MAIL_DRIVER"]
	case "log":
		if !c.IsDevelopment() {
			p.add("MAIL_DRIVER", `must not be "log" outside development`)
		}
		m.Driver = "log"
	default:
		p.add("MAIL_DRIVER", `must be "smtp", "cloudflare" or "log"`)
		m.Driver = "smtp"
	}

	if m.Driver == "cloudflare" {
		if m.CloudflareAccountID = strings.TrimSpace(env["CLOUDFLARE_EMAIL_ACCOUNT_ID"]); m.CloudflareAccountID == "" {
			p.add("CLOUDFLARE_EMAIL_ACCOUNT_ID", "is required")
		} else if !cloudflareAccountIDPattern.MatchString(m.CloudflareAccountID) {
			p.add("CLOUDFLARE_EMAIL_ACCOUNT_ID", "must be the 32-character hexadecimal account ID from the Cloudflare dashboard")
		}
		if m.CloudflareAPIToken = strings.TrimSpace(env["CLOUDFLARE_EMAIL_API_TOKEN"]); m.CloudflareAPIToken == "" {
			p.add("CLOUDFLARE_EMAIL_API_TOKEN", "is required")
		}
		m.From = plainFromAddress(p, env, "CLOUDFLARE_EMAIL_FROM")
		return m
	}

	m.Username = env["SMTP_USERNAME"]
	m.Password = env["SMTP_PASSWORD"]
	m.Port = integer(p, env, "SMTP_PORT", 587, 1, 65535)

	if m.Driver == "smtp" {
		if m.Host = env["SMTP_HOST"]; m.Host == "" {
			p.add("SMTP_HOST", "is required")
		}
		m.From = plainFromAddress(p, env, "SMTP_FROM")
	}

	switch env["SMTP_TLS"] {
	case "":
		m.TLS = "starttls"
	case "implicit", "starttls", "none":
		m.TLS = env["SMTP_TLS"]
	default:
		p.add("SMTP_TLS", `must be "implicit", "starttls" or "none"`)
		m.TLS = "starttls"
	}

	return m
}

// cloudflareAccountIDPattern is the shape of a Cloudflare account ID. It
// becomes a path segment of the Email Service URL, so nothing else may pass.
var cloudflareAccountIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)

// plainFromAddress is the required sender address under key; the
// display-name form is refused, the name being the mail's own to set.
func plainFromAddress(p *problems, env map[string]string, key string) string {
	v := env[key]
	if v == "" {
		p.add(key, "is required")
		return ""
	}
	if a, err := mail.ParseAddress(v); err != nil || a.Address != v {
		p.add(key, "must be a plain email address such as noreply@example.com")
		return ""
	}
	return v
}

// entraAuthorityPattern and guidPattern mirror
// WorkforceOidcOptions.TryValidateEntraAuthority and its ClientId check.
var (
	entraAuthorityPattern = regexp.MustCompile(`^https://login\.microsoftonline\.com/([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})/v2\.0$`)
	guidPattern           = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)
)

// oidc resolves the one workforce OpenID Connect provider. OIDC_PROVIDER is
// the on/off switch: empty disables it (a nil *OIDCConfig), set enables it
// and every other OIDC_* setting is then validated for that provider.
// Mirrors WorkforceOidcOptions.FromAuthenticationOptions.
func oidc(p *problems, env map[string]string) *OIDCConfig {
	provider := env["OIDC_PROVIDER"]
	if provider == "" {
		if leftover := leftoverOIDCSettings(env); len(leftover) > 0 {
			p.add("OIDC_PROVIDER", "is required because %s", areSet(leftover))
		}
		return nil
	}
	if provider != "entra" && provider != "google" {
		p.add("OIDC_PROVIDER", `must be "entra" or "google"`)
		return nil
	}
	o := &OIDCConfig{Provider: provider}

	o.Authority = env["OIDC_AUTHORITY"]
	switch provider {
	case "entra":
		if !entraAuthorityPattern.MatchString(o.Authority) {
			p.add("OIDC_AUTHORITY", "must be exactly https://login.microsoftonline.com/<tenant-guid>/v2.0")
		}
	case "google":
		if o.Authority != "https://accounts.google.com" {
			p.add("OIDC_AUTHORITY", "must be exactly https://accounts.google.com")
		}
	}

	o.ClientID = env["OIDC_CLIENT_ID"]
	switch provider {
	case "entra":
		if !guidPattern.MatchString(o.ClientID) {
			p.add("OIDC_CLIENT_ID", "must be a GUID for the entra provider")
		}
	case "google":
		if !strings.HasSuffix(o.ClientID, ".apps.googleusercontent.com") {
			p.add("OIDC_CLIENT_ID", "must end with .apps.googleusercontent.com for the google provider")
		}
	}

	secret := env["OIDC_CLIENT_SECRET"]
	tokenFile := env["OIDC_WORKLOAD_IDENTITY_TOKEN_FILE"]
	if tokenFile == "" {
		tokenFile = env["AZURE_FEDERATED_TOKEN_FILE"]
	}
	switch {
	case secret != "" && tokenFile != "":
		p.add("OIDC_CLIENT_SECRET", "and OIDC_WORKLOAD_IDENTITY_TOKEN_FILE are mutually exclusive")
	case secret == "" && tokenFile == "":
		p.add("OIDC_CLIENT_SECRET", "or OIDC_WORKLOAD_IDENTITY_TOKEN_FILE is required")
	case secret != "":
		o.ClientSecret = secret
	case provider != "entra":
		p.add("OIDC_WORKLOAD_IDENTITY_TOKEN_FILE", "is supported only for the entra provider")
	case !filepath.IsAbs(tokenFile):
		p.add("OIDC_WORKLOAD_IDENTITY_TOKEN_FILE", "must be an absolute path")
	case !readableFile(tokenFile):
		p.add("OIDC_WORKLOAD_IDENTITY_TOKEN_FILE", "must be a readable file")
	default:
		o.WorkloadTokenFile = tokenFile
	}

	o.AllowedDomains = allowedDomains(p, env["OIDC_ALLOWED_DOMAINS"])
	switch provider {
	case "entra":
		if len(o.AllowedDomains) > 0 {
			p.add("OIDC_ALLOWED_DOMAINS", "is only valid for the google provider")
		}
	case "google":
		if len(o.AllowedDomains) == 0 {
			p.add("OIDC_ALLOWED_DOMAINS", "must list at least one domain for the google provider")
		}
	}

	if o.DisplayName = env["OIDC_DISPLAY_NAME"]; o.DisplayName == "" {
		o.DisplayName = "Workforce SSO"
	}

	return o
}

// leftoverOIDCFields are the settings that mean nothing while OIDC_PROVIDER
// is empty, mirroring WorkforceOidcOptions.FromAuthenticationOptions's own
// "contains provider settings but Enabled is false" rejection.
// AZURE_FEDERATED_TOKEN_FILE is deliberately excluded: it is a platform
// variable other software (workload identity federation) may set regardless
// of whether OIDC is configured at all.
var leftoverOIDCFields = []string{
	"OIDC_AUTHORITY", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET",
	"OIDC_WORKLOAD_IDENTITY_TOKEN_FILE", "OIDC_ALLOWED_DOMAINS", "OIDC_DISPLAY_NAME",
}

// areSet is "A is set", "A and B are set" or "A, B and C are set" for
// fields.
func areSet(fields []string) string {
	if len(fields) == 1 {
		return fields[0] + " is set"
	}
	return strings.Join(fields[:len(fields)-1], ", ") + " and " + fields[len(fields)-1] + " are set"
}

// leftoverOIDCSettings names (never their values) the settings left behind
// when OIDC_PROVIDER is empty.
func leftoverOIDCSettings(env map[string]string) []string {
	var leftover []string
	for _, field := range leftoverOIDCFields {
		if env[field] != "" {
			leftover = append(leftover, field)
		}
	}
	return leftover
}

// defaultWorkloadTokenDir is where the Azure workload identity webhook
// projects a token when nothing in the environment says otherwise.
const defaultWorkloadTokenDir = "/var/run/secrets/azure/tokens"

// workloadTokenDir is OIDC_WORKLOAD_IDENTITY_TOKEN_DIR: the directory a
// workload identity token file saved on the Single sign-on card must lie
// in, an absolute path, cleaned. An Owner names the file, so the
// deployment, not the Owner, bounds what the server will stat, open and
// read at every sign-in on their word. Unset, it is the directory of the
// token file the environment names — OIDC_WORKLOAD_IDENTITY_TOKEN_FILE,
// else AZURE_FEDERATED_TOKEN_FILE, which the workload identity webhook
// sets — and, with neither, the webhook's own directory,
// defaultWorkloadTokenDir. A token file the environment names must lie in
// it, which it does unless the two are set apart on purpose.
func workloadTokenDir(p *problems, env map[string]string, o *OIDCConfig) string {
	dir := env["OIDC_WORKLOAD_IDENTITY_TOKEN_DIR"]
	switch {
	case dir != "":
		if !filepath.IsAbs(dir) {
			p.add("OIDC_WORKLOAD_IDENTITY_TOKEN_DIR", "must be an absolute path")
			return ""
		}
		dir = filepath.Clean(dir)
	case filepath.IsAbs(env["OIDC_WORKLOAD_IDENTITY_TOKEN_FILE"]):
		dir = filepath.Dir(filepath.Clean(env["OIDC_WORKLOAD_IDENTITY_TOKEN_FILE"]))
	case filepath.IsAbs(env["AZURE_FEDERATED_TOKEN_FILE"]):
		dir = filepath.Dir(filepath.Clean(env["AZURE_FEDERATED_TOKEN_FILE"]))
	default:
		dir = defaultWorkloadTokenDir
	}
	if o != nil && o.WorkloadTokenFile != "" && !strings.HasPrefix(filepath.Clean(o.WorkloadTokenFile), InDirPrefix(dir)) {
		p.add("OIDC_WORKLOAD_IDENTITY_TOKEN_FILE", "must be a file in OIDC_WORKLOAD_IDENTITY_TOKEN_DIR")
	}
	return dir
}

// InDirPrefix is what a cleaned path must start with to lie inside dir, a
// cleaned absolute directory: dir with one trailing slash, so neither dir
// itself nor a sibling whose name merely begins with dir's passes. The
// test is lexical; a symbolic link inside dir may still lead out of it.
func InDirPrefix(dir string) string {
	return strings.TrimSuffix(dir, "/") + "/"
}

// readableFile reports whether path names a regular file this process can
// open for reading, mirroring WorkforceOidcOptions's own existence and
// readability check on the workload identity token file.
func readableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	_ = f.Close()
	return true
}

// dnsNamePattern is .NET's bare-DNS-name pattern for an allowed domain
// (WorkforceOidcOptions.NormalizeDomains) less its (?=.{1,253}$)
// lookahead, which RE2 lacks and allowedDomains checks as a length.
var dnsNamePattern = regexp.MustCompile(`^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)

// allowedDomains parses a comma list of bare DNS names as .NET's
// WorkforceOidcOptions.NormalizeDomains did
// (packages/configuration/Vantigo.Configuration/WorkforceOidcOptions.cs:183-198):
// each trimmed, its trailing dots stripped and lower-cased, then required
// to be 1 to 253 characters matching the bare-DNS-name pattern, so a URL,
// an address, a port, whitespace or a single label is refused; the result
// is distinct and in ordinal order. A blank entry between commas is
// skipped; one that is only dots is not blank and is refused. A refusal is
// reported once and names the variable, never a value.
func allowedDomains(p *problems, v string) []string {
	if v == "" {
		return nil
	}
	seen := map[string]bool{}
	invalid := false
	for _, raw := range strings.Split(v, ",") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		d := strings.ToLower(strings.TrimRight(strings.TrimSpace(raw), "."))
		if len(d) == 0 || len(d) > 253 || !dnsNamePattern.MatchString(d) {
			invalid = true
			continue
		}
		seen[d] = true
	}
	if invalid {
		p.add("OIDC_ALLOWED_DOMAINS", "must contain bare DNS names such as example.com")
	}
	out := make([]string, 0, len(seen))
	for d := range seen {
		out = append(out, d)
	}
	sort.Strings(out)
	if len(out) == 0 {
		return nil
	}
	return out
}

// scim resolves the static SCIM bearer credential. SCIM_TOKEN is the on/off
// switch: empty disables it (a nil *SCIMConfig). Mirrors
// StaticScimOptions.FromAuthenticationOptions, minus the file-based secret
// sources (not needed by this deployment shape).
func scim(p *problems, env map[string]string) *SCIMConfig {
	token := env["SCIM_TOKEN"]
	if token == "" {
		return nil
	}
	if containsWhitespace(token) {
		p.add("SCIM_TOKEN", "must not contain whitespace")
		return nil
	}
	s := &SCIMConfig{Token: token}

	previous := env["SCIM_PREVIOUS_TOKEN"]
	expiresRaw := env["SCIM_PREVIOUS_TOKEN_EXPIRES_AT"]
	if previous == "" {
		if expiresRaw != "" {
			p.add("SCIM_PREVIOUS_TOKEN_EXPIRES_AT", "requires SCIM_PREVIOUS_TOKEN")
		}
		return s
	}

	switch {
	case containsWhitespace(previous):
		p.add("SCIM_PREVIOUS_TOKEN", "must not contain whitespace")
	case previous == token:
		p.add("SCIM_PREVIOUS_TOKEN", "must differ from SCIM_TOKEN")
	default:
		s.PreviousToken = previous
	}

	switch expiresRaw {
	case "":
		p.add("SCIM_PREVIOUS_TOKEN_EXPIRES_AT", "is required when SCIM_PREVIOUS_TOKEN is set")
	default:
		t, err := time.Parse(time.RFC3339, expiresRaw)
		switch {
		case err != nil:
			p.add("SCIM_PREVIOUS_TOKEN_EXPIRES_AT", "must be an RFC 3339 timestamp")
		case !t.After(time.Now()):
			p.add("SCIM_PREVIOUS_TOKEN_EXPIRES_AT", "must be in the future")
		case t.After(time.Now().Add(24 * time.Hour)):
			p.add("SCIM_PREVIOUS_TOKEN_EXPIRES_AT", "must be at most 24h from now")
		default:
			s.PreviousTokenExpiresAt = t
		}
	}

	return s
}

func containsWhitespace(v string) bool {
	return strings.IndexFunc(v, unicode.IsSpace) >= 0
}

// bootstrapOwnerEmail is optional; the display-name form is refused so the
// value is exactly what the invitation is addressed to.
func bootstrapOwnerEmail(p *problems, env map[string]string) string {
	v := strings.TrimSpace(env["BOOTSTRAP_OWNER_EMAIL"])
	if v == "" {
		return ""
	}
	if a, err := mail.ParseAddress(v); err != nil || a.Address != v {
		p.add("BOOTSTRAP_OWNER_EMAIL", "must be a plain email address such as owner@example.com")
		return ""
	}
	return v
}

// management resolves the management listener. MANAGEMENT_PORT is the
// switch: set, the listener opens and serves the health probes to anyone who
// reaches it; MANAGEMENT_TOKEN then opens its other routes to a bearer of the
// token, and MANAGEMENT_USAGE_TOKEN the status and the usage alone. Without
// either, every other route answers 401. A token without a port is a mistake,
// and so is one value in both variables: the usage token would then reach
// everything.
func management(p *problems, env map[string]string, c *Config) *ManagementConfig {
	if env["MANAGEMENT_PORT"] == "" {
		for _, field := range []string{"MANAGEMENT_TOKEN", "MANAGEMENT_USAGE_TOKEN"} {
			if env[field] != "" {
				p.add("MANAGEMENT_PORT", "is required when %s is set", field)
			}
		}
		return nil
	}

	m := &ManagementConfig{Port: integer(p, env, "MANAGEMENT_PORT", 0, 1, 65535)}
	if m.Port != 0 && m.Port == c.Port {
		p.add("MANAGEMENT_PORT", "must differ from PORT")
	}
	m.Tokens = managementTokens(p, env, "MANAGEMENT_TOKEN")
	m.UsageTokens = managementTokens(p, env, "MANAGEMENT_USAGE_TOKEN")
	for _, token := range m.UsageTokens {
		if slices.Contains(m.Tokens, token) {
			p.add("MANAGEMENT_USAGE_TOKEN", "must differ from MANAGEMENT_TOKEN")
			break
		}
	}
	return m
}

// managementTokens reads field, one token or, while it is being changed, two
// separated by a comma (KR41). Each is held to the same rule.
func managementTokens(p *problems, env map[string]string, field string) []string {
	v := env[field]
	if v == "" {
		return nil
	}
	if containsWhitespace(v) {
		p.add(field, "must not contain whitespace")
		return nil
	}
	tokens := strings.Split(v, ",")
	if len(tokens) > 2 {
		p.add(field, "must be one token, or two separated by a comma")
		return nil
	}
	for _, token := range tokens {
		if len(token) < 32 {
			if len(tokens) == 1 {
				p.add(field, "must be at least 32 characters")
			} else {
				p.add(field, "must be at least 32 characters on each side of the comma")
			}
			return nil
		}
	}
	return tokens
}

// drainDelay reads SHUTDOWN_DRAIN_DELAY, which unlike the other durations
// may be 0 (its default: the shutdown starts at the signal, as it always
// has). It is bounded at 5 minutes, since the orchestrator's grace period
// must cover it and SHUTDOWN_TIMEOUT together.
func drainDelay(p *problems, env map[string]string) time.Duration {
	const field = "SHUTDOWN_DRAIN_DELAY"
	v := env[field]
	if v == "" {
		return 0
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 || d > 5*time.Minute {
		p.add(field, "must be a duration from 0s to 5m, such as 10s")
		return 0
	}
	return d
}

// trustedProxyCIDRs parses TRUSTED_PROXY_CIDRS, the peers whose
// X-Forwarded-* headers are honoured. Outside development, hops without a
// list is a problem: the forwarded headers are to be honoured only from a
// peer inside the list, and with none every peer could choose the client
// address the rate limits key on. Development keeps the hops-only
// behaviour, and server.New warns about it there.
func trustedProxyCIDRs(p *problems, env map[string]string, c *Config) []netip.Prefix {
	before := len(*p)
	out := prefixes(p, env, "TRUSTED_PROXY_CIDRS")
	if len(*p) == before && len(out) == 0 && c.TrustedProxyHops > 0 && !c.IsDevelopment() {
		p.add("TRUSTED_PROXY_HOPS", "requires TRUSTED_PROXY_CIDRS outside development: forwarded headers are honoured only from a peer inside that list")
	}
	return out
}

// knownModules are the business modules MODULES may enable: openapi.Modules
// (the contract names, the one place that list is written) less identity,
// which is always mounted and never appears in MODULES.
var knownModules = func() []string {
	out := make([]string, 0, len(openapi.Modules)-1)
	for _, m := range openapi.Modules {
		if m != "identity" {
			out = append(out, m)
		}
	}
	return out
}()

// defaultModules are enabled when MODULES is unset: every business module
// this binary can mount, which is exactly knownModules. A deployment that
// does not want one of them names the others in MODULES explicitly.
var defaultModules = knownModules

// modules parses MODULES, a comma list of business module names this
// deployment enables. Entries are trimmed and lower-cased; empty entries
// (from "a,,b" or surrounding commas) are ignored. An entry outside
// knownModules is a problem naming both the offending value and the known
// set. energy depends on customers, and so do communications and projects:
// enabling any of them without customers is its own problem, naming both.
// time depends on projects the same way (it reads contracts.ProjectDirectory,
// which only projects provides), and invoices on customers (its buyer comes
// from contracts.CustomerDirectory). entra depends on staff: it is
// contracts.IdentityProvisioner's provider, and Staff's accounts worker is
// the only caller of the slot, so entra without staff would hold a tenant's
// credential that nothing ever uses (Entra design D11). google depends on
// staff for the same reason (Google Workspace design G12): the provisioner
// it fills from delivery B on is called by Staff's accounts worker alone. meta
// depends on communications (Messenger design N9): it fills
// contracts.ChannelMessenger, which Communications' channels are the only
// caller of. planning depends on
// projects and on staff (planning design S25): it books Staff's people on
// Projects' projects, reading both through their contracts
// (contracts.ProjectDirectory and contracts.Workforce), and Customers comes
// with Projects. inventory depends on products (inventory design §8): it
// keeps stock of the catalog's variants, read and locked through
// contracts.ProductCatalog. orders depends on products, customers and
// invoices (orders design O9): its lines are the catalog's variants, its
// documents are a customer's, and its VAT codes and seller are Invoices'
// (contracts.SalesTax). manufacturing depends on products and inventory
// (manufacturing design M6): its BoMs and orders are the catalog's goods
// variants, read and locked through contracts.ProductCatalog, and every stock
// movement goes through Inventory's ledger (contracts.Stock and
// contracts.StockLedger). accounting depends on invoices (accounting design
// A1): its sales post from Invoices' journal and its company is Invoices'
// seller (contracts.SalesJournal, contracts.SalesTax), and Customers comes
// with Invoices. purchasing depends on accounting, inventory and products
// (purchasing design P8): its suppliers are Accounting's register
// (contracts.SupplierDirectory), its lines the catalog's variants and its
// receipts go through Inventory's ledger. agents depends on communications (virtual employees
// design, the module): its only role answers conversations. Identity is always
// mounted and is never listed here.
func modules(p *problems, env map[string]string) []string {
	v := env["MODULES"]
	if v == "" {
		return append([]string(nil), defaultModules...)
	}

	var out []string
	for _, raw := range strings.Split(v, ",") {
		name := strings.ToLower(strings.TrimSpace(raw))
		if name == "" {
			continue
		}
		if !slices.Contains(knownModules, name) {
			p.add("MODULES", "%q is not a known module; must be one of %s", name, strings.Join(knownModules, ", "))
			continue
		}
		out = append(out, name)
	}

	for _, rule := range moduleRequires {
		if !slices.Contains(out, rule.module) {
			continue
		}
		for _, needed := range rule.requires {
			if !slices.Contains(out, needed) {
				p.add("MODULES", "%s requires %s", rule.module, needed)
			}
		}
	}

	return out
}

// moduleRequires is the rule modules enforces, in the order its problems are
// reported: each module, then the modules MODULES must list beside it. Why
// each is required is modules' own comment. A module absent here requires
// nothing.
var moduleRequires = []struct {
	module   string
	requires []string
}{
	{"energy", []string{"customers"}},
	{"communications", []string{"customers"}},
	{"projects", []string{"customers"}},
	{"time", []string{"projects"}},
	{"invoices", []string{"customers"}},
	{"entra", []string{"staff"}},
	{"google", []string{"staff"}},
	{"meta", []string{"communications"}},
	{"agents", []string{"communications"}},
	{"planning", []string{"projects", "staff"}},
	{"inventory", []string{"products"}},
	{"orders", []string{"products", "customers", "invoices"}},
	{"manufacturing", []string{"products", "inventory"}},
	{"accounting", []string{"invoices"}},
	{"purchasing", []string{"accounting", "inventory", "products"}},
}

// ModuleRule is one business module MODULES may name, and the modules it
// requires beside it.
type ModuleRule struct {
	Key      string   `json:"key"`
	Requires []string `json:"requires"`
}

// ModuleRules answers every business module MODULES may name, in the
// binary's order, with the modules each requires: the rule modules enforces,
// read from no environment. A module that requires nothing has an empty
// Requires. Identity is always mounted and is not among them.
func ModuleRules() []ModuleRule {
	out := make([]ModuleRule, 0, len(knownModules))
	for _, key := range knownModules {
		rule := ModuleRule{Key: key, Requires: []string{}}
		for _, r := range moduleRequires {
			if r.module == key {
				rule.Requires = append(rule.Requires, r.requires...)
			}
		}
		out = append(out, rule)
	}
	return out
}

// workersInProcess parses WORKERS_IN_PROCESS, a strict "0"/"1" switch that
// defaults to 1 (on): single-container deployments run api and worker
// together unless an operator explicitly splits worker out into its own
// replicas (design §3.2), the opposite default from flag's off-by-default
// switches.
func workersInProcess(p *problems, env map[string]string) bool {
	return boolean(p, env, "WORKERS_IN_PROCESS", true)
}

// prefixes parses a comma list of CIDR prefixes. Empty means none.
func prefixes(p *problems, env map[string]string, field string) []netip.Prefix {
	v := env[field]
	if v == "" {
		return nil
	}
	var out []netip.Prefix
	for _, raw := range strings.Split(v, ",") {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		pfx, err := netip.ParsePrefix(raw)
		if err != nil {
			p.add(field, "must be a comma list of CIDR prefixes")
			return nil
		}
		out = append(out, pfx)
	}
	return out
}
