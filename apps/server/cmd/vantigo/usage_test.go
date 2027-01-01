package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/vantigo-io/vantigo/server/internal/config"
	"github.com/vantigo-io/vantigo/server/internal/contracts"
	"github.com/vantigo-io/vantigo/server/internal/db"
	"github.com/vantigo-io/vantigo/server/internal/events"
	"github.com/vantigo-io/vantigo/server/internal/mail"
	"github.com/vantigo-io/vantigo/server/internal/testdb"
)

// asRuntimeRole migrates a fresh database as its owner and answers the
// owner's URL and that of a role made the way admin/installation.md makes
// vantigo_app: no superuser, nothing owned, and only what the owner's default
// privileges, set before the migration, give it.
func asRuntimeRole(t *testing.T) (ownerURL, runtimeURL string) {
	t.Helper()
	ctx := context.Background()
	ownerURL = testdb.URL(t)
	owner, err := pgx.Connect(ctx, ownerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = owner.Close(ctx) }()
	role := "usage_app_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	exec := func(conn *pgx.Conn, statements ...string) {
		t.Helper()
		for _, sql := range statements {
			if _, err := conn.Exec(ctx, sql); err != nil {
				t.Fatalf("%s: %v", sql, err)
			}
		}
	}
	exec(owner,
		`CREATE ROLE `+role+` LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOBYPASSRLS NOINHERIT PASSWORD 'x'`,
		`ALTER DEFAULT PRIVILEGES GRANT USAGE ON SCHEMAS TO `+role,
		`ALTER DEFAULT PRIVILEGES GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO `+role,
		`ALTER DEFAULT PRIVILEGES GRANT USAGE, SELECT ON SEQUENCES TO `+role)
	t.Cleanup(func() {
		conn, err := pgx.Connect(ctx, ownerURL)
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = conn.Close(ctx) }()
		exec(conn, `DROP OWNED BY `+role, `DROP ROLE `+role)
	})
	if err := db.ApplyMigrations(ctx, ownerURL); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(ownerURL)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(role, "x")
	return ownerURL, u.String()
}

