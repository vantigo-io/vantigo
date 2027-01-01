package config

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The secrets TestFormat_NeverPrintsASecret configures, each distinctive so
// no other field can contain it by accident.
const (
	fmtAppSecret        = "app-secret-value-0123456789abcdefghij"
	fmtSMTPPassword     = "smtp-password-value"
	fmtOIDCClientSecret = "oidc-client-secret-value"
	fmtSCIMToken        = "scim-token-value"
	fmtSCIMPrevious     = "scim-previous-token-value"
	fmtDBPassword       = "db-password-value"
	fmtMigrationsPass   = "migrations password value"
	fmtAIKey            = "ai-api-key-value"
	fmtManagementToken  = "management-token-value-0123456789ab"
	fmtS3SecretKey      = "s3-secret-access-key-value"
)

// secretPatterns is every way fmt could render one of the secrets: the
// text itself, its hex (%x, %X), and for the byte-slice AppSecret its
// decimal bytes (%v, %d).
func secretPatterns() []string {
	var out []string
	for _, s := range []string{fmtAppSecret, fmtSMTPPassword, fmtOIDCClientSecret, fmtSCIMToken, fmtSCIMPrevious, fmtDBPassword, fmtMigrationsPass, fmtAIKey, fmtManagementToken, fmtS3SecretKey} {
		out = append(out, s, hex.EncodeToString([]byte(s)), strings.ToUpper(hex.EncodeToString([]byte(s))))
	}
	decimal := make([]string, 0, len(fmtAppSecret))
	for _, b := range []byte(fmtAppSecret) {
		decimal = append(decimal, strconv.Itoa(int(b)))
	}
	return append(out, strings.Join(decimal, " "))
}

func secretConfig(t *testing.T) *Config {
	t.Helper()
	return mustLoad(t, with(withEntra(validEnv()),
		"APP_SECRET", fmtAppSecret,
		"SMTP_USERNAME", "smtp-user",
		"SMTP_PASSWORD", fmtSMTPPassword,
		"OIDC_CLIENT_SECRET", fmtOIDCClientSecret,
		"SCIM_TOKEN", fmtSCIMToken,
		"SCIM_PREVIOUS_TOKEN", fmtSCIMPrevious,
		"SCIM_PREVIOUS_TOKEN_EXPIRES_AT", time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
		"AI_PROVIDER", "openai",
		"AI_MODELS", "gpt-4o-mini",
		"AI_API_KEY", fmtAIKey,
		"MANAGEMENT_PORT", "9090",
		"MANAGEMENT_TOKEN", fmtManagementToken,
		"STORAGE_PROVIDER", "s3",
		"STORAGE_S3_ENDPOINT", "https://s3.example.com",
		"STORAGE_S3_REGION", "europe-1",
		"STORAGE_S3_BUCKET", "acme",
		"STORAGE_S3_ACCESS_KEY_ID", "s3-access-key-id",
		"STORAGE_S3_SECRET_ACCESS_KEY", fmtS3SecretKey,
		"DATABASE_URL", "postgres://vantigo:"+fmtDBPassword+"@db.internal:5432/vantigo?sslmode=verify-full",
		"MIGRATIONS_DATABASE_URL", "host=db.internal user=owner password='"+fmtMigrationsPass+"' dbname=vantigo sslmode=verify-full",
	))
}

// assertNoSecret fails when out contains any rendering of a configured
// secret.
func assertNoSecret(t *testing.T, what, out string) {
	t.Helper()
	for _, pattern := range secretPatterns() {
		if strings.Contains(out, pattern) {
			t.Errorf("%s prints a secret (%q):\n%s", what, pattern, out)
		}
	}
}

