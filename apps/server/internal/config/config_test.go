package config

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// testAppSecret is a fixture value only: 32 bytes, never a real secret.
var testAppSecret = strings.Repeat("s", 32)

func validEnv() map[string]string {
	return map[string]string{
		"DATABASE_URL": "postgres://vantigo:secret@db.internal:5432/vantigo?sslmode=verify-full",
		"APP_URL":      "https://vantigo.example.com",
		"APP_SECRET":   testAppSecret,
		"SMTP_HOST":    "smtp.example.com",
		"SMTP_FROM":    "noreply@vantigo.example.com",
	}
}

// with returns a copy of env with the key/value pairs applied.
func with(env map[string]string, pairs ...string) map[string]string {
	out := make(map[string]string, len(env)+len(pairs)/2)
	for k, v := range env {
		out[k] = v
	}
	for i := 0; i+1 < len(pairs); i += 2 {
		out[pairs[i]] = pairs[i+1]
	}
	return out
}

func mustLoad(t *testing.T, env map[string]string) *Config {
	t.Helper()
	cfg, err := Load(env)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return cfg
}

func loadError(t *testing.T, env map[string]string) string {
	t.Helper()
	_, err := Load(env)
	if err == nil {
		t.Fatal("Load succeeded, want an error")
	}
	return err.Error()
}

// TestLoad_CommunicationsRetention pins the three retention settings
// (communications inventory §12.1): .NET's defaults of 365 days, 100 messages
// per batch and a 60-minute poll, and the bounds this file enforces where .NET
// silently clamps — a mistyped window is a startup error, not a retention
// policy nobody chose.
func TestLoad_CommunicationsRetention(t *testing.T) {
	cfg := mustLoad(t, validEnv())
	if cfg.CommunicationsRetentionDays != 365 {
		t.Errorf("CommunicationsRetentionDays = %d, want 365", cfg.CommunicationsRetentionDays)
	}
	if cfg.CommunicationsRetentionBatchSize != 100 {
		t.Errorf("CommunicationsRetentionBatchSize = %d, want 100", cfg.CommunicationsRetentionBatchSize)
	}
	if cfg.CommunicationsRetentionPoll != time.Hour {
		t.Errorf("CommunicationsRetentionPoll = %v, want 1h", cfg.CommunicationsRetentionPoll)
	}

	tuned := mustLoad(t, with(validEnv(),
		"COMMUNICATIONS_RETENTION_DAYS", "30",
		"COMMUNICATIONS_RETENTION_BATCH_SIZE", "1000",
		"COMMUNICATIONS_RETENTION_POLL", "5m"))
	if tuned.CommunicationsRetentionDays != 30 {
		t.Errorf("CommunicationsRetentionDays = %d, want 30", tuned.CommunicationsRetentionDays)
	}
	if tuned.CommunicationsRetentionBatchSize != 1000 {
		t.Errorf("CommunicationsRetentionBatchSize = %d, want 1000", tuned.CommunicationsRetentionBatchSize)
	}
	if tuned.CommunicationsRetentionPoll != 5*time.Minute {
		t.Errorf("CommunicationsRetentionPoll = %v, want 5m", tuned.CommunicationsRetentionPoll)
	}

	for _, bad := range [][2]string{
		{"COMMUNICATIONS_RETENTION_DAYS", "0"},
		{"COMMUNICATIONS_RETENTION_BATCH_SIZE", "1001"},
		{"COMMUNICATIONS_RETENTION_POLL", "0s"},
	} {
		if msg := loadError(t, with(validEnv(), bad[0], bad[1])); !strings.Contains(msg, bad[0]) {
			t.Errorf("%s=%q: error %q does not name the field", bad[0], bad[1], msg)
		}
	}
}

// TestLoad_CommunicationsInboundMaxBytes pins the largest inbound message
// the mailbox sync imports (COMMUNICATIONS_INBOUND_MAX_BYTES, delivery D's
// reading 24): 25 MiB by default, bounded to [1 MiB, 150 MiB] — Graph's
// attachment ceiling —, and a value outside the bounds or not a number is a
// startup error that names the variable.
func TestLoad_CommunicationsInboundMaxBytes(t *testing.T) {
	if got := mustLoad(t, validEnv()).CommunicationsInboundMaxBytes; got != 25*1024*1024 {
		t.Errorf("CommunicationsInboundMaxBytes = %d, want 25 MiB", got)
	}
	for _, edge := range []int64{1024 * 1024, 150 * 1024 * 1024} {
		cfg := mustLoad(t, with(validEnv(), "COMMUNICATIONS_INBOUND_MAX_BYTES", strconv.FormatInt(edge, 10)))
		if cfg.CommunicationsInboundMaxBytes != edge {
			t.Errorf("CommunicationsInboundMaxBytes = %d, want %d", cfg.CommunicationsInboundMaxBytes, edge)
		}
	}
	for _, bad := range []string{"1048575", "157286401", "25MiB", "-1"} {
		if msg := loadError(t, with(validEnv(), "COMMUNICATIONS_INBOUND_MAX_BYTES", bad)); !strings.Contains(msg, "COMMUNICATIONS_INBOUND_MAX_BYTES") {
			t.Errorf("COMMUNICATIONS_INBOUND_MAX_BYTES=%q: error %q does not name the field", bad, msg)
		}
	}
}

func TestLoad_MinimalProductionConfigGetsDefaults(t *testing.T) {
	cfg := mustLoad(t, validEnv())

	if cfg.Env != Production || cfg.IsDevelopment() {
		t.Errorf("Env = %q, want production", cfg.Env)
	}
	if !cfg.UsesHTTPS() {
		t.Error("UsesHTTPS = false, want true for an https APP_URL")
	}
	if cfg.MigrationsDatabaseURL != cfg.DatabaseURL {
		t.Errorf("MigrationsDatabaseURL = %q, want DATABASE_URL", cfg.MigrationsDatabaseURL)
	}
	if cfg.AppOrigin != "https://vantigo.example.com" || cfg.AppHostname != "vantigo.example.com" {
		t.Errorf("AppOrigin/AppHostname = %q/%q", cfg.AppOrigin, cfg.AppHostname)
	}
	if cfg.BasePath != "" || cfg.Port != 8080 || cfg.TrustedProxyHops != 0 {
		t.Errorf("BasePath/Port/TrustedProxyHops = %q/%d/%d", cfg.BasePath, cfg.Port, cfg.TrustedProxyHops)
	}
	if cfg.ShutdownTimeout != 30*time.Second || cfg.LogLevel != slog.LevelInfo {
		t.Errorf("ShutdownTimeout/LogLevel = %v/%v", cfg.ShutdownTimeout, cfg.LogLevel)
	}
	if cfg.CSPReportOnly {
		t.Error("CSP_REPORT_ONLY defaults to on, want off")
	}
	if !cfg.WorkersInProcess {
		t.Error("WorkersInProcess defaults to off, want on")
	}
}

func TestLoad_ReportsEveryProblemAtOnce(t *testing.T) {
	msg := loadError(t, map[string]string{
		"APP_URL":            "not a url",
		"PORT":               "0",
		"SHUTDOWN_TIMEOUT":   "soon",
		"TRUSTED_PROXY_HOPS": "-1",
	})

	if !strings.HasPrefix(msg, "invalid configuration:\n  ") {
		t.Errorf("error does not start with the heading: %q", msg)
	}
	for _, want := range []string{
		"DATABASE_URL: is required",
		"APP_URL: must be an absolute http or https URL",
		"PORT: must be an integer from 1 to 65535",
		"SHUTDOWN_TIMEOUT: must be a positive duration",
		"TRUSTED_PROXY_HOPS: must be an integer from 0 to 10",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("error is missing %q:\n%s", want, msg)
		}
	}
}

func TestLoad_AppURL(t *testing.T) {
	accepted := []struct{ raw, origin, hostname string }{
		{"https://Vantigo.Example.com/", "https://vantigo.example.com", "vantigo.example.com"},
		{"https://vantigo.example.com:8443", "https://vantigo.example.com:8443", "vantigo.example.com"},
		{"https://[2001:db8::1]:8443", "https://[2001:db8::1]:8443", "2001:db8::1"},
	}
	for _, tc := range accepted {
		t.Run(tc.raw, func(t *testing.T) {
			cfg := mustLoad(t, with(validEnv(), "APP_URL", tc.raw))
			if cfg.AppOrigin != tc.origin || cfg.AppHostname != tc.hostname {
				t.Errorf("got %q/%q, want %q/%q", cfg.AppOrigin, cfg.AppHostname, tc.origin, tc.hostname)
			}
		})
	}

	rejected := []struct{ raw, want string }{
		{"ftp://vantigo.example.com", "APP_URL: must be an absolute http or https URL"},
		{"vantigo.example.com", "APP_URL: must be an absolute http or https URL"},
		{"https://vantigo.example.com/app", "APP_URL: must be an origin only"},
		{"https://user:pw@vantigo.example.com", "APP_URL: must be an origin only"},
		{"https://vantigo.example.com/?x=1", "APP_URL: must be an origin only"},
	}
	for _, tc := range rejected {
		t.Run(tc.raw, func(t *testing.T) {
			if msg := loadError(t, with(validEnv(), "APP_URL", tc.raw)); !strings.Contains(msg, tc.want) {
				t.Errorf("error %q does not contain %q", msg, tc.want)
			}
		})
	}
}

// Transport — http or https, TLS or plaintext to PostgreSQL and SMTP — is
// the operator's choice per deployment. Load accepts every combination in
// every environment; only the cookie Secure attribute follows from it.
func TestLoad_TransportIsTheOperatorsChoice(t *testing.T) {
	// pgconn reads PGSSLMODE from the process environment; a developer's
	// shell must not change what these cases mean.
	t.Setenv("PGSSLMODE", "")

	tests := []struct {
		name    string
		env     map[string]string
		wantErr string // empty: must load
	}{
		{"production accepts a plaintext http APP_URL", with(validEnv(), "APP_URL", "http://vantigo.example.com"), ""},
		{"production accepts SMTP_TLS=none", with(validEnv(), "SMTP_TLS", "none"), ""},
		// A same-host or private-network PostgreSQL has no certificate
		// authority to verify against; the choice is made on the connection
		// string alone.
		{"production accepts sslmode=disable", with(validEnv(), "DATABASE_URL", "postgres://v:s@db/v?sslmode=disable"), ""},
		{"production accepts sslmode=require", with(validEnv(), "DATABASE_URL", "postgres://v:s@db/v?sslmode=require"), ""},
		{"production accepts no sslmode at all", with(validEnv(), "DATABASE_URL", "postgres://v:s@db/v"), ""},
		{"production accepts sslmode=verify-full", with(validEnv(), "DATABASE_URL", "postgres://v:s@db/v?sslmode=verify-full"), ""},
		{"production accepts a plaintext migrations URL", with(validEnv(), "MIGRATIONS_DATABASE_URL", "postgres://o:s@db/v?sslmode=disable"), ""},
		// A Unix domain socket is the same-host transport; pgx (like libpq)
		// ignores every ssl setting on it, so it must load in production.
		{"production accepts a Unix socket in keyword form", with(validEnv(), "DATABASE_URL", "host=/var/run/postgresql user=v dbname=v"), ""},
		{"production accepts a Unix socket in URL form", with(validEnv(), "DATABASE_URL", "postgres://v:s@/v?host=/var/run/postgresql"), ""},
		{"production accepts a Unix socket with sslmode=disable", with(validEnv(), "DATABASE_URL", "postgres://v:s@/v?host=/var/run/postgresql&sslmode=disable"), ""},
		{"production accepts a TCP host with a Unix socket fallback", with(validEnv(), "DATABASE_URL", "host=db,/var/run/postgresql user=v dbname=v sslmode=verify-full"), ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Load(tc.env)
			switch {
			case tc.wantErr == "" && err != nil:
				t.Fatalf("Load: %v", err)
			case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
				t.Fatalf("error = %v, want it to contain %q", err, tc.wantErr)
			}
		})
	}
}

// The connection string is still parsed the way pgx will parse it, so a
// malformed one fails configuration rather than the first connection.
func TestLoad_MalformedDatabaseURLIsRejectedByName(t *testing.T) {
	for _, field := range []string{"DATABASE_URL", "MIGRATIONS_DATABASE_URL"} {
		msg := loadError(t, with(validEnv(), field, "host=db user=v dbname=v sslmode=bogus"))
		if want := field + ": is not a valid PostgreSQL connection string"; !strings.Contains(msg, want) {
			t.Errorf("error = %q, want it to contain %q", msg, want)
		}
	}
}

func TestLoad_InvalidDatabaseURLNeverEchoesTheSecret(t *testing.T) {
	msg := loadError(t, with(validEnv(), "DATABASE_URL", "postgres://vantigo:hunter2@db/v?sslmode=bogus"))

	if !strings.Contains(msg, "DATABASE_URL: is not a valid PostgreSQL connection string") {
		t.Errorf("error = %q", msg)
	}
	if strings.Contains(msg, "hunter2") {
		t.Errorf("error leaks the password: %q", msg)
	}
}