// KR31, end to end as the least-privilege runtime role: a worker samples the
// seats and counts an event, and both it and a server answer the usage to the
// usage token, which reaches nothing else; the public listener has no such
// route.
func TestServe_UsageAsTheRuntimeRole(t *testing.T) {
	ownerURL, runtimeURL := asRuntimeRole(t)
	ctx := context.Background()
	owner, err := pgx.Connect(ctx, ownerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = owner.Close(ctx) }()
	kari := uuid.New()
	if _, err := owner.Exec(ctx, `INSERT INTO identity.users (id, email, normalized_email, email_confirmed, display_name, version, created_at, updated_at)
		VALUES ($1, 'kari@customer.example', 'KARI@CUSTOMER.EXAMPLE', true, 'Kari Nordmann', $1, now(), now())`, kari); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, `INSERT INTO platform.usage_active_users (day, user_id) VALUES ((now() AT TIME ZONE 'UTC')::date, $1)`, kari); err != nil {
		t.Fatal(err)
	}
	if err := pgx.BeginFunc(ctx, owner, func(tx pgx.Tx) error {
		return events.Publish(ctx, tx, "orders", contracts.SalesOrderConfirmed{OrderID: 1}, time.Now())
	}); err != nil {
		t.Fatal(err)
	}

	full, usageOnly := strings.Repeat("m", 32), strings.Repeat("u", 32)
	env := map[string]string{
		"DATABASE_URL": runtimeURL, "MANAGEMENT_PORT": "9090", "MANAGEMENT_TOKEN": full, "MANAGEMENT_USAGE_TOKEN": usageOnly,
		"VANTIGO_TENANT_ID": "acme", "MODULES": "customers,products",
	}
	orderCounted := regexp.MustCompile(`"metric":"orders\.confirmed","day":"[0-9-]+","value":[1-9]`)
	for _, m := range []mode{modeWorker, modeServer} {
		t.Run(commandName(m), func(t *testing.T) {
			addr := managementAddr(t)
			base, stop := startServeEnv(t, m, env)
			mgmt := "http://" + addr()
			var text string
			eventually(t, 20*time.Second, "the seats and the event are counted", func() bool {
				var code int
				code, text = get(t, mgmt+"/management/usage", usageOnly)
				// Until the worker has counted the event, orders.confirmed is answered as 0.
				return code == http.StatusOK && strings.Contains(text, `"seats.max"`) && orderCounted.MatchString(text)
			})
			var got struct {
				Tenant  string `json:"tenant"`
				Version string `json:"version"`
				Gauges  struct {
					Seats, ActiveUsers30d, Agents, Integrations, DatabaseBytes int64
					Modules                                                    []string
				} `json:"gauges"`
				Counters []struct {
					Metric, Day string
					Value       int64
					Final       bool
				} `json:"counters"`
			}
			if err := json.Unmarshal([]byte(text), &got); err != nil {
				t.Fatal(err)
			}
			g := got.Gauges
			if got.Tenant != "acme" || got.Version != "dev" || g.Seats != 1 || g.ActiveUsers30d != 1 || g.Agents != 0 || g.Integrations != 0 ||
				g.DatabaseBytes <= 0 || fmt.Sprint(g.Modules) != "[customers products]" {
				t.Errorf("usage = %s", text)
			}
			counted := map[string]int64{}
			for _, c := range got.Counters {
				counted[c.Metric] += c.Value
				if c.Final {
					t.Errorf("today is final: %+v", c)
				}
			}
			if fmt.Sprint(counted) != "map[orders.confirmed:1 seats.max:1 users.active:1]" {
				t.Errorf("counters = %v", counted)
			}
			// Who was counted is nowhere in it.
			for _, personal := range []string{kari.String(), "Kari", "customer.example"} {
				if strings.Contains(text, personal) {
					t.Errorf("the usage names a person: %s", text)
				}
			}

			for path, want := range map[string]int{"/management/status": http.StatusOK, "/management/events/deliveries": http.StatusForbidden} {
				if code, _ := get(t, mgmt+path, usageOnly); code != want {
					t.Errorf("%s with the usage token: %d, want %d", path, code, want)
				}
			}
			if code, _ := get(t, mgmt+"/management/usage", ""); code != http.StatusUnauthorized {
				t.Errorf("without a token: %d, want 401", code)
			}
			if code, _ := get(t, mgmt+"/management/usage", full); code != http.StatusOK {
				t.Errorf("with the management token: %d, want 200", code)
			}
			if code, text := get(t, base+"/management/usage", usageOnly); strings.Contains(text, `"gauges"`) {
				t.Errorf("the public listener answers the usage: %d %s", code, text)
			}
			if code := stop(); code != 0 {
				t.Errorf("exit %d", code)
			}
		})
	}
}

// Both ways the process's own mail leaves it count as mail.sent: the system
// mailbox's sender and the SMTP path a channel's or Staff's mail takes
// (Deps.SMTPSend, which a module falls back from uncounted when it is nil).
// Swaps package variables, so it must not run in parallel.
func TestModuleDeps_CountsTheMailItSends(t *testing.T) {
	pool, databaseURL := testdb.Migrated(t)
	oldSender, oldOutbound := newSender, sendOutbound
	t.Cleanup(func() { newSender, sendOutbound = oldSender, oldOutbound })
	system, channel := &mail.Fake{}, 0
	newSender = func(*config.Config, *slog.Logger) (mail.Sender, error) { return system, nil }
	sendOutbound = func(context.Context, config.MailConfig, mail.Outbound) error { channel++; return nil }

	deps, _, err := moduleDeps(serveConfig(t, databaseURL, nil), pool, slog.New(slog.DiscardHandler), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(deps.Limiter.Close)
	t.Cleanup(deps.Usage.Close)
	want := func(n int) {
		t.Helper()
		deps.Usage.Flush()
		var got int
		if err := pool.QueryRow(context.Background(), `SELECT coalesce(sum(value), 0) FROM platform.usage_counters WHERE metric = 'mail.sent'`).Scan(&got); err != nil || got != n {
			t.Errorf("mail.sent = %d, %v; want %d", got, err, n)
		}
	}
	if err := deps.Mail.Send(context.Background(), mail.Message{To: "kari@example.test"}); err != nil {
		t.Fatal(err)
	}
	want(1)
	if deps.SMTPSend == nil {
		t.Fatal("Deps.SMTPSend is nil: mail over SMTP would go out uncounted")
	}
	if err := deps.SMTPSend(context.Background(), deps.Config.Mail, mail.Outbound{To: []string{"kari@example.test"}}); err != nil {
		t.Fatal(err)
	}
	want(2)
	if len(system.Messages()) != 1 || channel != 1 {
		t.Errorf("sent %d and %d, want one each", len(system.Messages()), channel)
	}
}