// TestFormat_NeverPrintsASecret formats a configuration carrying every
// secret, and each sub-configuration, as values and as pointers, under
// every verb: no secret appears in any form, while the non-secret settings
// still do and a set secret still shows as set.
func TestFormat_NeverPrintsASecret(t *testing.T) {
	cfg := secretConfig(t)
	values := map[string]any{
		"Config": *cfg, "*Config": cfg,
		"MailConfig": cfg.Mail, "*MailConfig": &cfg.Mail,
		"OIDCConfig": *cfg.OIDC, "*OIDCConfig": cfg.OIDC,
		"SCIMConfig": *cfg.SCIM, "*SCIMConfig": cfg.SCIM,
		"ManagementConfig": *cfg.Management, "*ManagementConfig": cfg.Management,
	}
	for name, v := range values {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%d", "%x", "%X", "%q", "%10v"} {
			assertNoSecret(t, name+" "+verb, fmt.Sprintf(verb, v))
		}
	}

	full := fmt.Sprintf("%+v", cfg)
	for _, want := range []string{"db.internal", "smtp.example.com", "smtp-user", validEntraClientID, "Password:" + redactedText, "Token:" + redactedText} {
		if !strings.Contains(full, want) {
			t.Errorf("%%+v lost %q:\n%s", want, full)
		}
	}
}

// TestLogValue_NeverLogsASecret logs the same values through both of
// log/slog's handlers: no secret appears in either.
func TestLogValue_NeverLogsASecret(t *testing.T) {
	cfg := secretConfig(t)
	for name, newHandler := range map[string]func(*bytes.Buffer) slog.Handler{
		"text": func(b *bytes.Buffer) slog.Handler { return slog.NewTextHandler(b, nil) },
		"json": func(b *bytes.Buffer) slog.Handler { return slog.NewJSONHandler(b, nil) },
	} {
		var buf bytes.Buffer
		slog.New(newHandler(&buf)).Info("configuration",
			"cfg", *cfg, "ptr", cfg, "mail", cfg.Mail, "oidc", cfg.OIDC, "scim", cfg.SCIM, "management", cfg.Management,
			slog.Group("nested", "cfg", cfg))
		out := buf.String()
		assertNoSecret(t, name+" handler", out)
		if !strings.Contains(out, "db.internal") {
			t.Errorf("%s handler lost the non-secret settings:\n%s", name, out)
		}
	}
}

// TestMarshalJSON_NeverPrintsASecret marshals a configuration carrying
// every secret straight to JSON, and again nested inside another value, the
// way slog's JSON handler reaches it (via encoding/json, which consults
// neither Format nor LogValue): no secret appears in either case, while the
// non-secret settings still do.
func TestMarshalJSON_NeverPrintsASecret(t *testing.T) {
	cfg := secretConfig(t)

	b, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("json.Marshal(cfg): %v", err)
	}
	assertNoSecret(t, "json.Marshal(*Config)", string(b))
	if !strings.Contains(string(b), "db.internal") {
		t.Errorf("json.Marshal(*Config) lost the non-secret settings:\n%s", b)
	}

	b, err = json.Marshal(*cfg)
	if err != nil {
		t.Fatalf("json.Marshal(Config): %v", err)
	}
	assertNoSecret(t, "json.Marshal(Config)", string(b))

	nested := struct {
		Ptr   *Config
		Value Config
	}{cfg, *cfg}
	b, err = json.Marshal(nested)
	if err != nil {
		t.Fatalf("json.Marshal(nested Config): %v", err)
	}
	assertNoSecret(t, "json.Marshal(struct{*Config; Config})", string(b))
	if !strings.Contains(string(b), "db.internal") {
		t.Errorf("json.Marshal(struct{*Config; Config}) lost the non-secret settings:\n%s", b)
	}
}