func TestNormalizeBasePath(t *testing.T) {
	for raw, want := range map[string]string{
		"":             "",
		"/":            "",
		"vantigo":      "/vantigo",
		"/vantigo/":    "/vantigo",
		"  /a/b/  ":    "/a/b",
		"/erp/vantigo": "/erp/vantigo",
	} {
		if got := NormalizeBasePath(raw); got != want {
			t.Errorf("NormalizeBasePath(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestLoad_BasePath(t *testing.T) {
	if got := mustLoad(t, with(validEnv(), "APP_BASE_PATH", "vantigo/")).BasePath; got != "/vantigo" {
		t.Errorf("BasePath = %q, want /vantigo", got)
	}
	for _, raw := range []string{"/a b", "/../x", "/a//b", "/a?b", "/."} {
		if msg := loadError(t, with(validEnv(), "APP_BASE_PATH", raw)); !strings.Contains(msg, "APP_BASE_PATH: must be a path like /vantigo") {
			t.Errorf("APP_BASE_PATH=%q: error %q", raw, msg)
		}
	}
}

func TestLoad_FlagsAreStrict(t *testing.T) {
	if msg := loadError(t, with(validEnv(), "CSP_REPORT_ONLY", "true")); !strings.Contains(msg, `CSP_REPORT_ONLY: must be "0" or "1"`) {
		t.Errorf("error = %q", msg)
	}
	if !mustLoad(t, with(validEnv(), "CSP_REPORT_ONLY", "1")).CSPReportOnly {
		t.Error("CSP_REPORT_ONLY=1 did not enable report-only mode")
	}
}

// TestLoad_Idempotency proves IDEMPOTENCY_ENABLED defaults on and is a strict
// "0"/"1" switch (idempotency design I9).
func TestLoad_Idempotency(t *testing.T) {
	if !mustLoad(t, validEnv()).IdempotencyEnabled {
		t.Error("IDEMPOTENCY_ENABLED unset did not default to on")
	}
	if mustLoad(t, with(validEnv(), "IDEMPOTENCY_ENABLED", "0")).IdempotencyEnabled {
		t.Error("IDEMPOTENCY_ENABLED=0 did not switch it off")
	}
	if msg := loadError(t, with(validEnv(), "IDEMPOTENCY_ENABLED", "yes")); !strings.Contains(msg, `IDEMPOTENCY_ENABLED: must be "0" or "1"`) {
		t.Errorf("error = %q", msg)
	}
}

// TestLoad_OAuth proves OAUTH_ENABLED defaults on and is a strict "0"/"1"
// switch (OAuth connections design C24, A24), and that the issuer, the
// resource and its metadata URL are built from APP_URL with a default port
// dropped and APP_BASE_PATH inserted (A12, A13).
func TestLoad_OAuth(t *testing.T) {
	if !mustLoad(t, validEnv()).OAuthEnabled {
		t.Error("OAUTH_ENABLED unset did not default to on")
	}
	if mustLoad(t, with(validEnv(), "OAUTH_ENABLED", "0")).OAuthEnabled {
		t.Error("OAUTH_ENABLED=0 did not switch it off")
	}
	if msg := loadError(t, with(validEnv(), "OAUTH_ENABLED", "yes")); !strings.Contains(msg, `OAUTH_ENABLED: must be "0" or "1"`) {
		t.Errorf("error = %q", msg)
	}
	for _, c := range []struct{ url, base, issuer, resource, metadata string }{
		{"https://Vantigo.Example.com", "", "https://vantigo.example.com", "https://vantigo.example.com/api/mcp",
			"https://vantigo.example.com/.well-known/oauth-protected-resource/api/mcp"},
		{"https://vantigo.example.com:443", "/erp", "https://vantigo.example.com/erp", "https://vantigo.example.com/erp/api/mcp",
			"https://vantigo.example.com/.well-known/oauth-protected-resource/erp/api/mcp"},
		{"https://vantigo.example.com:8443", "", "https://vantigo.example.com:8443", "https://vantigo.example.com:8443/api/mcp",
			"https://vantigo.example.com:8443/.well-known/oauth-protected-resource/api/mcp"},
		{"http://localhost:80", "", "http://localhost", "http://localhost/api/mcp", "http://localhost/.well-known/oauth-protected-resource/api/mcp"},
		{"http://localhost:443", "", "http://localhost:443", "http://localhost:443/api/mcp", "http://localhost:443/.well-known/oauth-protected-resource/api/mcp"},
	} {
		env := with(validEnv(), "APP_URL", c.url)
		if c.base != "" {
			env = with(env, "APP_BASE_PATH", c.base)
		}
		cfg := mustLoad(t, env)
		if cfg.OAuthIssuer != c.issuer || cfg.OAuthResource != c.resource || cfg.OAuthResourceMetadata != c.metadata {
			t.Errorf("%s %s: %q %q %q", c.url, c.base, cfg.OAuthIssuer, cfg.OAuthResource, cfg.OAuthResourceMetadata)
		}
	}
}

// TestLoad_MCP proves MCP_ENABLED defaults on and is a strict "0"/"1" switch
// (MCP server design M4).
func TestLoad_MCP(t *testing.T) {
	if !mustLoad(t, validEnv()).MCPEnabled {
		t.Error("MCP_ENABLED unset did not default to on")
	}
	if mustLoad(t, with(validEnv(), "MCP_ENABLED", "0")).MCPEnabled {
		t.Error("MCP_ENABLED=0 did not switch it off")
	}
	if msg := loadError(t, with(validEnv(), "MCP_ENABLED", "yes")); !strings.Contains(msg, `MCP_ENABLED: must be "0" or "1"`) {
		t.Errorf("error = %q", msg)
	}
}

// TestLoad_Live proves LIVE_ENABLED defaults on and is a strict "0"/"1"
// switch, and that LIVE_DATABASE_URL is optional, validated as a connection
// string, and left empty (the hub then uses DATABASE_URL) when unset.
func TestLoad_Live(t *testing.T) {
	cfg := mustLoad(t, validEnv())
	if !cfg.LiveEnabled {
		t.Error("LIVE_ENABLED unset did not default to on")
	}
	if cfg.LiveDatabaseURL != "" {
		t.Errorf("LiveDatabaseURL = %q unset, want empty", cfg.LiveDatabaseURL)
	}
	if mustLoad(t, with(validEnv(), "LIVE_ENABLED", "0")).LiveEnabled {
		t.Error("LIVE_ENABLED=0 did not disable it")
	}
	if msg := loadError(t, with(validEnv(), "LIVE_ENABLED", "false")); !strings.Contains(msg, `LIVE_ENABLED: must be "0" or "1"`) {
		t.Errorf("error = %q", msg)
	}
	direct := "postgres://vantigo:live-pw-value@db.internal:5432/vantigo?sslmode=disable"
	if got := mustLoad(t, with(validEnv(), "LIVE_DATABASE_URL", direct)).LiveDatabaseURL; got != direct {
		t.Errorf("LiveDatabaseURL = %q, want %q", got, direct)
	}
	if msg := loadError(t, with(validEnv(), "LIVE_DATABASE_URL", "postgres://%zz")); !strings.Contains(msg, "LIVE_DATABASE_URL: is not a valid PostgreSQL connection string") {
		t.Errorf("error = %q", msg)
	}
	if printed := fmt.Sprintf("%+v", mustLoad(t, with(validEnv(), "LIVE_DATABASE_URL", direct))); strings.Contains(printed, "live-pw-value") {
		t.Errorf("LIVE_DATABASE_URL's password is printed: %s", printed)
	}
}

// TestLoad_WorkersInProcess proves the opposite default from flag's
// off-by-default switches (design §3.2: single-container deployments run
// api and worker together unless split out), and that it stays a strict
// "0"/"1" switch like every other one.
func TestLoad_WorkersInProcess(t *testing.T) {
	if !mustLoad(t, validEnv()).WorkersInProcess {
		t.Error("WORKERS_IN_PROCESS unset did not default to on")
	}
	if mustLoad(t, with(validEnv(), "WORKERS_IN_PROCESS", "0")).WorkersInProcess {
		t.Error("WORKERS_IN_PROCESS=0 did not disable it")
	}
	if !mustLoad(t, with(validEnv(), "WORKERS_IN_PROCESS", "1")).WorkersInProcess {
		t.Error("WORKERS_IN_PROCESS=1 did not enable it")
	}
	if msg := loadError(t, with(validEnv(), "WORKERS_IN_PROCESS", "true")); !strings.Contains(msg, `WORKERS_IN_PROCESS: must be "0" or "1"`) {
		t.Errorf("error = %q", msg)
	}
}

func TestLoad_Branding(t *testing.T) {
	cfg := mustLoad(t, with(validEnv(),
		"APP_TITLE", "  Acme ERP  ",
		"APP_LOGO_URL", "/logo.svg",
		"APP_SUPPORT_EMAIL", "help@acme.test",
		"APP_SUPPORT_PHONE", " +47 123 45 678 ",
		"APP_SUPPORT_URL", "https://support.acme.test",
	))
	want := Branding{Title: "Acme ERP", LogoURL: "/logo.svg", SupportEmail: "help@acme.test", SupportPhone: "+47 123 45 678", SupportURL: "https://support.acme.test"}
	if cfg.Branding != want {
		t.Errorf("Branding = %+v, want %+v", cfg.Branding, want)
	}

	// /\host is //host to a browser, so it is no same-origin path either.
	if msg := loadError(t, with(validEnv(), "APP_LOGO_URL", `/\evil.example`)); !strings.Contains(msg, "APP_LOGO_URL: must be an absolute http or https URL or a path starting with /") {
		t.Errorf("error = %q", msg)
	}

	msg := loadError(t, with(validEnv(),
		"APP_LOGO_URL", "javascript:alert(1)",
		"APP_SUPPORT_URL", "//evil.example",
		"APP_SUPPORT_EMAIL", "Help <help@acme.test>",
	))
	for _, want := range []string{
		"APP_LOGO_URL: must be an absolute http or https URL or a path starting with /",
		"APP_SUPPORT_URL: must be an absolute http or https URL or a path starting with /",
		"APP_SUPPORT_EMAIL: must be a plain email address",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("error is missing %q:\n%s", want, msg)
		}
	}
}

func TestLoad_EnvAndLogLevel(t *testing.T) {
	if got := mustLoad(t, with(validEnv(), "LOG_LEVEL", "debug")).LogLevel; got != slog.LevelDebug {
		t.Errorf("LogLevel = %v, want debug", got)
	}
	msg := loadError(t, with(validEnv(), "LOG_LEVEL", "verbose", "APP_ENV", "staging"))
	for _, want := range []string{
		`LOG_LEVEL: must be one of "debug", "info", "warn", "error"`,
		`APP_ENV: must be "production" or "development"`,
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("error is missing %q:\n%s", want, msg)
		}
	}
}

func TestLoad_TenantID(t *testing.T) {
	if got := mustLoad(t, validEnv()).TenantID; got != "" {
		t.Errorf("TenantID unset = %q, want empty", got)
	}
	for _, ok := range []string{"acme", "a", "acme-norge-2", strings.Repeat("a", 63), "kube", "defaults"} {
		if got := mustLoad(t, with(validEnv(), "VANTIGO_TENANT_ID", ok)).TenantID; got != ok {
			t.Errorf("TenantID %q = %q", ok, got)
		}
	}
	for _, bad := range []string{"Acme", "-acme", "acme-", "ac_me", "acme.no", strings.Repeat("a", 64),
		"default", "kube-system", "kube-public", "vantigo-system", "æøå"} {
		msg := loadError(t, with(validEnv(), "VANTIGO_TENANT_ID", bad))
		if !strings.Contains(msg, "VANTIGO_TENANT_ID: must be 1–63 characters") {
			t.Errorf("VANTIGO_TENANT_ID=%q: error is missing the rule:\n%s", bad, msg)
		}
	}
}

func TestLoad_IdentityDefaults(t *testing.T) {
	cfg := mustLoad(t, validEnv())

	if len(cfg.AppSecret) != 32 || string(cfg.AppSecret) != testAppSecret {
		t.Errorf("AppSecret = %q, want %q", cfg.AppSecret, testAppSecret)
	}
	wantSessions := SessionConfig{Idle: 8 * time.Hour, PrivilegedIdle: 2 * time.Hour, Absolute: 24 * time.Hour, PrivilegedAbsolute: 8 * time.Hour}
	if cfg.Sessions != wantSessions {
		t.Errorf("Sessions = %+v, want %+v", cfg.Sessions, wantSessions)
	}
	if !cfg.OwnersRequireMFA || cfg.OwnersAllowInsecureNoMFA {
		t.Errorf("OwnersRequireMFA/OwnersAllowInsecureNoMFA = %v/%v, want true/false in production", cfg.OwnersRequireMFA, cfg.OwnersAllowInsecureNoMFA)
	}
	if cfg.MFAIssuer != "Vantigo" {
		t.Errorf("MFAIssuer = %q, want Vantigo", cfg.MFAIssuer)
	}
	if cfg.InvitationLifetime != 168*time.Hour {
		t.Errorf("InvitationLifetime = %v, want 168h", cfg.InvitationLifetime)
	}
	if want := "https://vantigo.example.com/invitations/accept?token={token}"; cfg.InvitationAcceptURL != want {
		t.Errorf("InvitationAcceptURL = %q, want the same-origin default %q", cfg.InvitationAcceptURL, want)
	}
	if want := "https://vantigo.example.com/password-reset?email={email}&token={token}"; cfg.PasswordResetURL != want {
		t.Errorf("PasswordResetURL = %q, want the same-origin default %q", cfg.PasswordResetURL, want)
	}
	wantMail := MailConfig{Driver: "smtp", Host: "smtp.example.com", Port: 587, From: "noreply@vantigo.example.com", TLS: "starttls"}
	if cfg.Mail != wantMail {
		t.Errorf("Mail = %+v, want %+v", cfg.Mail, wantMail)
	}
	if cfg.OIDC != nil {
		t.Errorf("OIDC = %+v, want nil (disabled)", cfg.OIDC)
	}
	if cfg.SCIM != nil {
		t.Errorf("SCIM = %+v, want nil (disabled)", cfg.SCIM)
	}
	if cfg.TrustedProxyCIDRs != nil {
		t.Errorf("TrustedProxyCIDRs = %v, want none", cfg.TrustedProxyCIDRs)
	}

	dev := mustLoad(t, with(validEnv(), "APP_ENV", "development"))
	if dev.OwnersRequireMFA {
		t.Error("OwnersRequireMFA = true, want false in development")
	}
	if dev.Mail.Driver != "log" {
		t.Errorf("Mail.Driver = %q, want log in development", dev.Mail.Driver)
	}
}

func TestLoad_AppSecret(t *testing.T) {
	msg := loadError(t, with(validEnv(), "APP_SECRET", ""))
	if !strings.Contains(msg, "APP_SECRET: must be at least 32 bytes") {
		t.Errorf("error = %q", msg)
	}

	short := "top-secret-but-short"
	msg = loadError(t, with(validEnv(), "APP_SECRET", short))
	if !strings.Contains(msg, "APP_SECRET: must be at least 32 bytes") {
		t.Errorf("error = %q", msg)
	}
	if strings.Contains(msg, short) {
		t.Errorf("error leaks the secret value: %q", msg)
	}

	cfg := mustLoad(t, with(validEnv(), "APP_SECRET", testAppSecret+"x"))
	if string(cfg.AppSecret) != testAppSecret+"x" {
		t.Errorf("AppSecret = %q", cfg.AppSecret)
	}
}

func TestLoad_Sessions(t *testing.T) {
	cfg := mustLoad(t, with(validEnv(),
		"SESSION_IDLE_TIMEOUT", "10h",
		"SESSION_PRIVILEGED_IDLE_TIMEOUT", "1h",
		"SESSION_ABSOLUTE_LIFETIME", "48h",
		"SESSION_PRIVILEGED_ABSOLUTE_LIFETIME", "4h",
	))
	want := SessionConfig{Idle: 10 * time.Hour, PrivilegedIdle: time.Hour, Absolute: 48 * time.Hour, PrivilegedAbsolute: 4 * time.Hour}
	if cfg.Sessions != want {
		t.Errorf("Sessions = %+v, want %+v", cfg.Sessions, want)
	}

	for _, field := range []string{"SESSION_IDLE_TIMEOUT", "SESSION_PRIVILEGED_IDLE_TIMEOUT", "SESSION_ABSOLUTE_LIFETIME", "SESSION_PRIVILEGED_ABSOLUTE_LIFETIME"} {
		for _, bad := range []string{"0", "-1h"} {
			if msg := loadError(t, with(validEnv(), field, bad)); !strings.Contains(msg, field+": must be a positive duration") {
				t.Errorf("%s=%q: error %q", field, bad, msg)
			}
		}
	}

	if msg := loadError(t, with(validEnv(), "SESSION_PRIVILEGED_IDLE_TIMEOUT", "9h")); !strings.Contains(msg, "SESSION_PRIVILEGED_IDLE_TIMEOUT: must not exceed SESSION_IDLE_TIMEOUT") {
		t.Errorf("error = %q", msg)
	}
	if msg := loadError(t, with(validEnv(), "SESSION_PRIVILEGED_ABSOLUTE_LIFETIME", "25h")); !strings.Contains(msg, "SESSION_PRIVILEGED_ABSOLUTE_LIFETIME: must not exceed SESSION_ABSOLUTE_LIFETIME") {
		t.Errorf("error = %q", msg)
	}
}

func TestLoad_OwnersRequireMFA(t *testing.T) {
	if msg := loadError(t, with(validEnv(), "OWNERS_REQUIRE_MFA", "0")); !strings.Contains(msg, "OWNERS_REQUIRE_MFA: must not be 0 outside development") {
		t.Errorf("error = %q", msg)
	}
	if cfg := mustLoad(t, with(validEnv(), "OWNERS_REQUIRE_MFA", "0", "OWNERS_ALLOW_INSECURE_NO_MFA", "1")); cfg.OwnersRequireMFA {
		t.Error("OwnersRequireMFA = true, want false")
	}
	if cfg := mustLoad(t, with(validEnv(), "APP_ENV", "development", "OWNERS_REQUIRE_MFA", "0")); cfg.OwnersRequireMFA {
		t.Error("OwnersRequireMFA = true, want false in development")
	}
	if msg := loadError(t, with(validEnv(), "OWNERS_REQUIRE_MFA", "yes")); !strings.Contains(msg, `OWNERS_REQUIRE_MFA: must be "0" or "1"`) {
		t.Errorf("error = %q", msg)
	}
}

func TestLoad_MFAIssuer(t *testing.T) {
	if cfg := mustLoad(t, with(validEnv(), "MFA_ISSUER", "Acme Corp")); cfg.MFAIssuer != "Acme Corp" {
		t.Errorf("MFAIssuer = %q", cfg.MFAIssuer)
	}
}

func TestLoad_InvitationLifetime(t *testing.T) {
	if cfg := mustLoad(t, with(validEnv(), "INVITATION_LIFETIME", "72h")); cfg.InvitationLifetime != 72*time.Hour {
		t.Errorf("InvitationLifetime = %v", cfg.InvitationLifetime)
	}
	for _, bad := range []string{"1h", "800h"} {
		if msg := loadError(t, with(validEnv(), "INVITATION_LIFETIME", bad)); !strings.Contains(msg, "INVITATION_LIFETIME: must be from 24h") {
			t.Errorf("INVITATION_LIFETIME=%q: error %q", bad, msg)
		}
	}
}

func TestLoad_InvitationAcceptURL(t *testing.T) {
	if cfg := mustLoad(t, with(validEnv(), "INVITATION_ACCEPT_URL", "")); cfg.InvitationAcceptURL == "" || !strings.Contains(cfg.InvitationAcceptURL, "{token}") {
		t.Errorf("InvitationAcceptURL = %q, want the APP_URL-derived default when unset", cfg.InvitationAcceptURL)
	}
	if cfg := mustLoad(t, with(validEnv(), "INVITATION_ACCEPT_URL", "https://accept.example.com/i?token={token}")); cfg.InvitationAcceptURL != "https://accept.example.com/i?token={token}" {
		t.Errorf("InvitationAcceptURL = %q", cfg.InvitationAcceptURL)
	}
	if msg := loadError(t, with(validEnv(), "INVITATION_ACCEPT_URL", "https://vantigo.example.com/invitations/accept")); !strings.Contains(msg, "INVITATION_ACCEPT_URL: must contain the {token} placeholder") {
		t.Errorf("error = %q", msg)
	}
}

func TestLoad_PasswordResetURL(t *testing.T) {
	if cfg := mustLoad(t, with(validEnv(), "PASSWORD_RESET_URL", "")); cfg.PasswordResetURL == "" || !strings.Contains(cfg.PasswordResetURL, "{token}") || !strings.Contains(cfg.PasswordResetURL, "{email}") {
		t.Errorf("PasswordResetURL = %q, want the APP_URL-derived default when unset", cfg.PasswordResetURL)
	}
	if msg := loadError(t, with(validEnv(), "PASSWORD_RESET_URL", "https://vantigo.example.com/password-reset?email={email}")); !strings.Contains(msg, "PASSWORD_RESET_URL: must contain the {token} placeholder") {
		t.Errorf("error = %q", msg)
	}
	if msg := loadError(t, with(validEnv(), "PASSWORD_RESET_URL", "https://vantigo.example.com/password-reset?token={token}")); !strings.Contains(msg, "PASSWORD_RESET_URL: must contain the {email} placeholder") {
		t.Errorf("error = %q", msg)
	}
}

func TestLoad_MailDriver(t *testing.T) {
	if cfg := mustLoad(t, validEnv()); cfg.Mail.Driver != "smtp" {
		t.Errorf("Mail.Driver = %q, want smtp in production", cfg.Mail.Driver)
	}
	if cfg := mustLoad(t, with(validEnv(), "APP_ENV", "development")); cfg.Mail.Driver != "log" {
		t.Errorf("Mail.Driver = %q, want log in development", cfg.Mail.Driver)
	}
	if msg := loadError(t, with(validEnv(), "MAIL_DRIVER", "log")); !strings.Contains(msg, `MAIL_DRIVER: must not be "log" outside development`) {
		t.Errorf("error = %q", msg)
	}
	if cfg := mustLoad(t, with(validEnv(), "APP_ENV", "development", "MAIL_DRIVER", "log")); cfg.Mail.Driver != "log" {
		t.Errorf("Mail.Driver = %q", cfg.Mail.Driver)
	}
	if msg := loadError(t, with(validEnv(), "MAIL_DRIVER", "sendgrid")); !strings.Contains(msg, `MAIL_DRIVER: must be "smtp", "cloudflare" or "log"`) {
		t.Errorf("error = %q", msg)
	}
}

func TestLoad_SMTP(t *testing.T) {
	msg := loadError(t, with(validEnv(), "SMTP_HOST", "", "SMTP_FROM", ""))
	for _, want := range []string{"SMTP_HOST: is required", "SMTP_FROM: is required"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error is missing %q:\n%s", want, msg)
		}
	}
	if msg := loadError(t, with(validEnv(), "SMTP_FROM", "Team <team@example.com>")); !strings.Contains(msg, "SMTP_FROM: must be a plain email address") {
		t.Errorf("error = %q", msg)
	}

	if cfg := mustLoad(t, validEnv()); cfg.Mail.Port != 587 {
		t.Errorf("Mail.Port = %d, want 587", cfg.Mail.Port)
	}
	if cfg := mustLoad(t, with(validEnv(), "SMTP_PORT", "465")); cfg.Mail.Port != 465 {
		t.Errorf("Mail.Port = %d", cfg.Mail.Port)
	}

	if cfg := mustLoad(t, validEnv()); cfg.Mail.TLS != "starttls" {
		t.Errorf("Mail.TLS = %q, want starttls", cfg.Mail.TLS)
	}
	for _, mode := range []string{"implicit", "starttls", "none"} {
		if cfg := mustLoad(t, with(validEnv(), "SMTP_TLS", mode)); cfg.Mail.TLS != mode {
			t.Errorf("Mail.TLS = %q, want %q", cfg.Mail.TLS, mode)
		}
	}
	if msg := loadError(t, with(validEnv(), "SMTP_TLS", "ssl")); !strings.Contains(msg, `SMTP_TLS: must be "implicit", "starttls" or "none"`) {
		t.Errorf("error = %q", msg)
	}
}

// cloudflareEnv is validEnv switched to the cloudflare mail driver, the
// SMTP_* settings dropped so nothing of the smtp driver's is left to lean on.
func cloudflareEnv() map[string]string {
	env := with(validEnv(), "SMTP_HOST", "", "SMTP_FROM", "")
	return with(env,
		"MAIL_DRIVER", "cloudflare",
		"CLOUDFLARE_EMAIL_ACCOUNT_ID", "0123456789abcdef0123456789abcdef",
		"CLOUDFLARE_EMAIL_API_TOKEN", "cf-token",
		"CLOUDFLARE_EMAIL_FROM", "noreply@vantigo.example.com",
	)
}