// TestLogValueJSONHandler_NeverLogsASecret is TestLogValue_NeverLogsASecret's
// json-handler case for a Config reached only through encoding/json: a
// Config logged nested inside another value passed to slog.Any, as
// module.Deps is. The text handler and a directly logged Config both go
// through LogValue already, covered above; this is the gap MarshalJSON
// closes.
func TestLogValueJSONHandler_NeverLogsASecret(t *testing.T) {
	cfg := secretConfig(t)
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("x",
		slog.Any("deps", struct{ C *Config }{cfg}))
	out := buf.String()
	assertNoSecret(t, "json handler, nested *Config", out)
	if !strings.Contains(out, "db.internal") {
		t.Errorf("json handler lost the non-secret settings:\n%s", out)
	}
}

// redactDatabaseURL replaces every password a connection string can carry
// and leaves the rest readable.
func TestRedactDatabaseURL(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"", ""},
		{"postgres://vantigo@db:5432/vantigo?sslmode=verify-full", "postgres://vantigo@db:5432/vantigo?sslmode=verify-full"},
		{"postgres://vantigo:pw@db:5432/vantigo", "postgres://vantigo:redacted@db:5432/vantigo"},
		{"postgresql://db/vantigo?user=v&password=pw", "postgresql://db/vantigo?password=redacted&user=v"},
		{"postgres://db/v?sslpassword=kp", "postgres://db/v?sslpassword=redacted"},
		{"host=db password=pw dbname=v", "host=db password=redacted dbname=v"},
		{"host=db password='a b' dbname=v", "host=db password=redacted dbname=v"},
		{`host=db password=abc\ def dbname=v`, "host=db password=redacted dbname=v"},
		{"host=db password= dbname=v", "host=db password=redacted dbname=v"},
		{"host=db PASSWORD = 'p w\\' x' dbname=v", "host=db PASSWORD=redacted dbname=v"},
		{"host=db sslpassword=kp", "host=db sslpassword=redacted"},
		{"postgres://%zz:pw@db/v", redactedText},
	} {
		if got := redactDatabaseURL(tc.in); got != tc.want {
			t.Errorf("redactDatabaseURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestManagementTokenIsRedacted(t *testing.T) {
	secrets := []string{strings.Repeat("t", 32), strings.Repeat("n", 32), strings.Repeat("u", 32), strings.Repeat("v", 32)}
	cfg := mustLoad(t, with(validEnv(), "MANAGEMENT_PORT", "9090",
		"MANAGEMENT_TOKEN", secrets[0]+","+secrets[1], "MANAGEMENT_USAGE_TOKEN", secrets[2]+","+secrets[3]))
	encoded, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for name, out := range map[string]string{
		"%+v":  fmt.Sprintf("%+v", cfg),
		"%v":   fmt.Sprintf("%v", cfg.Management),
		"json": string(encoded),
	} {
		for _, secret := range secrets {
			if strings.Contains(out, secret) {
				t.Errorf("%s leaks a management token: %s", name, out)
			}
		}
	}
	if !strings.Contains(fmt.Sprintf("%+v", *cfg.Management), "9090") {
		t.Error("the port is not a secret and must stay visible")
	}
	if cfg.Management.Tokens[0] != secrets[0] {
		t.Error("formatting changed the configuration itself")
	}
}

func TestCloudflareAPITokenIsRedacted(t *testing.T) {
	token := "cloudflare-api-token-value"
	cfg := mustLoad(t, with(cloudflareEnv(), "CLOUDFLARE_EMAIL_API_TOKEN", token))
	encoded, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("config", "mail", cfg.Mail)
	for name, out := range map[string]string{
		"%+v":  fmt.Sprintf("%+v", cfg),
		"%#v":  fmt.Sprintf("%#v", cfg.Mail),
		"json": string(encoded),
		"slog": buf.String(),
	} {
		if strings.Contains(out, token) {
			t.Errorf("%s leaks the Cloudflare API token: %s", name, out)
		}
	}
	if !strings.Contains(fmt.Sprintf("%+v", cfg.Mail), "0123456789abcdef0123456789abcdef") {
		t.Error("the account ID is not a secret and must stay visible")
	}
}