func TestLoad_CloudflareMail(t *testing.T) {
	cfg := mustLoad(t, cloudflareEnv())
	if cfg.Mail.Driver != "cloudflare" || cfg.Mail.CloudflareAccountID != "0123456789abcdef0123456789abcdef" ||
		cfg.Mail.CloudflareAPIToken != "cf-token" || cfg.Mail.From != "noreply@vantigo.example.com" {
		t.Errorf("Mail = %+v", cfg.Mail)
	}

	msg := loadError(t, with(cloudflareEnv(), "CLOUDFLARE_EMAIL_ACCOUNT_ID", "", "CLOUDFLARE_EMAIL_API_TOKEN", "", "CLOUDFLARE_EMAIL_FROM", ""))
	for _, want := range []string{"CLOUDFLARE_EMAIL_ACCOUNT_ID: is required", "CLOUDFLARE_EMAIL_API_TOKEN: is required", "CLOUDFLARE_EMAIL_FROM: is required"} {
		if !strings.Contains(msg, want) {
			t.Errorf("error is missing %q:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "SMTP_") {
		t.Errorf("the cloudflare driver asked for an SMTP setting:\n%s", msg)
	}
	if msg := loadError(t, with(cloudflareEnv(), "CLOUDFLARE_EMAIL_ACCOUNT_ID", "../zones")); !strings.Contains(msg, "CLOUDFLARE_EMAIL_ACCOUNT_ID: must be the 32-character hexadecimal account ID") {
		t.Errorf("error = %q", msg)
	}
	if msg := loadError(t, with(cloudflareEnv(), "CLOUDFLARE_EMAIL_FROM", "Team <team@example.com>")); !strings.Contains(msg, "CLOUDFLARE_EMAIL_FROM: must be a plain email address") {
		t.Errorf("error = %q", msg)
	}
}

const (
	validEntraAuthority = "https://login.microsoftonline.com/11111111-2222-3333-4444-555555555555/v2.0"
	validEntraClientID  = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	validGoogleClientID = "12345-abc.apps.googleusercontent.com"
)

func withEntra(env map[string]string) map[string]string {
	return with(env,
		"OIDC_PROVIDER", "entra",
		"OIDC_AUTHORITY", validEntraAuthority,
		"OIDC_CLIENT_ID", validEntraClientID,
		"OIDC_CLIENT_SECRET", "entra-client-secret",
	)
}

func withGoogle(env map[string]string) map[string]string {
	return with(env,
		"OIDC_PROVIDER", "google",
		"OIDC_AUTHORITY", "https://accounts.google.com",
		"OIDC_CLIENT_ID", validGoogleClientID,
		"OIDC_CLIENT_SECRET", "google-client-secret",
		"OIDC_ALLOWED_DOMAINS", "example.com",
	)
}

func TestLoad_OIDC_DisabledByDefault(t *testing.T) {
	if cfg := mustLoad(t, validEnv()); cfg.OIDC != nil {
		t.Errorf("OIDC = %+v, want nil", cfg.OIDC)
	}
}

func TestLoad_OIDC_Entra(t *testing.T) {
	cfg := mustLoad(t, withEntra(validEnv()))
	want := &OIDCConfig{
		Provider: "entra", Authority: validEntraAuthority, ClientID: validEntraClientID,
		ClientSecret: "entra-client-secret", DisplayName: "Workforce SSO",
	}
	if cfg.OIDC.Provider != want.Provider || cfg.OIDC.Authority != want.Authority || cfg.OIDC.ClientID != want.ClientID ||
		cfg.OIDC.ClientSecret != want.ClientSecret || cfg.OIDC.DisplayName != want.DisplayName || len(cfg.OIDC.AllowedDomains) != 0 {
		t.Errorf("OIDC = %+v, want %+v", cfg.OIDC, want)
	}

	if msg := loadError(t, with(withEntra(validEnv()), "OIDC_AUTHORITY", "https://login.microsoftonline.com/not-a-guid/v2.0")); !strings.Contains(msg, "OIDC_AUTHORITY: must be exactly https://login.microsoftonline.com/<tenant-guid>/v2.0") {
		t.Errorf("error = %q", msg)
	}
	if msg := loadError(t, with(withEntra(validEnv()), "OIDC_CLIENT_ID", "not-a-guid")); !strings.Contains(msg, "OIDC_CLIENT_ID: must be a GUID") {
		t.Errorf("error = %q", msg)
	}
	if msg := loadError(t, with(withEntra(validEnv()), "OIDC_ALLOWED_DOMAINS", "example.com")); !strings.Contains(msg, "OIDC_ALLOWED_DOMAINS: is only valid for the google provider") {
		t.Errorf("error = %q", msg)
	}
}

func TestLoad_OIDC_Google(t *testing.T) {
	cfg := mustLoad(t, withGoogle(validEnv()))
	want := &OIDCConfig{
		Provider: "google", Authority: "https://accounts.google.com", ClientID: validGoogleClientID,
		ClientSecret: "google-client-secret", AllowedDomains: []string{"example.com"}, DisplayName: "Workforce SSO",
	}
	if cfg.OIDC.Provider != want.Provider || cfg.OIDC.Authority != want.Authority || cfg.OIDC.ClientID != want.ClientID ||
		cfg.OIDC.ClientSecret != want.ClientSecret || cfg.OIDC.DisplayName != want.DisplayName ||
		strings.Join(cfg.OIDC.AllowedDomains, ",") != strings.Join(want.AllowedDomains, ",") {
		t.Errorf("OIDC = %+v, want %+v", cfg.OIDC, want)
	}

	if msg := loadError(t, with(withGoogle(validEnv()), "OIDC_AUTHORITY", "https://accounts.google.example")); !strings.Contains(msg, "OIDC_AUTHORITY: must be exactly https://accounts.google.com") {
		t.Errorf("error = %q", msg)
	}
	if msg := loadError(t, with(withGoogle(validEnv()), "OIDC_CLIENT_ID", "12345.apps.example.com")); !strings.Contains(msg, "OIDC_CLIENT_ID: must end with .apps.googleusercontent.com") {
		t.Errorf("error = %q", msg)
	}
	if msg := loadError(t, with(withGoogle(validEnv()), "OIDC_ALLOWED_DOMAINS", "")); !strings.Contains(msg, "OIDC_ALLOWED_DOMAINS: must list at least one domain") {
		t.Errorf("error = %q", msg)
	}
}

// OIDC_ALLOWED_DOMAINS is normalised and validated as .NET's
// WorkforceOidcOptions.NormalizeDomains did
// (packages/configuration/Vantigo.Configuration/WorkforceOidcOptions.cs:183-198):
// trimmed, trailing dots stripped, lower-cased, distinct and ordered; any
// entry that is not a bare DNS name is a problem naming the variable,
// never the value.
func TestLoad_OIDC_AllowedDomainsAreBareDNSNames(t *testing.T) {
	cfg := mustLoad(t, with(withGoogle(validEnv()), "OIDC_ALLOWED_DOMAINS", " Sub.Example.ORG. , example.com.., EXAMPLE.com,, "))
	if got := strings.Join(cfg.OIDC.AllowedDomains, ","); got != "example.com,sub.example.org" {
		t.Errorf("AllowedDomains = %q, want example.com,sub.example.org", got)
	}

	for _, junk := range []string{
		"https://example.com", "example.com/path", "admin@example.com", "example.com:443", "exa mple.com",
		"localhost", "-example.com", "example-.com", "*.example.com", "example.c", "example.123", ".",
		"ex_ample.com", "exämple.com", strings.Repeat("a", 63) + "." + strings.Repeat("b", 63) + "." + strings.Repeat("c", 63) + "." + strings.Repeat("d", 60) + ".com",
	} {
		t.Run(junk, func(t *testing.T) {
			msg := loadError(t, with(withGoogle(validEnv()), "OIDC_ALLOWED_DOMAINS", "example.com,"+junk))
			if !strings.Contains(msg, "OIDC_ALLOWED_DOMAINS: must contain bare DNS names") {
				t.Errorf("error = %q, want the bare DNS name problem", msg)
			}
			if len(junk) > 3 && strings.Contains(strings.ReplaceAll(msg, "such as example.com", ""), junk) {
				t.Errorf("error echoes the value: %q", msg)
			}
		})
	}
}

func TestLoad_OIDC_DisplayName(t *testing.T) {
	if cfg := mustLoad(t, withEntra(validEnv())); cfg.OIDC.DisplayName != "Workforce SSO" {
		t.Errorf("DisplayName = %q, want Workforce SSO", cfg.OIDC.DisplayName)
	}
	if cfg := mustLoad(t, withEntra(with(validEnv(), "OIDC_DISPLAY_NAME", "Acme SSO"))); cfg.OIDC.DisplayName != "Acme SSO" {
		t.Errorf("DisplayName = %q", cfg.OIDC.DisplayName)
	}
}

func TestLoad_OIDC_ClientAuthentication(t *testing.T) {
	if msg := loadError(t, with(withEntra(validEnv()), "OIDC_CLIENT_SECRET", "")); !strings.Contains(msg, "OIDC_CLIENT_SECRET: or OIDC_WORKLOAD_IDENTITY_TOKEN_FILE is required") {
		t.Errorf("error = %q", msg)
	}
	if msg := loadError(t, with(withEntra(validEnv()), "OIDC_WORKLOAD_IDENTITY_TOKEN_FILE", "/var/run/token")); !strings.Contains(msg, "OIDC_CLIENT_SECRET: and OIDC_WORKLOAD_IDENTITY_TOKEN_FILE are mutually exclusive") {
		t.Errorf("error = %q", msg)
	}

	tokenFile := filepath.Join(t.TempDir(), "federated-token")
	if err := os.WriteFile(tokenFile, []byte("federated-token-contents"), 0o600); err != nil {
		t.Fatal(err)
	}

	env := with(withEntra(validEnv()), "OIDC_CLIENT_SECRET", "", "OIDC_WORKLOAD_IDENTITY_TOKEN_FILE", tokenFile)
	if cfg := mustLoad(t, env); cfg.OIDC.WorkloadTokenFile != tokenFile || cfg.OIDC.ClientSecret != "" {
		t.Errorf("OIDC = %+v", cfg.OIDC)
	}

	relative := with(withEntra(validEnv()), "OIDC_CLIENT_SECRET", "", "OIDC_WORKLOAD_IDENTITY_TOKEN_FILE", "relative/token")
	if msg := loadError(t, relative); !strings.Contains(msg, "OIDC_WORKLOAD_IDENTITY_TOKEN_FILE: must be an absolute path") {
		t.Errorf("error = %q", msg)
	}

	missing := with(withEntra(validEnv()), "OIDC_CLIENT_SECRET", "", "OIDC_WORKLOAD_IDENTITY_TOKEN_FILE", filepath.Join(t.TempDir(), "does-not-exist"))
	if msg := loadError(t, missing); !strings.Contains(msg, "OIDC_WORKLOAD_IDENTITY_TOKEN_FILE: must be a readable file") {
		t.Errorf("error = %q", msg)
	}

	googleWorkload := with(withGoogle(validEnv()), "OIDC_CLIENT_SECRET", "", "OIDC_WORKLOAD_IDENTITY_TOKEN_FILE", tokenFile)
	if msg := loadError(t, googleWorkload); !strings.Contains(msg, "OIDC_WORKLOAD_IDENTITY_TOKEN_FILE: is supported only for the entra provider") {
		t.Errorf("error = %q", msg)
	}

	fallback := with(withEntra(validEnv()), "OIDC_CLIENT_SECRET", "", "AZURE_FEDERATED_TOKEN_FILE", tokenFile)
	if cfg := mustLoad(t, fallback); cfg.OIDC.WorkloadTokenFile != tokenFile {
		t.Errorf("WorkloadTokenFile = %q, want the AZURE_FEDERATED_TOKEN_FILE fallback", cfg.OIDC.WorkloadTokenFile)
	}
}

// The directory a token file saved on the card must lie in is the
// deployment's: OIDC_WORKLOAD_IDENTITY_TOKEN_DIR, else the directory of the
// token file the environment names, else the workload identity webhook's.
func TestLoad_WorkloadTokenDir(t *testing.T) {
	tokenFile := filepath.Join(t.TempDir(), "federated-token")
	if err := os.WriteFile(tokenFile, []byte("federated-token-contents"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(tokenFile)

	if cfg := mustLoad(t, validEnv()); cfg.WorkloadTokenDir != "/var/run/secrets/azure/tokens" {
		t.Errorf("WorkloadTokenDir = %q, want the webhook's directory", cfg.WorkloadTokenDir)
	}
	if cfg := mustLoad(t, with(validEnv(), "AZURE_FEDERATED_TOKEN_FILE", tokenFile)); cfg.WorkloadTokenDir != dir {
		t.Errorf("WorkloadTokenDir = %q, want AZURE_FEDERATED_TOKEN_FILE's directory %q", cfg.WorkloadTokenDir, dir)
	}
	imported := with(withEntra(validEnv()), "OIDC_CLIENT_SECRET", "", "OIDC_WORKLOAD_IDENTITY_TOKEN_FILE", tokenFile)
	if cfg := mustLoad(t, imported); cfg.WorkloadTokenDir != dir {
		t.Errorf("WorkloadTokenDir = %q, want OIDC_WORKLOAD_IDENTITY_TOKEN_FILE's directory %q", cfg.WorkloadTokenDir, dir)
	}
	if cfg := mustLoad(t, with(validEnv(), "OIDC_WORKLOAD_IDENTITY_TOKEN_DIR", "/var/run/secrets/tokens/./")); cfg.WorkloadTokenDir != "/var/run/secrets/tokens" {
		t.Errorf("WorkloadTokenDir = %q, want the variable cleaned", cfg.WorkloadTokenDir)
	}
	if msg := loadError(t, with(validEnv(), "OIDC_WORKLOAD_IDENTITY_TOKEN_DIR", "secrets/tokens")); !strings.Contains(msg, "OIDC_WORKLOAD_IDENTITY_TOKEN_DIR: must be an absolute path") {
		t.Errorf("error = %q", msg)
	}
	apart := with(imported, "OIDC_WORKLOAD_IDENTITY_TOKEN_DIR", "/var/run/secrets/tokens")
	if msg := loadError(t, apart); !strings.Contains(msg, "OIDC_WORKLOAD_IDENTITY_TOKEN_FILE: must be a file in OIDC_WORKLOAD_IDENTITY_TOKEN_DIR") {
		t.Errorf("error = %q", msg)
	}
	if msg := loadError(t, with(imported, "OIDC_WORKLOAD_IDENTITY_TOKEN_DIR", dir+"-sibling")); !strings.Contains(msg, "OIDC_WORKLOAD_IDENTITY_TOKEN_FILE: must be a file in OIDC_WORKLOAD_IDENTITY_TOKEN_DIR") {
		t.Errorf("a sibling whose name begins with the directory's: error = %q", msg)
	}
}

func TestLoad_OIDC_LeftoverSettingsWhileDisabled(t *testing.T) {
	if cfg := mustLoad(t, validEnv()); cfg.OIDC != nil {
		t.Errorf("OIDC = %+v, want nil", cfg.OIDC)
	}

	for _, field := range []string{
		"OIDC_AUTHORITY", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET",
		"OIDC_WORKLOAD_IDENTITY_TOKEN_FILE", "OIDC_ALLOWED_DOMAINS", "OIDC_DISPLAY_NAME",
	} {
		t.Run(field, func(t *testing.T) {
			msg := loadError(t, with(validEnv(), field, "leftover-value"))
			want := "OIDC_PROVIDER: is required because " + field + " is set"
			if !strings.Contains(msg, want) {
				t.Errorf("error = %q, want it to contain %q", msg, want)
			}
			if strings.Contains(msg, "leftover-value") {
				t.Errorf("error echoes the value, not just the field name: %q", msg)
			}
		})
	}

	// Several leftovers are listed in one grammatical sentence.
	for _, tc := range []struct {
		pairs []string
		want  string
	}{
		{[]string{"OIDC_AUTHORITY", "a", "OIDC_CLIENT_ID", "b"}, "OIDC_PROVIDER: is required because OIDC_AUTHORITY and OIDC_CLIENT_ID are set"},
		{[]string{"OIDC_AUTHORITY", "a", "OIDC_CLIENT_ID", "b", "OIDC_DISPLAY_NAME", "c"}, "OIDC_PROVIDER: is required because OIDC_AUTHORITY, OIDC_CLIENT_ID and OIDC_DISPLAY_NAME are set"},
	} {
		if msg := loadError(t, with(validEnv(), tc.pairs...)); !strings.Contains(msg, tc.want) {
			t.Errorf("error = %q, want it to contain %q", msg, tc.want)
		}
	}

	// AZURE_FEDERATED_TOKEN_FILE alone is a platform variable other software
	// may set; it is not evidence of an abandoned OIDC configuration.
	if cfg := mustLoad(t, with(validEnv(), "AZURE_FEDERATED_TOKEN_FILE", "/var/run/secrets/azure-token")); cfg.OIDC != nil {
		t.Errorf("OIDC = %+v, want nil: AZURE_FEDERATED_TOKEN_FILE alone is not a leftover", cfg.OIDC)
	}
}

func TestLoad_OIDC_UnknownProvider(t *testing.T) {
	if msg := loadError(t, with(validEnv(), "OIDC_PROVIDER", "okta")); !strings.Contains(msg, `OIDC_PROVIDER: must be "entra" or "google"`) {
		t.Errorf("error = %q", msg)
	}
}

func TestLoad_SCIM_DisabledByDefault(t *testing.T) {
	if cfg := mustLoad(t, validEnv()); cfg.SCIM != nil {
		t.Errorf("SCIM = %+v, want nil", cfg.SCIM)
	}
}

func TestLoad_SCIM(t *testing.T) {
	cfg := mustLoad(t, with(validEnv(), "SCIM_TOKEN", "scim-bearer-token"))
	if cfg.SCIM == nil || cfg.SCIM.Token != "scim-bearer-token" {
		t.Errorf("SCIM = %+v", cfg.SCIM)
	}

	if msg := loadError(t, with(validEnv(), "SCIM_TOKEN", "has a space")); !strings.Contains(msg, "SCIM_TOKEN: must not contain whitespace") {
		t.Errorf("error = %q", msg)
	}

	if msg := loadError(t, with(validEnv(), "SCIM_TOKEN", "current-token", "SCIM_PREVIOUS_TOKEN", "previous-token")); !strings.Contains(msg, "SCIM_PREVIOUS_TOKEN_EXPIRES_AT: is required when SCIM_PREVIOUS_TOKEN is set") {
		t.Errorf("error = %q", msg)
	}
	if msg := loadError(t, with(validEnv(), "SCIM_TOKEN", "current-token", "SCIM_PREVIOUS_TOKEN_EXPIRES_AT", time.Now().Add(time.Hour).Format(time.RFC3339))); !strings.Contains(msg, "SCIM_PREVIOUS_TOKEN_EXPIRES_AT: requires SCIM_PREVIOUS_TOKEN") {
		t.Errorf("error = %q", msg)
	}
	if msg := loadError(t, with(validEnv(), "SCIM_TOKEN", "current-token", "SCIM_PREVIOUS_TOKEN", "current-token", "SCIM_PREVIOUS_TOKEN_EXPIRES_AT", time.Now().Add(time.Hour).Format(time.RFC3339))); !strings.Contains(msg, "SCIM_PREVIOUS_TOKEN: must differ from SCIM_TOKEN") {
		t.Errorf("error = %q", msg)
	}
	if msg := loadError(t, with(validEnv(), "SCIM_TOKEN", "current-token", "SCIM_PREVIOUS_TOKEN", "previous-token", "SCIM_PREVIOUS_TOKEN_EXPIRES_AT", "not-a-timestamp")); !strings.Contains(msg, "SCIM_PREVIOUS_TOKEN_EXPIRES_AT: must be an RFC 3339 timestamp") {
		t.Errorf("error = %q", msg)
	}
	if msg := loadError(t, with(validEnv(), "SCIM_TOKEN", "current-token", "SCIM_PREVIOUS_TOKEN", "previous-token", "SCIM_PREVIOUS_TOKEN_EXPIRES_AT", time.Now().Add(-time.Hour).Format(time.RFC3339))); !strings.Contains(msg, "SCIM_PREVIOUS_TOKEN_EXPIRES_AT: must be in the future") {
		t.Errorf("error = %q", msg)
	}
	if msg := loadError(t, with(validEnv(), "SCIM_TOKEN", "current-token", "SCIM_PREVIOUS_TOKEN", "previous-token", "SCIM_PREVIOUS_TOKEN_EXPIRES_AT", time.Now().Add(25*time.Hour).Format(time.RFC3339))); !strings.Contains(msg, "SCIM_PREVIOUS_TOKEN_EXPIRES_AT: must be at most 24h from now") {
		t.Errorf("error = %q", msg)
	}

	expires := time.Now().Add(12 * time.Hour).Truncate(time.Second)
	valid := mustLoad(t, with(validEnv(), "SCIM_TOKEN", "current-token", "SCIM_PREVIOUS_TOKEN", "previous-token", "SCIM_PREVIOUS_TOKEN_EXPIRES_AT", expires.Format(time.RFC3339)))
	if valid.SCIM.PreviousToken != "previous-token" || !valid.SCIM.PreviousTokenExpiresAt.Equal(expires) {
		t.Errorf("SCIM = %+v, want previous token %q expiring %v", valid.SCIM, "previous-token", expires)
	}
}

func TestLoad_TrustedProxyCIDRs(t *testing.T) {
	if cfg := mustLoad(t, validEnv()); cfg.TrustedProxyCIDRs != nil {
		t.Errorf("TrustedProxyCIDRs = %v, want none", cfg.TrustedProxyCIDRs)
	}
	cfg := mustLoad(t, with(validEnv(), "TRUSTED_PROXY_CIDRS", "10.0.0.0/8, 192.168.0.0/16"))
	if len(cfg.TrustedProxyCIDRs) != 2 || cfg.TrustedProxyCIDRs[0].String() != "10.0.0.0/8" || cfg.TrustedProxyCIDRs[1].String() != "192.168.0.0/16" {
		t.Errorf("TrustedProxyCIDRs = %v", cfg.TrustedProxyCIDRs)
	}
	if msg := loadError(t, with(validEnv(), "TRUSTED_PROXY_CIDRS", "10.0.0.0/8, not-a-cidr")); !strings.Contains(msg, "TRUSTED_PROXY_CIDRS: must be a comma list of CIDR prefixes") {
		t.Errorf("error = %q", msg)
	}
}

// Outside development, forwarded headers are honoured only from a peer
// inside TRUSTED_PROXY_CIDRS, so hops without a list is a problem naming
// both variables. Development keeps the hops-only behaviour (server.New
// warns about it), and a list that fails to parse is reported once, as
// itself.
func TestLoad_TrustedProxyHopsRequireCIDRsOutsideDevelopment(t *testing.T) {
	const want = "TRUSTED_PROXY_HOPS: requires TRUSTED_PROXY_CIDRS outside development"
	for _, cidrs := range []string{"", " , "} {
		if msg := loadError(t, with(validEnv(), "TRUSTED_PROXY_HOPS", "1", "TRUSTED_PROXY_CIDRS", cidrs)); !strings.Contains(msg, want) {
			t.Errorf("hops without CIDRs (%q): error %q, want %q", cidrs, msg, want)
		}
	}
	cfg := mustLoad(t, with(validEnv(), "TRUSTED_PROXY_HOPS", "2", "TRUSTED_PROXY_CIDRS", "10.0.0.0/8"))
	if cfg.TrustedProxyHops != 2 || len(cfg.TrustedProxyCIDRs) != 1 {
		t.Errorf("hops with CIDRs: hops %d CIDRs %v", cfg.TrustedProxyHops, cfg.TrustedProxyCIDRs)
	}
	if cfg := mustLoad(t, with(validEnv(), "APP_ENV", "development", "TRUSTED_PROXY_HOPS", "1")); cfg.TrustedProxyHops != 1 || cfg.TrustedProxyCIDRs != nil {
		t.Errorf("development hops without CIDRs: hops %d CIDRs %v", cfg.TrustedProxyHops, cfg.TrustedProxyCIDRs)
	}
	msg := loadError(t, with(validEnv(), "TRUSTED_PROXY_HOPS", "1", "TRUSTED_PROXY_CIDRS", "not-a-cidr"))
	if !strings.Contains(msg, "TRUSTED_PROXY_CIDRS: must be a comma list") || strings.Contains(msg, want) {
		t.Errorf("an unparsable list: error %q, want only the parse problem", msg)
	}
}

func TestLoad_Modules(t *testing.T) {
	if cfg := mustLoad(t, validEnv()); !slices.Equal(cfg.Modules, []string{"customers", "products", "energy", "communications", "projects", "time", "expenses", "invoices", "staff", "planning", "inventory", "orders", "manufacturing", "accounting", "purchasing", "knowledge", "calendar", "entra", "google", "meta", "assistant", "agents"}) {
		t.Errorf("Modules = %v, want the default customers,products,energy,communications,projects,time,expenses,invoices,staff,planning,calendar,entra,google,assistant when MODULES is unset", cfg.Modules)
	}

	cfg := mustLoad(t, with(validEnv(), "MODULES", " Customers ,, ENERGY,products "))
	if !slices.Equal(cfg.Modules, []string{"customers", "energy", "products"}) {
		t.Errorf("Modules = %v, want trimmed, lower-cased entries with empties dropped", cfg.Modules)
	}

	if msg := loadError(t, with(validEnv(), "MODULES", "customers,widgets")); !strings.Contains(msg, `"widgets" is not a known module`) || !strings.Contains(msg, "customers, products, energy, communications, projects, time, expenses, invoices, staff, planning, inventory, orders, manufacturing, accounting, purchasing, knowledge, calendar, entra, google, meta, assistant, agents") {
		t.Errorf("error = %q, want it to name the bad value and the known set", msg)
	}

	if msg := loadError(t, with(validEnv(), "MODULES", "energy")); !strings.Contains(msg, "MODULES: energy requires customers") {
		t.Errorf("error = %q, want energy without customers named", msg)
	}

	if msg := loadError(t, with(validEnv(), "MODULES", "communications")); !strings.Contains(msg, "MODULES: communications requires customers") {
		t.Errorf("error = %q, want communications without customers named", msg)
	}

	if msg := loadError(t, with(validEnv(), "MODULES", "projects")); !strings.Contains(msg, "MODULES: projects requires customers") {
		t.Errorf("error = %q, want projects without customers named", msg)
	}

	if msg := loadError(t, with(validEnv(), "MODULES", "customers,time")); !strings.Contains(msg, "MODULES: time requires projects") {
		t.Errorf("error = %q, want time without projects named", msg)
	}

	// invoices reads its buyer through contracts.CustomerDirectory (invoices
	// foundation design D1), so it needs customers and nothing else.
	if msg := loadError(t, with(validEnv(), "MODULES", "invoices,projects")); !strings.Contains(msg, "MODULES: invoices requires customers") {
		t.Errorf("error = %q, want invoices without customers named", msg)
	}
	cfg = mustLoad(t, with(validEnv(), "MODULES", "customers,invoices"))
	if !slices.Equal(cfg.Modules, []string{"customers", "invoices"}) {
		t.Errorf("Modules = %v, want exactly customers,invoices", cfg.Modules)
	}

	cfg = mustLoad(t, with(validEnv(), "MODULES", "customers,energy,communications,projects,time"))
	if !slices.Equal(cfg.Modules, []string{"customers", "energy", "communications", "projects", "time"}) {
		t.Errorf("Modules = %v, want exactly customers,energy,communications,projects,time", cfg.Modules)
	}

	// expenses depends on nobody (decision X1): it loads beside customers
	// alone, and — since it does not read the customer directory either — on
	// its own. Both are configurations an installation may actually run, so
	// both are pinned here; a "expenses requires ..." rule added to modules()
	// would fail one of them.
	cfg = mustLoad(t, with(validEnv(), "MODULES", "customers,expenses"))
	if !slices.Equal(cfg.Modules, []string{"customers", "expenses"}) {
		t.Errorf("Modules = %v, want exactly customers,expenses", cfg.Modules)
	}
	cfg = mustLoad(t, with(validEnv(), "MODULES", "expenses"))
	if !slices.Equal(cfg.Modules, []string{"expenses"}) {
		t.Errorf("Modules = %v, want exactly expenses", cfg.Modules)
	}

	// staff depends on nobody but identity (staff foundation design S1): it
	// reads users through contracts.UserDirectory, which identity always
	// provides, and no other module's contract. MODULES=staff alone is an
	// installation a company running only its workforce register may run.
	cfg = mustLoad(t, with(validEnv(), "MODULES", "staff"))
	if !slices.Equal(cfg.Modules, []string{"staff"}) {
		t.Errorf("Modules = %v, want exactly staff", cfg.Modules)
	}

	// entra is contracts.IdentityProvisioner's provider, and Staff's accounts
	// worker is the slot's only caller (Entra design D11): entra without
	// staff is refused, naming both, and entra beside staff alone is valid.
	if msg := loadError(t, with(validEnv(), "MODULES", "customers,entra")); !strings.Contains(msg, "MODULES: entra requires staff") {
		t.Errorf("error = %q, want entra without staff named", msg)
	}
	cfg = mustLoad(t, with(validEnv(), "MODULES", "staff,entra"))
	if !slices.Equal(cfg.Modules, []string{"staff", "entra"}) {
		t.Errorf("Modules = %v, want exactly staff,entra", cfg.Modules)
	}

	// google's provisioner (delivery B) is called by Staff's accounts worker
	// alone (Google Workspace design G12): google without staff is refused,
	// naming both, and google beside staff alone is valid.
	if msg := loadError(t, with(validEnv(), "MODULES", "customers,google")); !strings.Contains(msg, "MODULES: google requires staff") {
		t.Errorf("error = %q, want google without staff named", msg)
	}
	cfg = mustLoad(t, with(validEnv(), "MODULES", "staff,google"))
	if !slices.Equal(cfg.Modules, []string{"staff", "google"}) {
		t.Errorf("Modules = %v, want exactly staff,google", cfg.Modules)
	}

	// meta fills contracts.ChannelMessenger, which only Communications calls
	// (Messenger design N9): meta without communications is refused, naming
	// both, and meta beside communications is valid.
	if msg := loadError(t, with(validEnv(), "MODULES", "customers,meta")); !strings.Contains(msg, "MODULES: meta requires communications") {
		t.Errorf("error = %q, want meta without communications named", msg)
	}
	cfg = mustLoad(t, with(validEnv(), "MODULES", "customers,communications,meta"))
	if !slices.Equal(cfg.Modules, []string{"customers", "communications", "meta"}) {
		t.Errorf("Modules = %v, want exactly customers,communications,meta", cfg.Modules)
	}

	// planning books Staff's people on Projects' projects (planning design
	// S25): without either it is refused, naming the one missing, and beside
	// customers, projects and staff it is valid.
	if msg := loadError(t, with(validEnv(), "MODULES", "customers,staff,planning")); !strings.Contains(msg, "MODULES: planning requires projects") {
		t.Errorf("error = %q, want planning without projects named", msg)
	}
	if msg := loadError(t, with(validEnv(), "MODULES", "customers,projects,planning")); !strings.Contains(msg, "MODULES: planning requires staff") {
		t.Errorf("error = %q, want planning without staff named", msg)
	}
	cfg = mustLoad(t, with(validEnv(), "MODULES", "customers,projects,staff,planning"))
	if !slices.Equal(cfg.Modules, []string{"customers", "projects", "staff", "planning"}) {
		t.Errorf("Modules = %v, want exactly customers,projects,staff,planning", cfg.Modules)
	}

	// inventory keeps stock of Products' variants (inventory design §8):
	// without products it is refused, and beside it it is valid.
	if msg := loadError(t, with(validEnv(), "MODULES", "customers,inventory")); !strings.Contains(msg, "MODULES: inventory requires products") {
		t.Errorf("error = %q, want inventory without products named", msg)
	}
	cfg = mustLoad(t, with(validEnv(), "MODULES", "products,inventory"))
	if !slices.Equal(cfg.Modules, []string{"products", "inventory"}) {
		t.Errorf("Modules = %v, want exactly products,inventory", cfg.Modules)
	}

	// orders sells the catalog's variants to customers, with Invoices' VAT
	// codes (orders design O9): without any of the three it is refused, each
	// named, and beside all three it is valid.
	for _, tc := range []struct{ modules, missing string }{
		{"customers,invoices,orders", "products"},
		{"products,orders", "customers"},
		{"customers,products,orders", "invoices"},
	} {
		if msg := loadError(t, with(validEnv(), "MODULES", tc.modules)); !strings.Contains(msg, "MODULES: orders requires "+tc.missing) {
			t.Errorf("MODULES=%s: error = %q, want orders without %s named", tc.modules, msg, tc.missing)
		}
	}
	cfg = mustLoad(t, with(validEnv(), "MODULES", "customers,products,invoices,orders"))
	if !slices.Equal(cfg.Modules, []string{"customers", "products", "invoices", "orders"}) {
		t.Errorf("Modules = %v, want exactly customers,products,invoices,orders", cfg.Modules)
	}

	// manufacturing makes the catalog's goods and moves their stock through
	// Inventory's ledger (manufacturing design M6): without products or
	// inventory it is refused, each named, and beside both it is valid.
	for _, tc := range []struct{ modules, missing string }{
		{"products,manufacturing", "inventory"},
		{"inventory,manufacturing", "products"},
	} {
		if msg := loadError(t, with(validEnv(), "MODULES", tc.modules)); !strings.Contains(msg, "MODULES: manufacturing requires "+tc.missing) {
			t.Errorf("MODULES=%s: error = %q, want manufacturing without %s named", tc.modules, msg, tc.missing)
		}
	}
	cfg = mustLoad(t, with(validEnv(), "MODULES", "products,inventory,manufacturing"))
	if !slices.Equal(cfg.Modules, []string{"products", "inventory", "manufacturing"}) {
		t.Errorf("Modules = %v, want exactly products,inventory,manufacturing", cfg.Modules)
	}

	// accounting posts Invoices' sales and names Invoices' seller (accounting
	// design A1): without invoices it is refused, and invoices brings customers.
	if msg := loadError(t, with(validEnv(), "MODULES", "customers,accounting")); !strings.Contains(msg, "MODULES: accounting requires invoices") {
		t.Errorf("MODULES=customers,accounting: error = %q, want accounting without invoices named", msg)
	}
	cfg = mustLoad(t, with(validEnv(), "MODULES", "customers,invoices,accounting"))
	if !slices.Equal(cfg.Modules, []string{"customers", "invoices", "accounting"}) {
		t.Errorf("Modules = %v, want exactly customers,invoices,accounting", cfg.Modules)
	}

	// purchasing buys from Accounting's suppliers, orders the catalog's
	// variants and receives through Inventory's ledger (purchasing design P8):
	// without any of the three it is refused.
	for _, missing := range []string{"accounting", "inventory", "products"} {
		mods := []string{"customers", "invoices", "accounting", "products", "inventory", "purchasing"}
		mods = slices.DeleteFunc(mods, func(m string) bool { return m == missing })
		if missing == "products" {
			mods = slices.DeleteFunc(mods, func(m string) bool { return m == "inventory" })
		}
		msg := loadError(t, with(validEnv(), "MODULES", strings.Join(mods, ",")))
		if !strings.Contains(msg, "MODULES: purchasing requires "+missing) {
			t.Errorf("MODULES=%s: error = %q, want purchasing without %s named", strings.Join(mods, ","), msg, missing)
		}
	}
	cfg = mustLoad(t, with(validEnv(), "MODULES", "customers,invoices,accounting,products,inventory,purchasing"))
	if !slices.Equal(cfg.Modules, []string{"customers", "invoices", "accounting", "products", "inventory", "purchasing"}) {
		t.Errorf("Modules = %v, want exactly customers,invoices,accounting,products,inventory,purchasing", cfg.Modules)
	}
}

func TestLoad_BrregBaseURL(t *testing.T) {
	if cfg := mustLoad(t, validEnv()); cfg.BrregBaseURL != "https://data.brreg.no" {
		t.Errorf("BrregBaseURL = %q, want the data.brreg.no default when unset", cfg.BrregBaseURL)
	}
	if cfg := mustLoad(t, with(validEnv(), "BRREG_BASE_URL", "https://brreg.example.test/")); cfg.BrregBaseURL != "https://brreg.example.test" {
		t.Errorf("BrregBaseURL = %q, want the trailing slash trimmed", cfg.BrregBaseURL)
	}
	if msg := loadError(t, with(validEnv(), "BRREG_BASE_URL", "not-a-url")); !strings.Contains(msg, "BRREG_BASE_URL: must be an absolute http or https URL") {
		t.Errorf("error = %q", msg)
	}
	if msg := loadError(t, with(validEnv(), "BRREG_BASE_URL", "ftp://brreg.example.test")); !strings.Contains(msg, "BRREG_BASE_URL: must be an absolute http or https URL") {
		t.Errorf("error = %q, want a non-http(s) scheme rejected", msg)
	}
}

func TestLoad_BrregTimeout(t *testing.T) {
	if cfg := mustLoad(t, validEnv()); cfg.BrregTimeout != 15*time.Second {
		t.Errorf("BrregTimeout = %v, want 15s by default", cfg.BrregTimeout)
	}
	if cfg := mustLoad(t, with(validEnv(), "BRREG_TIMEOUT", "5s")); cfg.BrregTimeout != 5*time.Second {
		t.Errorf("BrregTimeout = %v", cfg.BrregTimeout)
	}
	if msg := loadError(t, with(validEnv(), "BRREG_TIMEOUT", "not-a-duration")); !strings.Contains(msg, "BRREG_TIMEOUT: must be a positive duration") {
		t.Errorf("error = %q", msg)
	}
}

func TestLoad_PeppolLookupEnabled(t *testing.T) {
	if cfg := mustLoad(t, validEnv()); !cfg.PeppolLookupEnabled {
		t.Errorf("PeppolLookupEnabled = %v, want true by default", cfg.PeppolLookupEnabled)
	}
	if cfg := mustLoad(t, with(validEnv(), "PEPPOL_LOOKUP_ENABLED", "0")); cfg.PeppolLookupEnabled {
		t.Errorf("PeppolLookupEnabled = %v, want false", cfg.PeppolLookupEnabled)
	}
	if cfg := mustLoad(t, with(validEnv(), "PEPPOL_LOOKUP_ENABLED", "1")); !cfg.PeppolLookupEnabled {
		t.Errorf("PeppolLookupEnabled = %v, want true", cfg.PeppolLookupEnabled)
	}
	if msg := loadError(t, with(validEnv(), "PEPPOL_LOOKUP_ENABLED", "yes")); !strings.Contains(msg, `PEPPOL_LOOKUP_ENABLED: must be "0" or "1"`) {
		t.Errorf("error = %q", msg)
	}
}

func TestLoad_PeppolSMLZone(t *testing.T) {
	if cfg := mustLoad(t, validEnv()); cfg.PeppolSMLZone != "participant.sml.prod.tech.peppol.org" {
		t.Errorf("PeppolSMLZone = %q, want the production zone by default", cfg.PeppolSMLZone)
	}
	if cfg := mustLoad(t, with(validEnv(), "PEPPOL_SML_ZONE", "participant.sml.test.tech.peppol.org")); cfg.PeppolSMLZone != "participant.sml.test.tech.peppol.org" {
		t.Errorf("PeppolSMLZone = %q, want the test network's own zone", cfg.PeppolSMLZone)
	}
	for _, bad := range []string{
		"https://participant.sml.prod.tech.peppol.org",
		"participant.sml.prod.tech.peppol.org/path",
		"has a space",
		"participant.sml.prod.tech.peppol.org:8080", // a caller pasted host:port, not a zone
		".participant.sml.prod.tech.peppol.org",     // leading dot: an empty label
		"participant.sml.prod.tech.peppol.org.",     // trailing dot: an empty label
		"participant..sml.prod.tech.peppol.org",     // consecutive dots: an empty label
	} {
		if msg := loadError(t, with(validEnv(), "PEPPOL_SML_ZONE", bad)); !strings.Contains(msg, "PEPPOL_SML_ZONE: must be a plain hostname: no scheme, port, path, whitespace or empty label") {
			t.Errorf("PEPPOL_SML_ZONE=%q: error = %q", bad, msg)
		}
	}
}

func TestLoad_PeppolDNSServer(t *testing.T) {
	if cfg := mustLoad(t, validEnv()); cfg.PeppolDNSServer != "" {
		t.Errorf("PeppolDNSServer = %q, want empty by default (the server's own resolvers)", cfg.PeppolDNSServer)
	}
	if cfg := mustLoad(t, with(validEnv(), "PEPPOL_DNS_SERVER", "127.0.0.1:53")); cfg.PeppolDNSServer != "127.0.0.1:53" {
		t.Errorf("PeppolDNSServer = %q, want 127.0.0.1:53", cfg.PeppolDNSServer)
	}
	if cfg := mustLoad(t, with(validEnv(), "PEPPOL_DNS_SERVER", "[::1]:53")); cfg.PeppolDNSServer != "[::1]:53" {
		t.Errorf("PeppolDNSServer = %q, want [::1]:53 (a bracketed IPv6 literal)", cfg.PeppolDNSServer)
	}
	for _, bad := range []string{"127.0.0.1", "127.0.0.1:", "127.0.0.1:dns", "not-host-port-at-all"} {
		if msg := loadError(t, with(validEnv(), "PEPPOL_DNS_SERVER", bad)); !strings.Contains(msg, "PEPPOL_DNS_SERVER:") {
			t.Errorf("PEPPOL_DNS_SERVER=%q: error = %q, want a PEPPOL_DNS_SERVER problem", bad, msg)
		}
	}
}

func TestLoad_PeppolTimeout(t *testing.T) {
	if cfg := mustLoad(t, validEnv()); cfg.PeppolTimeout != 10*time.Second {
		t.Errorf("PeppolTimeout = %v, want 10s by default", cfg.PeppolTimeout)
	}
	if cfg := mustLoad(t, with(validEnv(), "PEPPOL_TIMEOUT", "3s")); cfg.PeppolTimeout != 3*time.Second {
		t.Errorf("PeppolTimeout = %v, want 3s", cfg.PeppolTimeout)
	}
	if msg := loadError(t, with(validEnv(), "PEPPOL_TIMEOUT", "0s")); !strings.Contains(msg, "PEPPOL_TIMEOUT: must be a positive duration") {
		t.Errorf("error = %q, want a positive-duration problem for 0s", msg)
	}
	if msg := loadError(t, with(validEnv(), "PEPPOL_TIMEOUT", "not-a-duration")); !strings.Contains(msg, "PEPPOL_TIMEOUT: must be a positive duration") {
		t.Errorf("error = %q", msg)
	}
}

func TestLoad_ObjectStorageUnconfigured(t *testing.T) {
	cfg := mustLoad(t, validEnv())
	if cfg.StorageProvider != "" || cfg.StorageFSRoot != "" || cfg.StorageFSAllowInsecureRoot {
		t.Errorf("StorageProvider/StorageFSRoot/StorageFSAllowInsecureRoot = %q/%q/%v, want all zero when STORAGE_PROVIDER is unset",
			cfg.StorageProvider, cfg.StorageFSRoot, cfg.StorageFSAllowInsecureRoot)
	}
}

func TestLoad_StorageProvider(t *testing.T) {
	cfg := mustLoad(t, with(validEnv(), "STORAGE_PROVIDER", "fs", "STORAGE_FS_ROOT", "/var/lib/vantigo/objects"))
	if cfg.StorageProvider != "fs" || cfg.StorageFSRoot != "/var/lib/vantigo/objects" {
		t.Errorf("StorageProvider/StorageFSRoot = %q/%q", cfg.StorageProvider, cfg.StorageFSRoot)
	}

	if msg := loadError(t, with(validEnv(), "STORAGE_PROVIDER", "gcs")); !strings.Contains(msg, `STORAGE_PROVIDER: must be "fs" or "s3" if set`) {
		t.Errorf("error = %q, want an unknown provider rejected", msg)
	}
}

// s3Env is a valid s3 configuration.
func s3Env() map[string]string {
	return with(validEnv(),
		"STORAGE_PROVIDER", "s3",
		"STORAGE_S3_ENDPOINT", "https://abc123.upcloudobjects.com",
		"STORAGE_S3_REGION", "europe-1",
		"STORAGE_S3_BUCKET", "acme",
		"STORAGE_S3_ACCESS_KEY_ID", "AKIAEXAMPLE",
		"STORAGE_S3_SECRET_ACCESS_KEY", "secret-example",
	)
}

func TestLoad_StorageS3(t *testing.T) {
	cfg := mustLoad(t, s3Env())
	if cfg.StorageProvider != "s3" || cfg.StorageS3Endpoint != "abc123.upcloudobjects.com" || !cfg.StorageS3Secure ||
		cfg.StorageS3Region != "europe-1" || cfg.StorageS3Bucket != "acme" || cfg.StorageS3Prefix != "" ||
		cfg.StorageS3AccessKeyID != "AKIAEXAMPLE" || cfg.StorageS3SecretAccessKey != "secret-example" || !cfg.StorageS3ForcePathStyle {
		t.Errorf("s3 settings = %+v", cfg)
	}

	cfg = mustLoad(t, with(s3Env(), "STORAGE_S3_PREFIX", "tenants/acme", "STORAGE_S3_FORCE_PATH_STYLE", "0", "STORAGE_S3_ENDPOINT", "https://s3.example.com:9443/"))
	if cfg.StorageS3Prefix != "tenants/acme" || cfg.StorageS3ForcePathStyle || cfg.StorageS3Endpoint != "s3.example.com:9443" {
		t.Errorf("prefix/path style/endpoint = %q/%v/%q", cfg.StorageS3Prefix, cfg.StorageS3ForcePathStyle, cfg.StorageS3Endpoint)
	}

	dev := mustLoad(t, with(s3Env(), "APP_ENV", "development", "STORAGE_S3_ENDPOINT", "http://127.0.0.1:59000"))
	if dev.StorageS3Secure || dev.StorageS3Endpoint != "127.0.0.1:59000" {
		t.Errorf("development http endpoint = %q secure=%v", dev.StorageS3Endpoint, dev.StorageS3Secure)
	}

	for _, tc := range []struct {
		env  map[string]string
		want string
	}{
		{with(validEnv(), "STORAGE_PROVIDER", "s3"), `STORAGE_S3_ENDPOINT: is required when STORAGE_PROVIDER is "s3"`},
		{with(validEnv(), "STORAGE_PROVIDER", "s3"), `STORAGE_S3_REGION: is required`},
		{with(validEnv(), "STORAGE_PROVIDER", "s3"), `STORAGE_S3_BUCKET: is required`},
		{with(validEnv(), "STORAGE_PROVIDER", "s3"), `STORAGE_S3_ACCESS_KEY_ID: or STORAGE_S3_ACCESS_KEY_ID_FILE is required`},
		{with(validEnv(), "STORAGE_PROVIDER", "s3"), `STORAGE_S3_SECRET_ACCESS_KEY: or STORAGE_S3_SECRET_ACCESS_KEY_FILE is required`},
		{with(s3Env(), "STORAGE_S3_ENDPOINT", "http://s3.example.com"), "STORAGE_S3_ENDPOINT: must use https outside development"},
		{with(s3Env(), "STORAGE_S3_ENDPOINT", "https://s3.example.com/bucket"), "STORAGE_S3_ENDPOINT: must be an https:// URL with a host and no path"},
		{with(s3Env(), "STORAGE_S3_ENDPOINT", "s3.example.com"), "STORAGE_S3_ENDPOINT: must be an https:// URL with a host and no path"},
		{with(s3Env(), "STORAGE_S3_ENDPOINT", "https://user:pw@s3.example.com"), "STORAGE_S3_ENDPOINT: must be an https:// URL with a host and no path"},
		{with(s3Env(), "STORAGE_S3_BUCKET", "Acme_Bucket"), "STORAGE_S3_BUCKET: must be 3–63"},
		{with(s3Env(), "STORAGE_S3_REGION", "europe 1"), "STORAGE_S3_REGION: must not contain whitespace"},
		{with(s3Env(), "STORAGE_S3_PREFIX", "/tenants"), "STORAGE_S3_PREFIX: must be"},
		{with(s3Env(), "STORAGE_S3_PREFIX", "tenants/"), "STORAGE_S3_PREFIX: must be"},
		{with(s3Env(), "STORAGE_S3_PREFIX", "Tenants"), "STORAGE_S3_PREFIX: must be"},
		{with(s3Env(), "STORAGE_S3_FORCE_PATH_STYLE", "yes"), `STORAGE_S3_FORCE_PATH_STYLE: must be "0" or "1"`},
		{with(s3Env(), "STORAGE_S3_SECRET_ACCESS_KEY_FILE", "/run/secrets/key"), "STORAGE_S3_SECRET_ACCESS_KEY: must not be set together with STORAGE_S3_SECRET_ACCESS_KEY_FILE"},
		{with(s3Env(), "STORAGE_S3_SECRET_ACCESS_KEY", "secret-example "), "STORAGE_S3_SECRET_ACCESS_KEY: must hold one value with no whitespace"},
		{with(validEnv(), "STORAGE_S3_BUCKET", "acme"), `STORAGE_S3_BUCKET: is only valid when STORAGE_PROVIDER is "s3"`},
		{with(validEnv(), "STORAGE_PROVIDER", "fs", "STORAGE_FS_ROOT", "/var/lib/vantigo/objects", "STORAGE_S3_ENDPOINT", "https://s3.example.com"), `STORAGE_S3_ENDPOINT: is only valid when STORAGE_PROVIDER is "s3"`},
	} {
		if msg := loadError(t, tc.env); !strings.Contains(msg, tc.want) {
			t.Errorf("error = %q, want %q", msg, tc.want)
		}
	}
}

// TestLoad_StorageS3SecretFiles reads the credentials from mounted files,
// dropping the trailing newline a secret file usually has.
func TestLoad_StorageS3SecretFiles(t *testing.T) {
	dir := t.TempDir()
	idFile, keyFile := filepath.Join(dir, "id"), filepath.Join(dir, "key")
	if err := os.WriteFile(idFile, []byte("AKIAFROMFILE\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, []byte("secret-from-file\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := s3Env()
	delete(env, "STORAGE_S3_ACCESS_KEY_ID")
	delete(env, "STORAGE_S3_SECRET_ACCESS_KEY")
	cfg := mustLoad(t, with(env, "STORAGE_S3_ACCESS_KEY_ID_FILE", idFile, "STORAGE_S3_SECRET_ACCESS_KEY_FILE", keyFile))
	if cfg.StorageS3AccessKeyID != "AKIAFROMFILE" || cfg.StorageS3SecretAccessKey != "secret-from-file" {
		t.Errorf("credentials from files = %q/%q", cfg.StorageS3AccessKeyID, cfg.StorageS3SecretAccessKey)
	}

	if msg := loadError(t, with(env, "STORAGE_S3_ACCESS_KEY_ID", "x", "STORAGE_S3_SECRET_ACCESS_KEY_FILE", "relative")); !strings.Contains(msg, "STORAGE_S3_SECRET_ACCESS_KEY_FILE: must be an absolute path") {
		t.Errorf("error = %q, want a relative file rejected", msg)
	}
	if msg := loadError(t, with(env, "STORAGE_S3_ACCESS_KEY_ID", "x", "STORAGE_S3_SECRET_ACCESS_KEY_FILE", filepath.Join(dir, "missing"))); !strings.Contains(msg, "STORAGE_S3_SECRET_ACCESS_KEY_FILE: must be a readable file") {
		t.Errorf("error = %q, want a missing file rejected", msg)
	}
	two := filepath.Join(dir, "two")
	if err := os.WriteFile(two, []byte("one two\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if msg := loadError(t, with(env, "STORAGE_S3_ACCESS_KEY_ID", "x", "STORAGE_S3_SECRET_ACCESS_KEY_FILE", two)); !strings.Contains(msg, "STORAGE_S3_SECRET_ACCESS_KEY_FILE: must hold one value with no whitespace") {
		t.Errorf("error = %q, want a file with whitespace rejected", msg)
	}
}

func TestLoad_StorageFSRoot(t *testing.T) {
	if msg := loadError(t, with(validEnv(), "STORAGE_PROVIDER", "fs")); !strings.Contains(msg, `STORAGE_FS_ROOT: is required when STORAGE_PROVIDER is "fs"`) {
		t.Errorf("error = %q, want a missing root rejected", msg)
	}
	if msg := loadError(t, with(validEnv(), "STORAGE_PROVIDER", "fs", "STORAGE_FS_ROOT", "relative/path")); !strings.Contains(msg, "STORAGE_FS_ROOT: must be an absolute path") {
		t.Errorf("error = %q, want a relative root rejected", msg)
	}
	if msg := loadError(t, with(validEnv(), "STORAGE_FS_ROOT", "/var/lib/vantigo/objects")); !strings.Contains(msg, `STORAGE_FS_ROOT: is only valid when STORAGE_PROVIDER is "fs"`) {
		t.Errorf("error = %q, want a root without a provider rejected", msg)
	}
}

func TestLoad_StorageFSAllowInsecureRoot(t *testing.T) {
	env := with(validEnv(), "STORAGE_PROVIDER", "fs", "STORAGE_FS_ROOT", "/var/lib/vantigo/objects")

	if cfg := mustLoad(t, env); cfg.StorageFSAllowInsecureRoot {
		t.Error("StorageFSAllowInsecureRoot = true, want false by default")
	}

	if msg := loadError(t, with(env, "STORAGE_FS_ALLOW_INSECURE_ROOT", "1")); !strings.Contains(msg, "STORAGE_FS_ALLOW_INSECURE_ROOT: must not be 1 outside development") {
		t.Errorf("error = %q, want the escape hatch rejected outside development", msg)
	}

	devEnv := with(env, "APP_ENV", "development", "STORAGE_FS_ALLOW_INSECURE_ROOT", "1")
	if cfg := mustLoad(t, devEnv); !cfg.StorageFSAllowInsecureRoot {
		t.Error("StorageFSAllowInsecureRoot = false, want true when accepted in development")
	}
}

// TestLoad_AIDefaults pins the unavailable state: no AI_* variable and no
// renamed one leaves no provider, no key and no model, and is never a load
// error — both AI operations answer 503 ai_unavailable and the AI models page
// does not exist.
func TestLoad_AIDefaults(t *testing.T) {
	cfg := mustLoad(t, validEnv())
	if cfg.AIProvider != "" || cfg.AIAPIKey != "" || cfg.AIBaseURL != "" || len(cfg.AIModels) != 0 {
		t.Errorf("AI = %q/%q/%q/%v, want everything empty by default", cfg.AIProvider, cfg.AIAPIKey, cfg.AIBaseURL, cfg.AIModels)
	}
	if cfg.CommunicationsAIModel != "" {
		t.Errorf("CommunicationsAIModel = %q, want empty: it has no default, it is imported only when set", cfg.CommunicationsAIModel)
	}
	if len(cfg.Renamed) != 0 {
		t.Errorf("Renamed = %v, want none", cfg.Renamed)
	}
}

func TestLoad_AIConfigured(t *testing.T) {
	cfg := mustLoad(t, with(validEnv(),
		"AI_PROVIDER", "  OpenAI  ",
		"AI_API_KEY", "  sk-test-key  ",
		"AI_BASE_URL", "https://llm.example.com/v1/",
		"AI_MODELS", " gpt-4o-mini , gpt-4o,, gpt-4.1 ",
	))
	if cfg.AIProvider != "openai" {
		t.Errorf("AIProvider = %q, want it trimmed and lower-cased", cfg.AIProvider)
	}
	if cfg.AIAPIKey != "sk-test-key" {
		t.Errorf("AIAPIKey = %q, want it trimmed", cfg.AIAPIKey)
	}
	if cfg.AIBaseURL != "https://llm.example.com/v1" {
		t.Errorf("AIBaseURL = %q, want the trailing slash dropped", cfg.AIBaseURL)
	}
	if want := []string{"gpt-4o-mini", "gpt-4o", "gpt-4.1"}; !slices.Equal(cfg.AIModels, want) {
		t.Errorf("AIModels = %v, want %v: trimmed, blanks dropped, the first the plan's default", cfg.AIModels, want)
	}
	if len(cfg.Renamed) != 0 {
		t.Errorf("Renamed = %v, want none when only the current names are used", cfg.Renamed)
	}
}

func TestLoad_AIRefusals(t *testing.T) {
	configured := with(validEnv(), "AI_PROVIDER", "openai", "AI_API_KEY", "sk-test-key", "AI_MODELS", "gpt-4o-mini")
	long := strings.Repeat("m", 151)
	for _, tc := range []struct {
		name string
		env  map[string]string
		want string
	}{
		{"an unknown provider", with(configured, "AI_PROVIDER", "mystery"), "AI_PROVIDER: must be one of: openai, openai-compatible, anthropic"},
		{"no key and no base URL", with(configured, "AI_API_KEY", ""), "AI_API_KEY: is required with AI_PROVIDER"},
		{"a key with a space", with(configured, "AI_API_KEY", "sk test"), "AI_API_KEY: must be at most"},
		{"no models", with(configured, "AI_MODELS", " , "), "AI_MODELS: must name at least one model"},
		{"a model twice", with(configured, "AI_MODELS", "a,b,a"), `AI_MODELS: names "a" twice`},
		{"a model with a space", with(configured, "AI_MODELS", "a b"), "AI_MODELS: names a model longer than"},
		{"a model too long", with(configured, "AI_MODELS", long), "AI_MODELS: names a model longer than"},
		{"a public http base URL", with(configured, "AI_API_KEY", "", "AI_BASE_URL", "http://llm.example.com"), "AI_BASE_URL: must be an absolute https URL: http is accepted only for a loopback"},
		{"a key over http", with(configured, "AI_BASE_URL", "http://ollama:11434/v1"), "AI_BASE_URL: must be an https URL when AI_API_KEY is set"},
		{"a key over http to loopback", with(configured, "AI_BASE_URL", "http://127.0.0.1:11434/v1"), "AI_BASE_URL: must be an https URL when AI_API_KEY is set"},
		{"an ftp base URL", with(configured, "AI_BASE_URL", "ftp://ollama/v1"), "AI_BASE_URL: must be an absolute https URL, or an http URL"},
		{"a public IP over http", with(configured, "AI_API_KEY", "", "AI_BASE_URL", "http://8.8.8.8/v1"), "AI_BASE_URL: must be an absolute https URL: http is accepted only"},
		{"a link-local IP over http", with(configured, "AI_API_KEY", "", "AI_BASE_URL", "http://169.254.169.254/v1"), "AI_BASE_URL: must be an absolute https URL: http is accepted only"},
		{"a timeout that is not a duration", with(configured, "AI_TIMEOUT", "soon"), "AI_TIMEOUT: must be a duration above zero and at most 10m0s"},
		{"a timeout of zero", with(configured, "AI_TIMEOUT", "0s"), "AI_TIMEOUT: must be a duration above zero"},
		{"a timeout above ten minutes", with(configured, "AI_TIMEOUT", "11m"), "AI_TIMEOUT: must be a duration above zero"},
		{"a timeout without the provider", with(validEnv(), "AI_TIMEOUT", "30s"), "AI_TIMEOUT: is set without AI_PROVIDER"},
		{"a base URL with a query", with(configured, "AI_BASE_URL", "https://llm.example.com/v1?x=1"), "AI_BASE_URL: must have no user, query or fragment"},
		{"a key without the provider", with(validEnv(), "AI_API_KEY", "sk-test-key"), "AI_API_KEY: is set without AI_PROVIDER"},
		{"models without the provider", with(validEnv(), "AI_MODELS", "gpt-4o"), "AI_MODELS: is set without AI_PROVIDER"},
		{"a base URL without the provider", with(validEnv(), "AI_BASE_URL", "https://llm.example.com"), "AI_BASE_URL: is set without AI_PROVIDER"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg := loadError(t, tc.env)
			if !strings.Contains(msg, tc.want) {
				t.Errorf("error = %q, want it to contain %q", msg, tc.want)
			}
			if strings.Contains(msg, "sk-test-key") || strings.Contains(msg, "sk test") {
				t.Errorf("error = %q, must never echo the key", msg)
			}
		})
	}
}

// TestLoad_AIDefaultTimeout pins AI_TIMEOUT's default, which is there whether
// or not a provider is.
func TestLoad_AIDefaultTimeout(t *testing.T) {
	if cfg := mustLoad(t, validEnv()); cfg.AITimeout != 120*time.Second {
		t.Errorf("AITimeout = %v, want 120s", cfg.AITimeout)
	}
	cfg := mustLoad(t, with(validEnv(), "AI_PROVIDER", "openai", "AI_API_KEY", "sk", "AI_MODELS", "m", "AI_TIMEOUT", " 10m "))
	if cfg.AITimeout != 10*time.Minute {
		t.Errorf("AITimeout = %v, want 10m, the longest accepted", cfg.AITimeout)
	}
}

// TestLoad_AILocalModels pins S7: openai-compatible is a provider, the key is
// optional beside a base URL, and plain http is accepted for a loopback,
// private-network or single-label host, without resolving any name.
func TestLoad_AILocalModels(t *testing.T) {
	local := with(validEnv(), "AI_PROVIDER", " OpenAI-Compatible ", "AI_MODELS", "qwen3:14b")
	for _, base := range []string{
		"http://ollama:11434/v1",
		"http://localhost:11434/v1/",
		"http://127.0.0.1:11434/v1",
		"http://[::1]:11434/v1",
		"http://10.1.2.3/v1",
		"http://172.16.0.9:8000/v1",
		"http://192.168.1.20:1234/v1",
		"http://[fd12:3456::1]/v1",
		"https://llm.example.com/v1",
	} {
		cfg := mustLoad(t, with(local, "AI_BASE_URL", base))
		if cfg.AIProvider != "openai-compatible" {
			t.Errorf("%s: AIProvider = %q, want the name the operator set, lower-cased", base, cfg.AIProvider)
		}
		if cfg.AIAPIKey != "" {
			t.Errorf("%s: AIAPIKey = %q, want none", base, cfg.AIAPIKey)
		}
		if want := strings.TrimSuffix(base, "/"); cfg.AIBaseURL != want {
			t.Errorf("AIBaseURL = %q, want %q", cfg.AIBaseURL, want)
		}
	}
	// An https endpoint may still carry a key.
	if cfg := mustLoad(t, with(local, "AI_BASE_URL", "https://llm.example.com/v1", "AI_API_KEY", "sk-test-key")); cfg.AIAPIKey != "sk-test-key" {
		t.Errorf("AIAPIKey = %q, want it kept over https", cfg.AIAPIKey)
	}
	// An empty key with no base URL is still a boot error.
	if msg := loadError(t, local); !strings.Contains(msg, "AI_API_KEY: is required") {
		t.Errorf("error = %q, want the key required without a base URL", msg)
	}
	// A public host named by a dotted name is refused over http, whatever it resolves to.
	for _, base := range []string{"http://ollama.internal/v1", "http://11.0.0.1/v1", "http://[2001:db8::1]/v1"} {
		if msg := loadError(t, with(local, "AI_BASE_URL", base)); !strings.Contains(msg, "AI_BASE_URL: must be an absolute https URL: http is accepted only") {
			t.Errorf("%s: error = %q, want the public http host refused", base, msg)
		}
	}
}

// TestLoad_AIRenamedVariables pins the one-release aliases: the three
// COMMUNICATIONS_AI_* variables that were renamed map onto AI_* exactly as
// they behaved, the one allowed model is COMMUNICATIONS_AI_MODEL (default
// gpt-4o-mini), an AI_* variable that is set wins, and every renamed variable
// set is named for the boot log.
func TestLoad_AIRenamedVariables(t *testing.T) {
	legacy := with(validEnv(), "COMMUNICATIONS_AI_ENABLED", "1", "COMMUNICATIONS_AI_API_KEY", "  sk-legacy  ")
	cfg := mustLoad(t, legacy)
	if cfg.AIProvider != "openai" || cfg.AIAPIKey != "sk-legacy" || !slices.Equal(cfg.AIModels, []string{"gpt-4o-mini"}) {
		t.Errorf("AI = %q/%q/%v, want openai, the legacy key and the legacy default model", cfg.AIProvider, cfg.AIAPIKey, cfg.AIModels)
	}
	if cfg.CommunicationsAIModel != "" {
		t.Errorf("CommunicationsAIModel = %q, want empty when the variable is unset", cfg.CommunicationsAIModel)
	}
	if want := []RenamedVariable{{Old: "COMMUNICATIONS_AI_ENABLED", New: "AI_PROVIDER"}, {Old: "COMMUNICATIONS_AI_API_KEY", New: "AI_API_KEY"}}; !slices.Equal(cfg.Renamed, want) {
		t.Errorf("Renamed = %v, want %v", cfg.Renamed, want)
	}

	withModel := mustLoad(t, with(legacy, "COMMUNICATIONS_AI_MODEL", "  gpt-4.1-mini  ", "COMMUNICATIONS_AI_PROVIDER", " OpenAI "))
	if !slices.Equal(withModel.AIModels, []string{"gpt-4.1-mini"}) || withModel.CommunicationsAIModel != "gpt-4.1-mini" {
		t.Errorf("models = %v, import model = %q, want the legacy model in both", withModel.AIModels, withModel.CommunicationsAIModel)
	}
	if len(withModel.Renamed) != 3 {
		t.Errorf("Renamed = %v, want all three named", withModel.Renamed)
	}

	// A provider this build does not implement is unavailable, never an error.
	other := mustLoad(t, with(legacy, "COMMUNICATIONS_AI_PROVIDER", "anthropic"))
	if other.AIProvider != "" || len(other.AIModels) != 0 {
		t.Errorf("AI = %q/%v, want the old rule's unavailable state for a provider that is not implemented", other.AIProvider, other.AIModels)
	}

	// Not enabled: the old variables switch nothing on, and are named to be removed.
	off := mustLoad(t, with(validEnv(), "COMMUNICATIONS_AI_ENABLED", "0", "COMMUNICATIONS_AI_API_KEY", "sk-legacy"))
	if off.AIProvider != "" {
		t.Errorf("AIProvider = %q, want none: the flag is off", off.AIProvider)
	}
	for _, r := range off.Renamed {
		if !r.Ignored {
			t.Errorf("%s is marked used, want ignored while the flag is off", r.Old)
		}
	}

	// AI_* wins; the aliases set beside them are named as ignored.
	wins := mustLoad(t, with(legacy, "AI_PROVIDER", "openai", "AI_API_KEY", "sk-new", "AI_MODELS", "gpt-4o"))
	if wins.AIAPIKey != "sk-new" || !slices.Equal(wins.AIModels, []string{"gpt-4o"}) {
		t.Errorf("AI = %q/%v, want the AI_* values", wins.AIAPIKey, wins.AIModels)
	}
	for _, r := range wins.Renamed {
		if !r.Ignored {
			t.Errorf("%s is marked used, want ignored beside AI_*", r.Old)
		}
	}

	// The strict flag syntax is kept.
	if msg := loadError(t, with(validEnv(), "COMMUNICATIONS_AI_ENABLED", "true")); !strings.Contains(msg, "COMMUNICATIONS_AI_ENABLED") {
		t.Errorf("error = %q, want a non-0/1 flag value rejected", msg)
	}
	// Enabled without a key is the old rule's unavailable state, not an error.
	if keyless := mustLoad(t, with(validEnv(), "COMMUNICATIONS_AI_ENABLED", "1")); keyless.AIProvider != "" {
		t.Errorf("AIProvider = %q, want none: enabled without a key was always unavailable", keyless.AIProvider)
	}
}

func TestLoad_BootstrapOwnerEmail(t *testing.T) {
	if cfg := mustLoad(t, validEnv()); cfg.BootstrapOwnerEmail != "" {
		t.Errorf("BootstrapOwnerEmail = %q, want empty by default", cfg.BootstrapOwnerEmail)
	}
	cfg := mustLoad(t, with(validEnv(), "BOOTSTRAP_OWNER_EMAIL", "  owner@customer.example  "))
	if cfg.BootstrapOwnerEmail != "owner@customer.example" {
		t.Errorf("BootstrapOwnerEmail = %q, want it trimmed", cfg.BootstrapOwnerEmail)
	}
	for _, bad := range []string{"not-an-address", "Owner <owner@customer.example>"} {
		if msg := loadError(t, with(validEnv(), "BOOTSTRAP_OWNER_EMAIL", bad)); !strings.Contains(msg, "BOOTSTRAP_OWNER_EMAIL: must be a plain email address") {
			t.Errorf("%q: error = %q", bad, msg)
		}
	}
	if cfg := mustLoad(t, with(validEnv(), "BOOTSTRAP_OWNER_EMAIL", "   ")); cfg.BootstrapOwnerEmail != "" {
		t.Errorf("BootstrapOwnerEmail = %q, want a whitespace-only value to load as disabled", cfg.BootstrapOwnerEmail)
	}
}

func TestLoad_Management_DisabledByDefault(t *testing.T) {
	if cfg := mustLoad(t, validEnv()); cfg.Management != nil {
		t.Errorf("Management = %+v, want nil", cfg.Management)
	}
}

// TestLoad_ManagementWithoutToken pins KR3: a port alone opens the
// listener for its probes, with no token, so every other route is refused.
func TestLoad_ManagementWithoutToken(t *testing.T) {
	cfg := mustLoad(t, with(validEnv(), "MANAGEMENT_PORT", "9090"))
	if cfg.Management == nil || cfg.Management.Port != 9090 || len(cfg.Management.Tokens)+len(cfg.Management.UsageTokens) != 0 {
		t.Errorf("Management = %+v, want port 9090 and no token", cfg.Management)
	}
}

// KR40, KR41: each variable takes one token, or two while it is changed, and
// the usage token needs no management token beside it.
func TestLoad_ManagementTokens(t *testing.T) {
	a, b, u, v := strings.Repeat("a", 32), strings.Repeat("b", 32), strings.Repeat("u", 32), strings.Repeat("v", 32)
	m := mustLoad(t, with(validEnv(), "MANAGEMENT_PORT", "9090", "MANAGEMENT_TOKEN", a+","+b, "MANAGEMENT_USAGE_TOKEN", u+","+v)).Management
	if !slices.Equal(m.Tokens, []string{a, b}) || !slices.Equal(m.UsageTokens, []string{u, v}) {
		t.Errorf("tokens = %d and %d, want both values of each", len(m.Tokens), len(m.UsageTokens))
	}
	m = mustLoad(t, with(validEnv(), "MANAGEMENT_PORT", "9090", "MANAGEMENT_USAGE_TOKEN", u)).Management
	if m.Tokens != nil || !slices.Equal(m.UsageTokens, []string{u}) {
		t.Errorf("a usage token alone: %d and %d tokens", len(m.Tokens), len(m.UsageTokens))
	}
}

func TestLoad_ShutdownDrainDelay(t *testing.T) {
	if cfg := mustLoad(t, validEnv()); cfg.ShutdownDrainDelay != 0 {
		t.Errorf("ShutdownDrainDelay defaults to %v, want 0", cfg.ShutdownDrainDelay)
	}
	for v, want := range map[string]time.Duration{"0s": 0, "10s": 10 * time.Second, "5m": 5 * time.Minute} {
		if cfg := mustLoad(t, with(validEnv(), "SHUTDOWN_DRAIN_DELAY", v)); cfg.ShutdownDrainDelay != want {
			t.Errorf("SHUTDOWN_DRAIN_DELAY=%s: %v, want %v", v, cfg.ShutdownDrainDelay, want)
		}
	}
	for _, v := range []string{"soon", "-1s", "6m"} {
		msg := loadError(t, with(validEnv(), "SHUTDOWN_DRAIN_DELAY", v))
		if !strings.Contains(msg, "SHUTDOWN_DRAIN_DELAY: must be a duration from 0s to 5m") {
			t.Errorf("SHUTDOWN_DRAIN_DELAY=%s: error = %q", v, msg)
		}
	}
}

func TestLoad_ClockMaxSkew(t *testing.T) {
	if cfg := mustLoad(t, validEnv()); cfg.ClockMaxSkew != 5*time.Second {
		t.Errorf("ClockMaxSkew defaults to %v, want 5s", cfg.ClockMaxSkew)
	}
	if cfg := mustLoad(t, with(validEnv(), "CLOCK_MAX_SKEW", "500ms")); cfg.ClockMaxSkew != 500*time.Millisecond {
		t.Errorf("CLOCK_MAX_SKEW=500ms: %v", cfg.ClockMaxSkew)
	}
	for _, v := range []string{"0s", "later"} {
		if msg := loadError(t, with(validEnv(), "CLOCK_MAX_SKEW", v)); !strings.Contains(msg, "CLOCK_MAX_SKEW: must be a positive duration") {
			t.Errorf("CLOCK_MAX_SKEW=%s: error = %q", v, msg)
		}
	}
}

func TestLoad_Management(t *testing.T) {
	token := strings.Repeat("t", 32)
	cfg := mustLoad(t, with(validEnv(), "MANAGEMENT_PORT", "9090", "MANAGEMENT_TOKEN", token))
	if cfg.Management == nil || cfg.Management.Port != 9090 || !slices.Equal(cfg.Management.Tokens, []string{token}) || cfg.Management.UsageTokens != nil {
		t.Errorf("Management = %+v", cfg.Management)
	}

	cases := []struct {
		pairs []string
		want  string
	}{
		{[]string{"MANAGEMENT_TOKEN", token}, "MANAGEMENT_PORT: is required when MANAGEMENT_TOKEN is set"},
		{[]string{"MANAGEMENT_PORT", "0", "MANAGEMENT_TOKEN", token}, "MANAGEMENT_PORT: must be an integer from 1 to 65535"},
		{[]string{"MANAGEMENT_PORT", "8080", "MANAGEMENT_TOKEN", token}, "MANAGEMENT_PORT: must differ from PORT"},
		{[]string{"MANAGEMENT_PORT", "9090", "MANAGEMENT_TOKEN", "short"}, "MANAGEMENT_TOKEN: must be at least 32 characters"},
		{[]string{"MANAGEMENT_PORT", "9090", "MANAGEMENT_TOKEN", strings.Repeat("t", 31) + " "}, "MANAGEMENT_TOKEN: must not contain whitespace"},
		{[]string{"MANAGEMENT_PORT", "9090", "MANAGEMENT_TOKEN", "   "}, "MANAGEMENT_TOKEN: must not contain whitespace"},
		{[]string{"MANAGEMENT_USAGE_TOKEN", token}, "MANAGEMENT_PORT: is required when MANAGEMENT_USAGE_TOKEN is set"},
		{[]string{"MANAGEMENT_PORT", "9090", "MANAGEMENT_USAGE_TOKEN", "short"}, "MANAGEMENT_USAGE_TOKEN: must be at least 32 characters"},
		{[]string{"MANAGEMENT_PORT", "9090", "MANAGEMENT_TOKEN", token + ","}, "MANAGEMENT_TOKEN: must be at least 32 characters on each side of the comma"},
		{[]string{"MANAGEMENT_PORT", "9090", "MANAGEMENT_TOKEN", token + ",short"}, "MANAGEMENT_TOKEN: must be at least 32 characters on each side of the comma"},
		{[]string{"MANAGEMENT_PORT", "9090", "MANAGEMENT_TOKEN", token + ", " + token}, "MANAGEMENT_TOKEN: must not contain whitespace"},
		{[]string{"MANAGEMENT_PORT", "9090", "MANAGEMENT_TOKEN", token + "," + token + "," + token}, "MANAGEMENT_TOKEN: must be one token, or two separated by a comma"},
		{[]string{"MANAGEMENT_PORT", "9090", "MANAGEMENT_TOKEN", token, "MANAGEMENT_USAGE_TOKEN", strings.Repeat("u", 32) + "," + token}, "MANAGEMENT_USAGE_TOKEN: must differ from MANAGEMENT_TOKEN"},
	}
	for _, tc := range cases {
		msg := loadError(t, with(validEnv(), tc.pairs...))
		if !strings.Contains(msg, tc.want) {
			t.Errorf("%v: error = %q, want %q", tc.pairs[:1], msg, tc.want)
		}
		if strings.Contains(msg, token) {
			t.Errorf("the error echoes the token: %q", msg)
		}
	}
}

// TestLoad_CustomersRegistryWorkers pins the five variables the registry
// workers read (registry workers design D7). Both switches default ON: the
// workers are what make a registry record worth relying on, so an installation
// that says nothing gets them — the same "on unless turned off" default
// WORKERS_IN_PROCESS and PEPPOL_LOOKUP_ENABLED take, and the opposite of
// flag()'s fail-safe-off switches.
func TestLoad_CustomersRegistryWorkers(t *testing.T) {
	cfg := mustLoad(t, validEnv())
	if !cfg.CustomersRegistryFeedEnabled {
		t.Error("CUSTOMERS_REGISTRY_FEED_ENABLED unset did not default to on")
	}
	if cfg.CustomersRegistryFeedPoll != 15*time.Minute {
		t.Errorf("CustomersRegistryFeedPoll = %v, want 15m", cfg.CustomersRegistryFeedPoll)
	}
	if !cfg.CustomersPeppolRecheckEnabled {
		t.Error("CUSTOMERS_PEPPOL_RECHECK_ENABLED unset did not default to on")
	}
	if cfg.CustomersPeppolRecheckPoll != 24*time.Hour {
		t.Errorf("CustomersPeppolRecheckPoll = %v, want 24h", cfg.CustomersPeppolRecheckPoll)
	}
	if cfg.CustomersPeppolRecheckAge != 720*time.Hour {
		t.Errorf("CustomersPeppolRecheckAge = %v, want 720h", cfg.CustomersPeppolRecheckAge)
	}

	tuned := mustLoad(t, with(validEnv(),
		"CUSTOMERS_REGISTRY_FEED_ENABLED", "0",
		"CUSTOMERS_REGISTRY_FEED_POLL", "5m",
		"CUSTOMERS_PEPPOL_RECHECK_ENABLED", "0",
		"CUSTOMERS_PEPPOL_RECHECK_POLL", "6h",
		"CUSTOMERS_PEPPOL_RECHECK_AGE", "168h",
	))
	if tuned.CustomersRegistryFeedEnabled || tuned.CustomersPeppolRecheckEnabled {
		t.Error("the switches did not turn off")
	}
	if tuned.CustomersRegistryFeedPoll != 5*time.Minute || tuned.CustomersPeppolRecheckPoll != 6*time.Hour ||
		tuned.CustomersPeppolRecheckAge != 168*time.Hour {
		t.Errorf("durations = %v/%v/%v, want 5m/6h/168h",
			tuned.CustomersRegistryFeedPoll, tuned.CustomersPeppolRecheckPoll, tuned.CustomersPeppolRecheckAge)
	}
}

// TestLoad_CustomersRegistryWorkersRejectNonsense pins that the switches are
// the same strict "0"/"1" every other one is and the poll cadences are
// positive durations — a zero or negative poll would make a worker's ticker
// panic or spin, which is worse than refusing to start.
func TestLoad_CustomersRegistryWorkersRejectNonsense(t *testing.T) {
	if msg := loadError(t, with(validEnv(), "CUSTOMERS_REGISTRY_FEED_ENABLED", "yes")); !strings.Contains(msg, `CUSTOMERS_REGISTRY_FEED_ENABLED: must be "0" or "1"`) {
		t.Errorf("error = %q", msg)
	}
	if msg := loadError(t, with(validEnv(), "CUSTOMERS_PEPPOL_RECHECK_ENABLED", "yes")); !strings.Contains(msg, `CUSTOMERS_PEPPOL_RECHECK_ENABLED: must be "0" or "1"`) {
		t.Errorf("error = %q", msg)
	}
	for _, field := range []string{"CUSTOMERS_REGISTRY_FEED_POLL", "CUSTOMERS_PEPPOL_RECHECK_POLL", "CUSTOMERS_PEPPOL_RECHECK_AGE"} {
		if msg := loadError(t, with(validEnv(), field, "0s")); !strings.Contains(msg, field+": must be a positive duration such as 30s") {
			t.Errorf("%s: error = %q", field, msg)
		}
		if msg := loadError(t, with(validEnv(), field, "soon")); !strings.Contains(msg, field+": must be a positive duration such as 30s") {
			t.Errorf("%s: error = %q", field, msg)
		}
	}
}

// TestLoad_IdentityIntegrationsWorker pins the API keys worker's two settings (API
// access design K15): on unless turned off, and hourly.
func TestLoad_IdentityIntegrationsWorker(t *testing.T) {
	cfg := mustLoad(t, validEnv())
	if !cfg.IdentityIntegrationsWorkerEnabled || cfg.IdentityIntegrationsWorkerPoll != time.Hour {
		t.Errorf("defaults = %v/%v, want on and 1h", cfg.IdentityIntegrationsWorkerEnabled, cfg.IdentityIntegrationsWorkerPoll)
	}
	tuned := mustLoad(t, with(validEnv(), "IDENTITY_API_KEYS_ENABLED", "0", "IDENTITY_API_KEYS_POLL", "10m"))
	if tuned.IdentityIntegrationsWorkerEnabled || tuned.IdentityIntegrationsWorkerPoll != 10*time.Minute {
		t.Errorf("tuned = %v/%v, want off and 10m", tuned.IdentityIntegrationsWorkerEnabled, tuned.IdentityIntegrationsWorkerPoll)
	}
	if msg := loadError(t, with(validEnv(), "IDENTITY_API_KEYS_POLL", "soon")); !strings.Contains(msg, "IDENTITY_API_KEYS_POLL: must be a positive duration such as 30s") {
		t.Errorf("error = %q", msg)
	}
}

// TestLoad_IdentityWebhooks pins the webhook sender's two settings (outgoing
// webhooks design W15): on unless turned off, every two seconds, and
// independent of the API keys worker's switch.
func TestLoad_IdentityWebhooks(t *testing.T) {
	cfg := mustLoad(t, validEnv())
	if !cfg.IdentityWebhooksEnabled || cfg.IdentityWebhooksPoll != 2*time.Second {
		t.Errorf("defaults = %v/%v, want on and 2s", cfg.IdentityWebhooksEnabled, cfg.IdentityWebhooksPoll)
	}
	tuned := mustLoad(t, with(validEnv(), "IDENTITY_WEBHOOKS_ENABLED", "0", "IDENTITY_WEBHOOKS_POLL", "10s"))
	if tuned.IdentityWebhooksEnabled || tuned.IdentityWebhooksPoll != 10*time.Second || !tuned.IdentityIntegrationsWorkerEnabled {
		t.Errorf("tuned = %v/%v (keys %v), want off, 10s and the keys worker on", tuned.IdentityWebhooksEnabled, tuned.IdentityWebhooksPoll, tuned.IdentityIntegrationsWorkerEnabled)
	}
	keysOff := mustLoad(t, with(validEnv(), "IDENTITY_API_KEYS_ENABLED", "0"))
	if !keysOff.IdentityWebhooksEnabled {
		t.Error("the API keys worker's switch turned the sender off")
	}
	if msg := loadError(t, with(validEnv(), "IDENTITY_WEBHOOKS_POLL", "soon")); !strings.Contains(msg, "IDENTITY_WEBHOOKS_POLL: must be a positive duration such as 30s") {
		t.Errorf("error = %q", msg)
	}
}

// TestLoad_CustomersAnonymisationWorker pins the anonymisation worker's two
// settings (customers GDPR design D4): on unless turned off — a date a person
// chose is kept whether or not the operator remembered a switch — and a daily
// cadence, since a schedule is a day.
func TestLoad_CustomersAnonymisationWorker(t *testing.T) {
	cfg := mustLoad(t, validEnv())
	if !cfg.CustomersAnonymisationEnabled {
		t.Error("CUSTOMERS_ANONYMISATION_ENABLED unset did not default to on")
	}
	if cfg.CustomersAnonymisationPoll != 24*time.Hour {
		t.Errorf("CustomersAnonymisationPoll = %v, want 24h", cfg.CustomersAnonymisationPoll)
	}
	tuned := mustLoad(t, with(validEnv(), "CUSTOMERS_ANONYMISATION_ENABLED", "0", "CUSTOMERS_ANONYMISATION_POLL", "1h"))
	if tuned.CustomersAnonymisationEnabled || tuned.CustomersAnonymisationPoll != time.Hour {
		t.Errorf("tuned = %v/%v, want off and 1h", tuned.CustomersAnonymisationEnabled, tuned.CustomersAnonymisationPoll)
	}
	if msg := loadError(t, with(validEnv(), "CUSTOMERS_ANONYMISATION_ENABLED", "yes")); !strings.Contains(msg, `CUSTOMERS_ANONYMISATION_ENABLED: must be "0" or "1"`) {
		t.Errorf("error = %q", msg)
	}
	for _, v := range []string{"0s", "soon"} {
		if msg := loadError(t, with(validEnv(), "CUSTOMERS_ANONYMISATION_POLL", v)); !strings.Contains(msg, "CUSTOMERS_ANONYMISATION_POLL: must be a positive duration such as 30s") {
			t.Errorf("%s: error = %q", v, msg)
		}
	}
}

// TestLoad_CustomersImportWorker pins the import worker's three settings
// (customers import wizard design D6): on unless turned off, a five-second
// poll since a person is watching, and thirty days of retention.
func TestLoad_CustomersImportWorker(t *testing.T) {
	cfg := mustLoad(t, validEnv())
	if !cfg.CustomersImportEnabled {
		t.Error("CUSTOMERS_IMPORT_ENABLED unset did not default to on")
	}
	if cfg.CustomersImportPoll != 5*time.Second {
		t.Errorf("CustomersImportPoll = %v, want 5s", cfg.CustomersImportPoll)
	}
	if cfg.CustomersImportRetention != 720*time.Hour {
		t.Errorf("CustomersImportRetention = %v, want 720h", cfg.CustomersImportRetention)
	}
	tuned := mustLoad(t, with(validEnv(), "CUSTOMERS_IMPORT_ENABLED", "0", "CUSTOMERS_IMPORT_POLL", "1m", "CUSTOMERS_IMPORT_RETENTION", "24h"))
	if tuned.CustomersImportEnabled || tuned.CustomersImportPoll != time.Minute || tuned.CustomersImportRetention != 24*time.Hour {
		t.Errorf("tuned = %v/%v/%v, want off, 1m and 24h", tuned.CustomersImportEnabled, tuned.CustomersImportPoll, tuned.CustomersImportRetention)
	}
	if msg := loadError(t, with(validEnv(), "CUSTOMERS_IMPORT_ENABLED", "yes")); !strings.Contains(msg, `CUSTOMERS_IMPORT_ENABLED: must be "0" or "1"`) {
		t.Errorf("error = %q", msg)
	}
	for _, field := range []string{"CUSTOMERS_IMPORT_POLL", "CUSTOMERS_IMPORT_RETENTION"} {
		for _, v := range []string{"0s", "soon"} {
			if msg := loadError(t, with(validEnv(), field, v)); !strings.Contains(msg, field+": must be a positive duration such as 30s") {
				t.Errorf("%s=%s: error = %q", field, v, msg)
			}
		}
	}
}

// TestLoad_EnergySpotPriceFeed pins the spot price worker's three settings
// (energy consumption billing design D2): off unless turned on, the public
// feed's template, a fifteen-minute poll no shorter than a minute, and a
// template that must be https and carry every placeholder.
func TestLoad_EnergySpotPriceFeed(t *testing.T) {
	cfg := mustLoad(t, validEnv())
	if cfg.EnergySpotPriceFeedEnabled {
		t.Error("ENERGY_SPOT_PRICE_FEED_ENABLED unset did not default to off")
	}
	if cfg.EnergySpotPriceFeedURL != DefaultEnergySpotPriceFeedURL {
		t.Errorf("EnergySpotPriceFeedURL = %q, want the default feed", cfg.EnergySpotPriceFeedURL)
	}
	if cfg.EnergySpotPriceFeedPoll != 15*time.Minute {
		t.Errorf("EnergySpotPriceFeedPoll = %v, want 15m", cfg.EnergySpotPriceFeedPoll)
	}
	tuned := mustLoad(t, with(validEnv(), "ENERGY_SPOT_PRICE_FEED_ENABLED", "1",
		"ENERGY_SPOT_PRICE_FEED_URL", "https://prices.example.test/{area}/{year}/{month}/{day}.json",
		"ENERGY_SPOT_PRICE_FEED_POLL", "1h"))
	if !tuned.EnergySpotPriceFeedEnabled || tuned.EnergySpotPriceFeedPoll != time.Hour ||
		tuned.EnergySpotPriceFeedURL != "https://prices.example.test/{area}/{year}/{month}/{day}.json" {
		t.Errorf("tuned = %v/%v/%q, want on, 1h and the template", tuned.EnergySpotPriceFeedEnabled, tuned.EnergySpotPriceFeedPoll, tuned.EnergySpotPriceFeedURL)
	}
	if msg := loadError(t, with(validEnv(), "ENERGY_SPOT_PRICE_FEED_ENABLED", "yes")); !strings.Contains(msg, `ENERGY_SPOT_PRICE_FEED_ENABLED: must be "0" or "1"`) {
		t.Errorf("error = %q", msg)
	}
	if msg := loadError(t, with(validEnv(), "ENERGY_SPOT_PRICE_FEED_POLL", "30s")); !strings.Contains(msg, "ENERGY_SPOT_PRICE_FEED_POLL: must be at least 1m") {
		t.Errorf("error = %q", msg)
	}
	for v, want := range map[string]string{
		"http://prices.example.test/{year}/{month}/{day}_{area}.json": "must be an absolute https URL",
		"https://prices.example.test/{year}/{month}/{day}.json":       "must contain {year}, {month}, {day} and {area}",
		"not a url": "must be an absolute https URL",
	} {
		if msg := loadError(t, with(validEnv(), "ENERGY_SPOT_PRICE_FEED_URL", v)); !strings.Contains(msg, "ENERGY_SPOT_PRICE_FEED_URL: "+want) {
			t.Errorf("%q: error = %q, want %q", v, msg, want)
		}
	}
}

// TestLoad_EnergySpotPriceService pins the spot-price service's settings
// (spot-price service design S3): off unless the URL is set, the key
// required with it, one source at a time, the URL's shape, the oldest day
// to copy, and the key redacted wherever the configuration is printed.
func TestLoad_EnergySpotPriceService(t *testing.T) {
	cfg := mustLoad(t, validEnv())
	if cfg.EnergySpotPriceServiceURL != "" || cfg.EnergySpotPriceServiceKey != "" || !cfg.EnergySpotPriceHistoryFrom.IsZero() {
		t.Errorf("unset = %q/%q/%v, want all empty", cfg.EnergySpotPriceServiceURL, cfg.EnergySpotPriceServiceKey, cfg.EnergySpotPriceHistoryFrom)
	}
	const key = "sp_0123456789abcdef"
	set := mustLoad(t, with(validEnv(), "ENERGY_SPOT_PRICE_SERVICE_URL", "http://vantigo-spotprices:8080/",
		"ENERGY_SPOT_PRICE_SERVICE_KEY", key, "ENERGY_SPOT_PRICE_HISTORY_FROM", "2021-12-01"))
	if set.EnergySpotPriceServiceURL != "http://vantigo-spotprices:8080" || set.EnergySpotPriceServiceKey != key ||
		!set.EnergySpotPriceHistoryFrom.Equal(time.Date(2021, 12, 1, 0, 0, 0, 0, time.UTC)) {
		t.Errorf("set = %q/%q/%v", set.EnergySpotPriceServiceURL, set.EnergySpotPriceServiceKey, set.EnergySpotPriceHistoryFrom)
	}
	encoded, err := json.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	for name, out := range map[string]string{"%+v": fmt.Sprintf("%+v", set), "json": string(encoded)} {
		if strings.Contains(out, key) {
			t.Errorf("%s printed the service key", name)
		}
	}
	for name, tc := range map[string]struct {
		env  []string
		want string
	}{
		"both sources": {[]string{"ENERGY_SPOT_PRICE_SERVICE_URL", "http://svc:8080", "ENERGY_SPOT_PRICE_SERVICE_KEY", key, "ENERGY_SPOT_PRICE_FEED_ENABLED", "1"},
			"ENERGY_SPOT_PRICE_SERVICE_URL: set one spot price source"},
		"no key":              {[]string{"ENERGY_SPOT_PRICE_SERVICE_URL", "http://svc:8080"}, "ENERGY_SPOT_PRICE_SERVICE_KEY: is required"},
		"a key without a URL": {[]string{"ENERGY_SPOT_PRICE_SERVICE_KEY", key}, "ENERGY_SPOT_PRICE_SERVICE_KEY: is set without"},
		"a key with a space":  {[]string{"ENERGY_SPOT_PRICE_SERVICE_URL", "http://svc:8080", "ENERGY_SPOT_PRICE_SERVICE_KEY", "sp_a b"}, "ENERGY_SPOT_PRICE_SERVICE_KEY: must be"},
		"ftp":                 {[]string{"ENERGY_SPOT_PRICE_SERVICE_URL", "ftp://svc", "ENERGY_SPOT_PRICE_SERVICE_KEY", key}, "must be an absolute http or https URL"},
		"relative":            {[]string{"ENERGY_SPOT_PRICE_SERVICE_URL", "svc:8080", "ENERGY_SPOT_PRICE_SERVICE_KEY", key}, "must be an absolute http or https URL"},
		"a path":              {[]string{"ENERGY_SPOT_PRICE_SERVICE_URL", "http://svc:8080/api/v1", "ENERGY_SPOT_PRICE_SERVICE_KEY", key}, "must be the service's base URL"},
		"user info":           {[]string{"ENERGY_SPOT_PRICE_SERVICE_URL", "http://u:p@svc:8080", "ENERGY_SPOT_PRICE_SERVICE_KEY", key}, "must be the service's base URL"},
		"a query":             {[]string{"ENERGY_SPOT_PRICE_SERVICE_URL", "http://svc:8080?key=x", "ENERGY_SPOT_PRICE_SERVICE_KEY", key}, "must be the service's base URL"},
		"a bad date":          {[]string{"ENERGY_SPOT_PRICE_HISTORY_FROM", "2021-13-01"}, "ENERGY_SPOT_PRICE_HISTORY_FROM: must be a date"},
	} {
		msg := loadError(t, with(validEnv(), tc.env...))
		if !strings.Contains(msg, tc.want) {
			t.Errorf("%s: error = %q, want %q", name, msg, tc.want)
		}
		if strings.Contains(msg, "sp_a b") || strings.Contains(msg, key) {
			t.Errorf("%s: the error echoes the key", name)
		}
	}
}

// TestLoad_EnergyImportWorker pins the energy import worker's three settings
// (energy import design D6), the customers import's under energy's name: on
// unless turned off, a five-second poll, and thirty days of retention.
func TestLoad_EnergyImportWorker(t *testing.T) {
	cfg := mustLoad(t, validEnv())
	if !cfg.EnergyImportEnabled {
		t.Error("ENERGY_IMPORT_ENABLED unset did not default to on")
	}
	if cfg.EnergyImportPoll != 5*time.Second {
		t.Errorf("EnergyImportPoll = %v, want 5s", cfg.EnergyImportPoll)
	}
	if cfg.EnergyImportRetention != 720*time.Hour {
		t.Errorf("EnergyImportRetention = %v, want 720h", cfg.EnergyImportRetention)
	}
	tuned := mustLoad(t, with(validEnv(), "ENERGY_IMPORT_ENABLED", "0", "ENERGY_IMPORT_POLL", "1m", "ENERGY_IMPORT_RETENTION", "24h"))
	if tuned.EnergyImportEnabled || tuned.EnergyImportPoll != time.Minute || tuned.EnergyImportRetention != 24*time.Hour {
		t.Errorf("tuned = %v/%v/%v, want off, 1m and 24h", tuned.EnergyImportEnabled, tuned.EnergyImportPoll, tuned.EnergyImportRetention)
	}
	if msg := loadError(t, with(validEnv(), "ENERGY_IMPORT_ENABLED", "yes")); !strings.Contains(msg, `ENERGY_IMPORT_ENABLED: must be "0" or "1"`) {
		t.Errorf("error = %q", msg)
	}
	for _, field := range []string{"ENERGY_IMPORT_POLL", "ENERGY_IMPORT_RETENTION"} {
		for _, v := range []string{"0s", "soon"} {
			if msg := loadError(t, with(validEnv(), field, v)); !strings.Contains(msg, field+": must be a positive duration such as 30s") {
				t.Errorf("%s=%s: error = %q", field, v, msg)
			}
		}
	}
}

// The two Invoices e-invoicing settings (EHF and KID design D1): the switch
// defaults on, like PEPPOL_LOOKUP_ENABLED, and is strict; the Storecove base
// URL defaults to the production API, takes http or https as BRREG_BASE_URL
// does — an operator points it at the sandbox or a mock host — and loses any
// trailing slash, so the adapter's fixed paths never double one.
func TestLoad_InvoicesEhfSettings(t *testing.T) {
	cfg := mustLoad(t, validEnv())
	if !cfg.InvoicesEhfEnabled {
		t.Error("INVOICES_EHF_ENABLED unset did not default to on")
	}
	if cfg.InvoicesStorecoveBaseURL != "https://api.storecove.com/api/v2" {
		t.Errorf("InvoicesStorecoveBaseURL = %q, want the production API without its trailing slash", cfg.InvoicesStorecoveBaseURL)
	}
	if cfg := mustLoad(t, with(validEnv(), "INVOICES_EHF_ENABLED", "0")); cfg.InvoicesEhfEnabled {
		t.Error("INVOICES_EHF_ENABLED=0 left the switch on")
	}
	if msg := loadError(t, with(validEnv(), "INVOICES_EHF_ENABLED", "yes")); !strings.Contains(msg, `INVOICES_EHF_ENABLED: must be "0" or "1"`) {
		t.Errorf("error = %q", msg)
	}
	for given, want := range map[string]string{
		"https://sandbox.example.test/api/v2/": "https://sandbox.example.test/api/v2",
		"http://127.0.0.1:8099":                "http://127.0.0.1:8099",
	} {
		if cfg := mustLoad(t, with(validEnv(), "INVOICES_STORECOVE_BASE_URL", given)); cfg.InvoicesStorecoveBaseURL != want {
			t.Errorf("INVOICES_STORECOVE_BASE_URL %q = %q, want %q", given, cfg.InvoicesStorecoveBaseURL, want)
		}
	}
	for _, bad := range []string{"not-a-url", "ftp://storecove.example.test", "https://"} {
		if msg := loadError(t, with(validEnv(), "INVOICES_STORECOVE_BASE_URL", bad)); !strings.Contains(msg, "INVOICES_STORECOVE_BASE_URL: must be an absolute http or https URL") {
			t.Errorf("%q: error = %q", bad, msg)
		}
	}
}

// TestLoad_InvoicesEfakturaSettings: the eFaktura switch ships off (plan
// D3); its base URLs default to MPS's production endpoints and must be
// https; and on, it needs the submitter's user and its three files,
// absolute and readable.
func TestLoad_InvoicesEfakturaSettings(t *testing.T) {
	cfg := mustLoad(t, validEnv())
	if cfg.InvoicesEfakturaEnabled {
		t.Error("INVOICES_EFAKTURA_ENABLED unset did not default to off")
	}
	if cfg.InvoicesMpsMandateBaseURL != "https://payments.mastercard.no/creditor-mandate" || !strings.HasPrefix(cfg.InvoicesMpsEfakturaBaseURL, "https://") {
		t.Errorf("base URLs = %q, %q", cfg.InvoicesMpsEfakturaBaseURL, cfg.InvoicesMpsMandateBaseURL)
	}
	if msg := loadError(t, with(validEnv(), "INVOICES_MPS_MANDATE_BASE_URL", "http://mtf.payments.mastercard.no")); !strings.Contains(msg, "INVOICES_MPS_MANDATE_BASE_URL: must be an absolute https URL") {
		t.Errorf("an http mandate URL: %q", msg)
	}
	msg := loadError(t, with(validEnv(), "INVOICES_EFAKTURA_ENABLED", "1"))
	for _, key := range []string{"INVOICES_MPS_CLIENT_CERT_FILE", "INVOICES_MPS_CLIENT_KEY_FILE", "INVOICES_MPS_PASSWORD_FILE", "INVOICES_MPS_USERNAME"} {
		if !strings.Contains(msg, key+": is required when INVOICES_EFAKTURA_ENABLED is on") {
			t.Errorf("on without %s: %q", key, msg)
		}
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "mps.pem")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if msg := loadError(t, with(validEnv(), "INVOICES_MPS_CLIENT_KEY_FILE", "relative/key.pem")); !strings.Contains(msg, "INVOICES_MPS_CLIENT_KEY_FILE: must be an absolute path") {
		t.Errorf("a relative key path: %q", msg)
	}
	on := mustLoad(t, with(validEnv(), "INVOICES_EFAKTURA_ENABLED", "1", "INVOICES_MPS_USERNAME", "vantigo",
		"INVOICES_MPS_CLIENT_CERT_FILE", file, "INVOICES_MPS_CLIENT_KEY_FILE", file, "INVOICES_MPS_PASSWORD_FILE", file,
		"INVOICES_MPS_EFAKTURA_BASE_URL", "https://mps.example.test/efaktura/"))
	if !on.InvoicesEfakturaEnabled || on.InvoicesMpsClientKeyFile != file || on.InvoicesMpsUsername != "vantigo" || on.InvoicesMpsEfakturaBaseURL != "https://mps.example.test/efaktura" {
		t.Errorf("on = %v %q %q %q", on.InvoicesEfakturaEnabled, on.InvoicesMpsClientKeyFile, on.InvoicesMpsUsername, on.InvoicesMpsEfakturaBaseURL)
	}
}

// STAFF_IMPORT_MAX_ROWS bounds the Staff register's import and its export
// alike (staff records plan, Task 3): default 5000, and never under 5000 — a
// lower bound would let an export written under an earlier, higher one fail
// to re-import, and the template promises five thousand rows to everyone —
// and never over 20000, past which an export outgrows the import's 5 MiB
// body. A value outside them, or one that is no number, is a configuration
// problem named by the key rather than a bound nobody chose.
func TestLoad_StaffImportMaxRows(t *testing.T) {
	if cfg := mustLoad(t, validEnv()); cfg.StaffImportMaxRows != 5000 {
		t.Errorf("StaffImportMaxRows = %d, want 5000", cfg.StaffImportMaxRows)
	}
	if cfg := mustLoad(t, with(validEnv(), "STAFF_IMPORT_MAX_ROWS", "20000")); cfg.StaffImportMaxRows != 20000 {
		t.Errorf("StaffImportMaxRows = %d, want 20000", cfg.StaffImportMaxRows)
	}
	for _, v := range []string{"4999", "0", "-1", "many", "20001", "100000"} {
		if msg := loadError(t, with(validEnv(), "STAFF_IMPORT_MAX_ROWS", v)); !strings.Contains(msg, "STAFF_IMPORT_MAX_ROWS: must be an integer from 5000 to 20000") {
			t.Errorf("%s: error = %q", v, msg)
		}
	}
}

// The Staff retention worker's two settings (staff records plan, Task 5): its
// switch, on unless turned off — a legal erase is the delivery, not an extra,
// and an installation that says nothing must still keep it — and its poll,
// an hour by default and never under a minute: every poll takes a pool
// connection for the lease and runs a pass over the deletion ledger, and a
// cadence of seconds would be a hot loop against the store, not a schedule.
func TestLoad_StaffRetentionWorker(t *testing.T) {
	cfg := mustLoad(t, validEnv())
	if !cfg.StaffRetentionEnabled {
		t.Error("STAFF_RETENTION_ENABLED unset did not default to on")
	}
	if cfg.StaffWorkersPoll != time.Hour {
		t.Errorf("StaffWorkersPoll = %v, want 1h", cfg.StaffWorkersPoll)
	}
	tuned := mustLoad(t, with(validEnv(), "STAFF_RETENTION_ENABLED", "0", "STAFF_WORKERS_POLL", "1m"))
	if tuned.StaffRetentionEnabled || tuned.StaffWorkersPoll != time.Minute {
		t.Errorf("tuned = %v/%v, want off and 1m", tuned.StaffRetentionEnabled, tuned.StaffWorkersPoll)
	}
	if msg := loadError(t, with(validEnv(), "STAFF_RETENTION_ENABLED", "yes")); !strings.Contains(msg, `STAFF_RETENTION_ENABLED: must be "0" or "1"`) {
		t.Errorf("error = %q", msg)
	}
	for _, v := range []string{"0s", "soon", "-1h", "59s"} {
		if msg := loadError(t, with(validEnv(), "STAFF_WORKERS_POLL", v)); !strings.Contains(msg, "STAFF_WORKERS_POLL: must be a duration of at least 1m") {
			t.Errorf("%s: error = %q", v, msg)
		}
	}
}

// The Staff accounts worker's switch (accounts plan, Task 4b; reading 17):
// on unless turned off — nothing is provisioned until HR turns a flag on and
// an Owner names the employee roles — and only "0" or "1".
func TestLoad_StaffAccountsWorker(t *testing.T) {
	if cfg := mustLoad(t, validEnv()); !cfg.StaffAccountsEnabled {
		t.Error("STAFF_ACCOUNTS_ENABLED unset did not default to on")
	}
	if cfg := mustLoad(t, with(validEnv(), "STAFF_ACCOUNTS_ENABLED", "0")); cfg.StaffAccountsEnabled || !cfg.StaffRetentionEnabled {
		t.Errorf("STAFF_ACCOUNTS_ENABLED=0: accounts %v, retention %v; want the accounts worker alone off", cfg.StaffAccountsEnabled, cfg.StaffRetentionEnabled)
	}
	if msg := loadError(t, with(validEnv(), "STAFF_ACCOUNTS_ENABLED", "yes")); !strings.Contains(msg, `STAFF_ACCOUNTS_ENABLED: must be "0" or "1"`) {
		t.Errorf("error = %q", msg)
	}
}

// The Staff competence worker's switch (staff competence design S7): on
// unless turned off, independent of the other two, and only "0" or "1".
func TestLoad_StaffCompetenceWorker(t *testing.T) {
	if cfg := mustLoad(t, validEnv()); !cfg.StaffCompetenceEnabled {
		t.Error("STAFF_COMPETENCE_ENABLED unset did not default to on")
	}
	if cfg := mustLoad(t, with(validEnv(), "STAFF_COMPETENCE_ENABLED", "0")); cfg.StaffCompetenceEnabled || !cfg.StaffRetentionEnabled || !cfg.StaffAccountsEnabled {
		t.Errorf("STAFF_COMPETENCE_ENABLED=0: competence %v, retention %v, accounts %v; want the competence worker alone off",
			cfg.StaffCompetenceEnabled, cfg.StaffRetentionEnabled, cfg.StaffAccountsEnabled)
	}
	if msg := loadError(t, with(validEnv(), "STAFF_COMPETENCE_ENABLED", "yes")); !strings.Contains(msg, `STAFF_COMPETENCE_ENABLED: must be "0" or "1"`) {
		t.Errorf("error = %q", msg)
	}
}

// The calendar cancellations worker's two settings (calendar invitations
// design D6): its switch, on unless turned off — a cancelled appointment is
// kept only until its last day, and an installation that says nothing must
// still erase it — and its poll, an hour by default and never under a
// minute, so a cadence of seconds is not a hot loop against the database.
func TestLoad_CalendarCancellationsWorker(t *testing.T) {
	cfg := mustLoad(t, validEnv())
	if !cfg.CalendarCancellationsEnabled {
		t.Error("CALENDAR_CANCELLATIONS_ENABLED unset did not default to on")
	}
	if cfg.CalendarWorkersPoll != time.Hour {
		t.Errorf("CalendarWorkersPoll = %v, want 1h", cfg.CalendarWorkersPoll)
	}
	tuned := mustLoad(t, with(validEnv(), "CALENDAR_CANCELLATIONS_ENABLED", "0", "CALENDAR_WORKERS_POLL", "1m"))
	if tuned.CalendarCancellationsEnabled || tuned.CalendarWorkersPoll != time.Minute {
		t.Errorf("tuned = %v/%v, want off and 1m", tuned.CalendarCancellationsEnabled, tuned.CalendarWorkersPoll)
	}
	if msg := loadError(t, with(validEnv(), "CALENDAR_CANCELLATIONS_ENABLED", "yes")); !strings.Contains(msg, `CALENDAR_CANCELLATIONS_ENABLED: must be "0" or "1"`) {
		t.Errorf("error = %q", msg)
	}
	for _, v := range []string{"0s", "soon", "-1h", "59s"} {
		if msg := loadError(t, with(validEnv(), "CALENDAR_WORKERS_POLL", v)); !strings.Contains(msg, "CALENDAR_WORKERS_POLL: must be a duration of at least 1m") {
			t.Errorf("%s: error = %q", v, msg)
		}
	}
}

// The calendar subscriptions worker's two settings (calendar feed design D7,
// D10): its switch, on unless turned off — a subscribed calendar that is never
// fetched again shows its last read for ever — and the poll, how often each
// subscription is fetched, half an hour by default and never under five
// minutes, since the worker wakes every five minutes and a shorter poll would
// promise what it cannot keep.
func TestLoad_CalendarSubscriptionsWorker(t *testing.T) {
	cfg := mustLoad(t, validEnv())
	if !cfg.CalendarSubscriptionsEnabled {
		t.Error("CALENDAR_SUBSCRIPTIONS_ENABLED unset did not default to on")
	}
	if cfg.CalendarSubscriptionsPoll != 30*time.Minute {
		t.Errorf("CalendarSubscriptionsPoll = %v, want 30m", cfg.CalendarSubscriptionsPoll)
	}
	tuned := mustLoad(t, with(validEnv(), "CALENDAR_SUBSCRIPTIONS_ENABLED", "0", "CALENDAR_SUBSCRIPTIONS_POLL", "5m"))
	if tuned.CalendarSubscriptionsEnabled || tuned.CalendarSubscriptionsPoll != 5*time.Minute {
		t.Errorf("tuned = %v/%v, want off and 5m", tuned.CalendarSubscriptionsEnabled, tuned.CalendarSubscriptionsPoll)
	}
	if msg := loadError(t, with(validEnv(), "CALENDAR_SUBSCRIPTIONS_ENABLED", "yes")); !strings.Contains(msg, `CALENDAR_SUBSCRIPTIONS_ENABLED: must be "0" or "1"`) {
		t.Errorf("error = %q", msg)
	}
	for _, v := range []string{"0s", "soon", "-30m", "4m", "4m59s"} {
		if msg := loadError(t, with(validEnv(), "CALENDAR_SUBSCRIPTIONS_POLL", v)); !strings.Contains(msg, "CALENDAR_SUBSCRIPTIONS_POLL: must be a duration of at least 5m, such as 30m") {
			t.Errorf("%s: error = %q", v, msg)
		}
	}
	// The two workers' polls are read independently: a refused cancellations
	// poll does not leave the subscriptions' unread, and both are reported.
	msg := loadError(t, with(validEnv(), "CALENDAR_WORKERS_POLL", "1s", "CALENDAR_SUBSCRIPTIONS_POLL", "1m"))
	if !strings.Contains(msg, "CALENDAR_WORKERS_POLL") || !strings.Contains(msg, "CALENDAR_SUBSCRIPTIONS_POLL") {
		t.Errorf("error = %q, want both polls refused", msg)
	}
}

// CALENDAR_MAILBOX_SYNC_ENABLED and CALENDAR_MAILBOX_SYNC_POLL (calendar
// Outlook sync design O7): the Outlook sync worker is on by default and syncs
// each person every fifteen minutes; the poll is at least a minute, the
// worker's own tick.
func TestLoad_CalendarMailboxSyncWorker(t *testing.T) {
	cfg := mustLoad(t, validEnv())
	if !cfg.CalendarMailboxSyncEnabled {
		t.Error("CALENDAR_MAILBOX_SYNC_ENABLED unset did not default to on")
	}
	if cfg.CalendarMailboxSyncPoll != 15*time.Minute {
		t.Errorf("CalendarMailboxSyncPoll = %v, want 15m", cfg.CalendarMailboxSyncPoll)
	}
	tuned := mustLoad(t, with(validEnv(), "CALENDAR_MAILBOX_SYNC_ENABLED", "0", "CALENDAR_MAILBOX_SYNC_POLL", "1m"))
	if tuned.CalendarMailboxSyncEnabled || tuned.CalendarMailboxSyncPoll != time.Minute {
		t.Errorf("tuned = %v/%v, want off and 1m", tuned.CalendarMailboxSyncEnabled, tuned.CalendarMailboxSyncPoll)
	}
	if msg := loadError(t, with(validEnv(), "CALENDAR_MAILBOX_SYNC_ENABLED", "yes")); !strings.Contains(msg, `CALENDAR_MAILBOX_SYNC_ENABLED: must be "0" or "1"`) {
		t.Errorf("error = %q", msg)
	}
	for _, v := range []string{"0s", "soon", "-15m", "59s"} {
		if msg := loadError(t, with(validEnv(), "CALENDAR_MAILBOX_SYNC_POLL", v)); !strings.Contains(msg, "CALENDAR_MAILBOX_SYNC_POLL: must be a duration of at least 1m, such as 15m") {
			t.Errorf("%s: error = %q", v, msg)
		}
	}
}

// CALENDAR_MAILBOX_NOTIFICATIONS_ENABLED (calendar Outlook sync design
// O11.1): the change notifications from Outlook are on by default, and 0
// turns them off.
func TestLoad_CalendarMailboxNotifications(t *testing.T) {
	if cfg := mustLoad(t, validEnv()); !cfg.CalendarMailboxNotificationsEnabled {
		t.Error("CALENDAR_MAILBOX_NOTIFICATIONS_ENABLED unset did not default to on")
	}
	if cfg := mustLoad(t, with(validEnv(), "CALENDAR_MAILBOX_NOTIFICATIONS_ENABLED", "0")); cfg.CalendarMailboxNotificationsEnabled {
		t.Error("CALENDAR_MAILBOX_NOTIFICATIONS_ENABLED=0 left them on")
	}
	if msg := loadError(t, with(validEnv(), "CALENDAR_MAILBOX_NOTIFICATIONS_ENABLED", "yes")); !strings.Contains(msg, `CALENDAR_MAILBOX_NOTIFICATIONS_ENABLED: must be "0" or "1"`) {
		t.Errorf("error = %q", msg)
	}
}

// PUBLIC_BASE_URL (payments port design D14): the https URL the pay page is
// reachable at from the internet, unset by default. https only; an origin
// plus APP_BASE_PATH and nothing else — no user, query or fragment, and the
// path equal to the base path, because the SPA's index is rendered once for
// that base path and StripBasePath strips only it. Its host may be APP_URL's
// or another; APP_URL's hostname on another port is refused, since the host
// filter and the public host gate compare host names without the port and
// could never tell the two apart.
func TestConfig_PublicBaseURL(t *testing.T) {
	cfg := mustLoad(t, validEnv())
	if cfg.PublicBaseURL != "" || cfg.PublicOrigin != "" || cfg.PublicHostname != "" {
		t.Errorf("unset: PublicBaseURL %q PublicOrigin %q PublicHostname %q, want all empty", cfg.PublicBaseURL, cfg.PublicOrigin, cfg.PublicHostname)
	}

	for _, tc := range []struct {
		name, given, basePath, appURL, want string
	}{
		{"http refused", "http://pay.example.com", "", "", "PUBLIC_BASE_URL: must be an absolute https URL"},
		{"not a URL", "pay.example.com", "", "", "PUBLIC_BASE_URL: must be an absolute https URL"},
		{"a user refused", "https://user@pay.example.com", "", "", "PUBLIC_BASE_URL: must carry no user, query or fragment"},
		{"a query refused", "https://pay.example.com/?a=1", "", "", "PUBLIC_BASE_URL: must carry no user, query or fragment"},
		{"a fragment refused", "https://pay.example.com/#x", "", "", "PUBLIC_BASE_URL: must carry no user, query or fragment"},
		{"another path refused", "https://pay.example.com/pay", "", "", `PUBLIC_BASE_URL: its path must equal APP_BASE_PATH ("")`},
		{"no path under a base path refused", "https://pay.example.com", "/vantigo", "", `PUBLIC_BASE_URL: its path must equal APP_BASE_PATH ("/vantigo")`},
		{"another path under a base path refused", "https://pay.example.com/other", "/vantigo", "", `PUBLIC_BASE_URL: its path must equal APP_BASE_PATH ("/vantigo")`},
		{"APP_URL's hostname on another port refused", "https://vantigo.example.com:8443", "", "", "PUBLIC_BASE_URL: must not be APP_URL's host name on another port"},
		{"a trailing dot refused", "https://pay.example.com.", "", "", "PUBLIC_BASE_URL: its host name must not end in a dot"},
		{"APP_URL's hostname with a trailing dot refused", "https://vantigo.example.com.:8443", "", "", "PUBLIC_BASE_URL: its host name must not end in a dot"},
		{"a non-ASCII host name refused", "https://betal.blåbær.no", "", "", "PUBLIC_BASE_URL: its host name must be ASCII; write an internationalised name in its punycode form (xn--…)"},
		{"APP_URL's hostname written with a trailing dot, on another port, refused", "https://vantigo.example.com:8443", "", "https://vantigo.example.com.", "PUBLIC_BASE_URL: must not be APP_URL's host name on another port"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := with(validEnv(), "PUBLIC_BASE_URL", tc.given)
			if tc.basePath != "" {
				env = with(env, "APP_BASE_PATH", tc.basePath)
			}
			if tc.appURL != "" {
				env = with(env, "APP_URL", tc.appURL)
			}
			if msg := loadError(t, env); !strings.Contains(msg, tc.want) {
				t.Errorf("%q: error = %q, want it to contain %q", tc.given, msg, tc.want)
			}
		})
	}

	for _, tc := range []struct {
		name, given, basePath, appURL, wantBase, wantOrigin, wantHost string
	}{
		{"another host", "https://Pay.Example.com", "", "", "https://pay.example.com", "https://pay.example.com", "pay.example.com"},
		{"a punycode host", "https://betal.xn--blbr-roa5c.no", "", "", "https://betal.xn--blbr-roa5c.no", "https://betal.xn--blbr-roa5c.no", "betal.xn--blbr-roa5c.no"},
		{"another host with a trailing slash", "https://pay.example.com/", "", "", "https://pay.example.com", "https://pay.example.com", "pay.example.com"},
		{"another host and port", "https://pay.example.com:8443", "", "", "https://pay.example.com:8443", "https://pay.example.com:8443", "pay.example.com"},
		{"the same host", "https://vantigo.example.com", "", "", "https://vantigo.example.com", "https://vantigo.example.com", "vantigo.example.com"},
		{"the same host, its default port written out", "https://vantigo.example.com:443", "", "", "https://vantigo.example.com:443", "https://vantigo.example.com:443", "vantigo.example.com"},
		{"the same host and explicit port", "https://vantigo.example.com:8443", "", "https://vantigo.example.com:8443", "https://vantigo.example.com:8443", "https://vantigo.example.com:8443", "vantigo.example.com"},
		{"the base path", "https://pay.example.com/vantigo", "/vantigo", "", "https://pay.example.com/vantigo", "https://pay.example.com", "pay.example.com"},
		{"the base path with a trailing slash", "https://pay.example.com/vantigo/", "/vantigo", "", "https://pay.example.com/vantigo", "https://pay.example.com", "pay.example.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := with(validEnv(), "PUBLIC_BASE_URL", tc.given)
			if tc.basePath != "" {
				env = with(env, "APP_BASE_PATH", tc.basePath)
			}
			if tc.appURL != "" {
				env = with(env, "APP_URL", tc.appURL)
			}
			cfg := mustLoad(t, env)
			if cfg.PublicBaseURL != tc.wantBase || cfg.PublicOrigin != tc.wantOrigin || cfg.PublicHostname != tc.wantHost {
				t.Errorf("%q: PublicBaseURL %q PublicOrigin %q PublicHostname %q, want %q %q %q",
					tc.given, cfg.PublicBaseURL, cfg.PublicOrigin, cfg.PublicHostname, tc.wantBase, tc.wantOrigin, tc.wantHost)
			}
		})
	}
}

// The Vipps switch and base URL (payments port design D1): the switch
// defaults on, like INVOICES_EHF_ENABLED, and is strict; the base URL
// defaults to Vipps MobilePay's production API and is validated as
// INVOICES_STORECOVE_BASE_URL is — the operator points it at the test
// environment or a mock host.
func TestConfig_InvoicesVipps(t *testing.T) {
	cfg := mustLoad(t, validEnv())
	if !cfg.InvoicesVippsEnabled {
		t.Error("INVOICES_VIPPS_ENABLED unset did not default to on")
	}
	if cfg.InvoicesVippsBaseURL != "https://api.vipps.no" {
		t.Errorf("InvoicesVippsBaseURL = %q, want the production API", cfg.InvoicesVippsBaseURL)
	}
	if cfg := mustLoad(t, with(validEnv(), "INVOICES_VIPPS_ENABLED", "0")); cfg.InvoicesVippsEnabled {
		t.Error("INVOICES_VIPPS_ENABLED=0 left the switch on")
	}
	if msg := loadError(t, with(validEnv(), "INVOICES_VIPPS_ENABLED", "yes")); !strings.Contains(msg, `INVOICES_VIPPS_ENABLED: must be "0" or "1"`) {
		t.Errorf("error = %q", msg)
	}
	if cfg := mustLoad(t, with(validEnv(), "INVOICES_VIPPS_BASE_URL", "https://apitest.vipps.no/")); cfg.InvoicesVippsBaseURL != "https://apitest.vipps.no" {
		t.Errorf("INVOICES_VIPPS_BASE_URL = %q, want the test environment without its trailing slash", cfg.InvoicesVippsBaseURL)
	}
	for _, bad := range []string{"not-a-url", "ftp://vipps.example.test", "https://"} {
		if msg := loadError(t, with(validEnv(), "INVOICES_VIPPS_BASE_URL", bad)); !strings.Contains(msg, "INVOICES_VIPPS_BASE_URL: must be an absolute http or https URL") {
			t.Errorf("%q: error = %q", bad, msg)
		}
	}
}

// The bank feed's switch and Folio's base URL (invoices bank feed design
// F3): the switch defaults on and is strict; the base URL defaults to Folio's
// API and must be https — the adapter sends the API key on every request.
func TestConfig_InvoicesBankFeed(t *testing.T) {
	cfg := mustLoad(t, validEnv())
	if !cfg.InvoicesBankFeedEnabled {
		t.Error("INVOICES_BANK_FEED_ENABLED unset did not default to on")
	}
	if cfg.InvoicesFolioBaseURL != "https://api.folio.no/v2" {
		t.Errorf("InvoicesFolioBaseURL = %q, want Folio's API", cfg.InvoicesFolioBaseURL)
	}
	if cfg := mustLoad(t, with(validEnv(), "INVOICES_BANK_FEED_ENABLED", "1")); !cfg.InvoicesBankFeedEnabled {
		t.Error("INVOICES_BANK_FEED_ENABLED=1 left the switch off")
	}
	if cfg := mustLoad(t, with(validEnv(), "INVOICES_BANK_FEED_ENABLED", "0")); cfg.InvoicesBankFeedEnabled {
		t.Error("INVOICES_BANK_FEED_ENABLED=0 left the switch on")
	}
	if msg := loadError(t, with(validEnv(), "INVOICES_BANK_FEED_ENABLED", "yes")); !strings.Contains(msg, `INVOICES_BANK_FEED_ENABLED: must be "0" or "1"`) {
		t.Errorf("error = %q", msg)
	}
	if cfg := mustLoad(t, with(validEnv(), "INVOICES_FOLIO_BASE_URL", "https://folio.example.test/v2/")); cfg.InvoicesFolioBaseURL != "https://folio.example.test/v2" {
		t.Errorf("INVOICES_FOLIO_BASE_URL = %q, want the mock host without its trailing slash", cfg.InvoicesFolioBaseURL)
	}
	for _, bad := range []string{"not-a-url", "http://folio.example.test/v2", "ftp://folio.example.test", "https://"} {
		if msg := loadError(t, with(validEnv(), "INVOICES_FOLIO_BASE_URL", bad)); !strings.Contains(msg, "INVOICES_FOLIO_BASE_URL: must be an absolute https URL") {
			t.Errorf("%q: error = %q", bad, msg)
		}
	}
}

// Norges Bank's exchange rates (invoices phase 6 design I18): on by default,
// the base Norges Bank's data API, https only and without a trailing slash.
func TestConfig_InvoicesRates(t *testing.T) {
	cfg := mustLoad(t, validEnv())
	if !cfg.InvoicesRatesEnabled {
		t.Error("INVOICES_RATES_ENABLED unset did not default to on")
	}
	if cfg.InvoicesRatesURL != "https://data.norges-bank.no/api/data" {
		t.Errorf("InvoicesRatesURL = %q, want Norges Bank's data API", cfg.InvoicesRatesURL)
	}
	if cfg := mustLoad(t, with(validEnv(), "INVOICES_RATES_ENABLED", "0")); cfg.InvoicesRatesEnabled {
		t.Error("INVOICES_RATES_ENABLED=0 left the switch on")
	}
	if cfg := mustLoad(t, with(validEnv(), "INVOICES_RATES_URL", "https://rates.example.test/api/data/")); cfg.InvoicesRatesURL != "https://rates.example.test/api/data" {
		t.Errorf("INVOICES_RATES_URL = %q, want the host without its trailing slash", cfg.InvoicesRatesURL)
	}
	for _, bad := range []string{"not-a-url", "http://rates.example.test", "https://"} {
		if msg := loadError(t, with(validEnv(), "INVOICES_RATES_URL", bad)); !strings.Contains(msg, "INVOICES_RATES_URL: must be an absolute https URL") {
			t.Errorf("%q: error = %q", bad, msg)
		}
	}
}

// The bank feed worker's interval (F5): 30 minutes by default, 5 minutes to
// 24 hours, both bounds included.
func TestConfig_InvoicesBankFeedInterval(t *testing.T) {
	if cfg := mustLoad(t, validEnv()); cfg.InvoicesBankFeedInterval != 30*time.Minute {
		t.Errorf("INVOICES_BANK_FEED_INTERVAL unset = %v, want 30m", cfg.InvoicesBankFeedInterval)
	}
	for v, want := range map[string]time.Duration{"5m": 5 * time.Minute, "2h": 2 * time.Hour, "24h": 24 * time.Hour} {
		if cfg := mustLoad(t, with(validEnv(), "INVOICES_BANK_FEED_INTERVAL", v)); cfg.InvoicesBankFeedInterval != want {
			t.Errorf("INVOICES_BANK_FEED_INTERVAL=%s = %v, want %v", v, cfg.InvoicesBankFeedInterval, want)
		}
	}
	for _, bad := range []string{"4m59s", "24h1s", "0", "-30m", "thirty", "30"} {
		if msg := loadError(t, with(validEnv(), "INVOICES_BANK_FEED_INTERVAL", bad)); !strings.Contains(msg, "INVOICES_BANK_FEED_INTERVAL: must be a duration from 5m to 24h") {
			t.Errorf("%q: error = %q", bad, msg)
		}
	}
}

// TestLoad_AIContextTokens pins AI_CONTEXT_TOKENS (the Assistant design S7):
// 16000 unless set (150000 for anthropic), from 2000 to 1000000.
func TestLoad_AIContextTokens(t *testing.T) {
	if cfg := mustLoad(t, validEnv()); cfg.AIContextTokens != 16000 {
		t.Errorf("AIContextTokens = %d, want 16000", cfg.AIContextTokens)
	}
	if cfg := mustLoad(t, with(validEnv(), "AI_CONTEXT_TOKENS", "8000")); cfg.AIContextTokens != 8000 {
		t.Errorf("AIContextTokens = %d, want 8000", cfg.AIContextTokens)
	}
	anthropic := with(validEnv(), "AI_PROVIDER", "anthropic", "AI_API_KEY", "sk-ant-test-key", "AI_MODELS", "claude-sonnet-5-5")
	if cfg := mustLoad(t, anthropic); cfg.AIContextTokens != 150000 {
		t.Errorf("AIContextTokens for anthropic = %d, want 150000 (S18: summarising must not start a few turns in)", cfg.AIContextTokens)
	}
	if cfg := mustLoad(t, with(anthropic, "AI_CONTEXT_TOKENS", "60000")); cfg.AIContextTokens != 60000 {
		t.Errorf("AIContextTokens for anthropic, set = %d, want 60000", cfg.AIContextTokens)
	}
	for _, bad := range []string{"1999", "1000001", "lots"} {
		if msg := loadError(t, with(validEnv(), "AI_CONTEXT_TOKENS", bad)); !strings.Contains(msg, "AI_CONTEXT_TOKENS: must be an integer from 2000 to 1000000") {
			t.Errorf("AI_CONTEXT_TOKENS=%s: %q", bad, msg)
		}
	}
}

// TestLoad_AIAnthropic pins S18's configuration: the key is required (a base
// URL does not excuse it), the base URL is https only, AI_EFFORT and
// AI_FALLBACKS have their defaults whatever the provider, and the data is
// never local.
func TestLoad_AIAnthropic(t *testing.T) {
	anthropic := with(validEnv(), "AI_PROVIDER", " Anthropic ", "AI_API_KEY", "sk-ant-test-key", "AI_MODELS", "claude-opus-5-5,claude-sonnet-5-5,claude-haiku-5-5")
	cfg := mustLoad(t, anthropic)
	if cfg.AIProvider != "anthropic" || cfg.AIAPIKey != "sk-ant-test-key" || len(cfg.AIModels) != 3 || cfg.AIBaseURL != "" {
		t.Errorf("AI = %q/%q/%v/%q, want anthropic, the key, three models and no base URL", cfg.AIProvider, cfg.AIAPIKey, cfg.AIModels, cfg.AIBaseURL)
	}
	if cfg.AIEffort != "medium" || !cfg.AIFallbacks {
		t.Errorf("AIEffort = %q, AIFallbacks = %v, want medium and on by default", cfg.AIEffort, cfg.AIFallbacks)
	}
	if cfg.AILocal() {
		t.Error("AILocal() = true, want false: Anthropic's data leaves the installation")
	}

	cfg = mustLoad(t, with(anthropic, "AI_BASE_URL", "https://gateway.example.com/", "AI_EFFORT", " HIGH ", "AI_FALLBACKS", "off"))
	if cfg.AIBaseURL != "https://gateway.example.com" || cfg.AIEffort != "high" || cfg.AIFallbacks {
		t.Errorf("AIBaseURL = %q, AIEffort = %q, AIFallbacks = %v, want the gateway, high and off", cfg.AIBaseURL, cfg.AIEffort, cfg.AIFallbacks)
	}
	if cfg := mustLoad(t, with(anthropic, "AI_BASE_URL", "https://10.0.0.5/anthropic")); cfg.AILocal() {
		t.Error("AILocal() = true for an Anthropic gateway, want false")
	}

	for _, tc := range []struct {
		name string
		env  map[string]string
		want string
	}{
		{"no key", with(anthropic, "AI_API_KEY", ""), "AI_API_KEY: is required with AI_PROVIDER=anthropic"},
		{"no key beside a base URL", with(anthropic, "AI_API_KEY", "", "AI_BASE_URL", "https://gateway.example.com"), "AI_API_KEY: is required with AI_PROVIDER=anthropic"},
		{"an http base URL", with(anthropic, "AI_API_KEY", "", "AI_BASE_URL", "http://ollama:11434"), "AI_BASE_URL: must be an https URL with AI_PROVIDER=anthropic"},
		{"an http base URL with a key", with(anthropic, "AI_BASE_URL", "http://127.0.0.1:8080"), "AI_BASE_URL: must be an https URL with AI_PROVIDER=anthropic"},
		{"an unknown effort", with(anthropic, "AI_EFFORT", "extreme"), "AI_EFFORT: must be one of: low, medium, high, xhigh, max"},
		{"an unknown fallbacks value", with(anthropic, "AI_FALLBACKS", "maybe"), "AI_FALLBACKS: must be on or off"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg := loadError(t, tc.env)
			if !strings.Contains(msg, tc.want) {
				t.Errorf("error = %q, want it to contain %q", msg, tc.want)
			}
			if strings.Contains(msg, "sk-ant-test-key") {
				t.Errorf("error = %q, must never echo the key", msg)
			}
		})
	}
}

// TestLoad_AIEffortAndFallbacksForEveryProvider pins that the two Anthropic
// settings are read, validated and defaulted for every provider, and need no
// provider to be set: the OpenAI-compatible providers ignore them.
func TestLoad_AIEffortAndFallbacksForEveryProvider(t *testing.T) {
	cfg := mustLoad(t, validEnv())
	if cfg.AIEffort != "medium" || !cfg.AIFallbacks {
		t.Errorf("AIEffort = %q, AIFallbacks = %v, want the defaults with no provider", cfg.AIEffort, cfg.AIFallbacks)
	}
	cfg = mustLoad(t, with(validEnv(), "AI_PROVIDER", "openai", "AI_API_KEY", "sk", "AI_MODELS", "m", "AI_EFFORT", "max", "AI_FALLBACKS", "off"))
	if cfg.AIEffort != "max" || cfg.AIFallbacks {
		t.Errorf("AIEffort = %q, AIFallbacks = %v, want max and off under openai", cfg.AIEffort, cfg.AIFallbacks)
	}
	if msg := loadError(t, with(validEnv(), "AI_EFFORT", "nope")); !strings.Contains(msg, "AI_EFFORT: must be one of") {
		t.Errorf("error = %q, want AI_EFFORT refused with no provider", msg)
	}
}

// TestConfig_AILocal pins what the assistant tells an Owner about where the
// data goes: only an AI_BASE_URL on a loopback, private or single-label host
// is local.
func TestConfig_AILocal(t *testing.T) {
	for base, want := range map[string]bool{
		"":                              false,
		"https://api.example.com/v1":    false,
		"http://ollama:11434/v1":        true,
		"http://localhost:11434/v1":     true,
		"http://10.1.2.3/v1":            true,
		"https://gpu.internal.example/": false,
	} {
		cfg := &Config{AIBaseURL: base}
		if got := cfg.AILocal(); got != want {
			t.Errorf("AILocal(%q) = %v, want %v", base, got, want)
		}
	}
	var none *Config
	if none.AILocal() {
		t.Error("a nil Config is not local")
	}
}

// TestConfig_ShippingCarriers: SHIPPING_CARRIERS (orders design O51)
// defaults to bring, may withhold every carrier when empty, and refuses an
// unknown or repeated adapter; SHIPPING_BRING_BASE_URL defaults to Bring's
// API and must be https.
func TestConfig_ShippingCarriers(t *testing.T) {
	cfg := mustLoad(t, validEnv())
	if !slices.Equal(cfg.ShippingCarriers, []string{"bring"}) || !cfg.ShippingCarrierAllowed("bring") {
		t.Errorf("ShippingCarriers = %v, want [bring]", cfg.ShippingCarriers)
	}
	if cfg.ShippingBringBaseURL != "https://api.bring.com" {
		t.Errorf("ShippingBringBaseURL = %q", cfg.ShippingBringBaseURL)
	}
	if cfg := mustLoad(t, with(validEnv(), "SHIPPING_CARRIERS", "")); len(cfg.ShippingCarriers) != 0 || cfg.ShippingCarrierAllowed("bring") {
		t.Errorf("SHIPPING_CARRIERS empty = %v, want none", cfg.ShippingCarriers)
	}
	if cfg := mustLoad(t, with(validEnv(), "SHIPPING_CARRIERS", " Bring ")); !slices.Equal(cfg.ShippingCarriers, []string{"bring"}) {
		t.Errorf("SHIPPING_CARRIERS ' Bring ' = %v", cfg.ShippingCarriers)
	}
	if msg := loadError(t, with(validEnv(), "SHIPPING_CARRIERS", "bring,postnord")); !strings.Contains(msg, `SHIPPING_CARRIERS: "postnord" is not a known carrier`) {
		t.Errorf("error = %q", msg)
	}
	if msg := loadError(t, with(validEnv(), "SHIPPING_CARRIERS", "bring,bring")); !strings.Contains(msg, `SHIPPING_CARRIERS: "bring" is named twice`) {
		t.Errorf("error = %q", msg)
	}
	if cfg := mustLoad(t, with(validEnv(), "SHIPPING_BRING_BASE_URL", "https://bring.mock.example/")); cfg.ShippingBringBaseURL != "https://bring.mock.example" {
		t.Errorf("SHIPPING_BRING_BASE_URL = %q", cfg.ShippingBringBaseURL)
	}
	if msg := loadError(t, with(validEnv(), "SHIPPING_BRING_BASE_URL", "http://bring.mock.example")); !strings.Contains(msg, "SHIPPING_BRING_BASE_URL: must be an https URL") {
		t.Errorf("error = %q", msg)
	}
}

// TestLoad_AgentsConcurrency pins AGENTS_CONCURRENCY (virtual employees design
// V14): 4 by default, from 1 to 32.
func TestLoad_AgentsConcurrency(t *testing.T) {
	if cfg := mustLoad(t, validEnv()); cfg.AgentsConcurrency != 4 {
		t.Errorf("AgentsConcurrency = %d, want 4", cfg.AgentsConcurrency)
	}
	if cfg := mustLoad(t, with(validEnv(), "AGENTS_CONCURRENCY", "16")); cfg.AgentsConcurrency != 16 {
		t.Errorf("AgentsConcurrency = %d, want 16", cfg.AgentsConcurrency)
	}
	for _, bad := range []string{"0", "33", "many"} {
		if msg := loadError(t, with(validEnv(), "AGENTS_CONCURRENCY", bad)); !strings.Contains(msg, "AGENTS_CONCURRENCY: must be an integer from 1 to 32") {
			t.Errorf("AGENTS_CONCURRENCY=%s: %q", bad, msg)
		}
	}
}

// TestLoad_AccountingSaft pins Accounting's SAF-T limits: the import's file
// size and the export's split threshold, each with its default and bounds.
func TestLoad_AccountingSaft(t *testing.T) {
	cfg := mustLoad(t, validEnv())
	if cfg.AccountingSaftImportMaxBytes != 512<<20 || cfg.AccountingSaftSplitBytes != 2_000_000_000 || cfg.AccountingSaftExportRetentionDays != 90 {
		t.Errorf("defaults = %d, %d", cfg.AccountingSaftImportMaxBytes, cfg.AccountingSaftSplitBytes)
	}
	cfg = mustLoad(t, with(with(validEnv(), "ACCOUNTING_SAFT_IMPORT_MAX_BYTES", "2097152"), "ACCOUNTING_SAFT_SPLIT_BYTES", "4096"))
	if cfg.AccountingSaftImportMaxBytes != 2<<20 || cfg.AccountingSaftSplitBytes != 4096 {
		t.Errorf("set = %d, %d", cfg.AccountingSaftImportMaxBytes, cfg.AccountingSaftSplitBytes)
	}
	if msg := loadError(t, with(validEnv(), "ACCOUNTING_SAFT_SPLIT_BYTES", "10")); !strings.Contains(msg, "ACCOUNTING_SAFT_SPLIT_BYTES: must be an integer from 1024 to 2000000000") {
		t.Errorf("error = %q", msg)
	}
	if msg := loadError(t, with(validEnv(), "ACCOUNTING_SAFT_IMPORT_MAX_BYTES", "1")); !strings.Contains(msg, "ACCOUNTING_SAFT_IMPORT_MAX_BYTES") {
		t.Errorf("error = %q", msg)
	}
}

// TestLoad_AccountingSaftRetention: the export files' retention, 0 to keep
// them, at most ten years.
func TestLoad_AccountingSaftRetention(t *testing.T) {
	if cfg := mustLoad(t, with(validEnv(), "ACCOUNTING_SAFT_EXPORT_RETENTION_DAYS", "0")); cfg.AccountingSaftExportRetentionDays != 0 {
		t.Errorf("retention = %d", cfg.AccountingSaftExportRetentionDays)
	}
	if msg := loadError(t, with(validEnv(), "ACCOUNTING_SAFT_EXPORT_RETENTION_DAYS", "-1")); !strings.Contains(msg, "ACCOUNTING_SAFT_EXPORT_RETENTION_DAYS") {
		t.Errorf("error = %q", msg)
	}
}

func TestValidLink_RefusesControlCharacters(t *testing.T) {
	for _, v := range []string{"/help\tpage", "/help\rpage", "/help\npage", "https://example.com/a\nb", "java\tscript:alert(1)", "/\t/evil.example", "/a\x7fb"} {
		if ValidLink(v) {
			t.Errorf("ValidLink(%q) = true, want false", v)
		}
	}
	for _, v := range []string{"/help", "https://example.com/a?b=c&d=e", "http://example.com"} {
		if !ValidLink(v) {
			t.Errorf("ValidLink(%q) = false, want true", v)
		}
	}
}

func TestValidPlainAddress_RefusesWhatBreaksAMailtoLink(t *testing.T) {
	for _, v := range []string{`"a?cc=x@evil.example"@example.com`, `"a&b"@example.com`, `"a%40b"@example.com`, "Name <a@example.com>"} {
		if ValidPlainAddress(v) {
			t.Errorf("ValidPlainAddress(%q) = true, want false", v)
		}
	}
	if !ValidPlainAddress("support@example.com") {
		t.Error("a plain address was refused")
	}
}

func TestLoad_BrowserTelemetryFollowsTheLogExport(t *testing.T) {
	for _, c := range []struct {
		env  []string
		want bool
	}{
		{nil, false},
		{[]string{"OTEL_EXPORTER_OTLP_ENDPOINT", "http://c:4318"}, true},
		{[]string{"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT", "http://c:4318"}, true},
		{[]string{"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "http://c:4318"}, false},
		{[]string{"OTEL_EXPORTER_OTLP_ENDPOINT", "http://c:4318", "OTEL_SDK_DISABLED", "true"}, false},
		{[]string{"OTEL_EXPORTER_OTLP_ENDPOINT", "http://c:4318", "BROWSER_TELEMETRY_ENABLED", "0"}, false},
		{[]string{"BROWSER_TELEMETRY_ENABLED", "1"}, true},
	} {
		env := validEnv()
		for i := 0; i+1 < len(c.env); i += 2 {
			env = with(env, c.env[i], c.env[i+1])
		}
		if got := mustLoad(t, env).BrowserTelemetryEnabled; got != c.want {
			t.Errorf("%v: BrowserTelemetryEnabled = %v, want %v", c.env, got, c.want)
		}
	}
}
