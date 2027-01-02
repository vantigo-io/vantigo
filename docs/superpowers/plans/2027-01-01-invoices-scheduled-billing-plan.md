# Invoices: scheduled billing runs — implementation plan

Builds [`specs/2027-01-01-invoices-scheduled-billing-design.md`](../specs/2027-01-01-invoices-scheduled-billing-design.md)
(SB1–SB25). The owner approved the design on 2027-01-02 with the recommended answer to every
question in its §15, which is what this plan takes, so nothing here waits for approval; *If an
answer differs* is kept for the record.

**Abbreviations:** `srv/` is `apps/server/internal/`; `inv/` is `srv/invoices/`; `mig/` is
`srv/db/migrations/`; `fe/` is `apps/invoices/frontend/src/`; `host/` is
`apps/host/frontend/src/`; `en/` and `nb/` are under `docs/src/content/docs/`.

## The pull requests

Each is merged on its own and leaves `main` working.

| PR | Brings | Needs | Migration |
| --- | --- | --- | --- |
| **1** | Runs: orders, subscriptions or both; `consumption_held_by_drafts` | — | next free |
| **2** | Schedules that make drafts: tables, worker, API | 1 | next free |
| **3** | Issuing and sending: review limit, checks per customer, automatic Send all | 2 | next free |
| **4** | The screens and the user guide | 3 (or 2, see below) | — |
| **Landing** | The Invoices page on vantigo.io, in the other repository | merged with 4 | — |

PR 2 and 3 have no screen, so nothing is offered to users until PR 4. If issuing is
rejected, 4 follows 2 directly.

Migration numbers are **assigned by the coordinator**: `00220` and `00221` are taken by PR
#432. Check again right before each merge.

**In every PR**

- Contract first: `openapi/invoices.yaml`, then generate; never edit `inv/gen`, `inv/store`,
  `srv/openapi/specs` or `api-schema.d.ts` by hand.
- Every read of a source, the calendar or `Access` is on the pool, outside transactions.
- A new migration is added to `sources` in `en/reference/invoices.md`.
- Gates: `mise run server:check`, `mise run server:test`, `mise run frontend:check`,
  `mise run docs:check`. Rebase onto `main` and let CI run again right before merging.

---

## PR 1 — What a run of orders takes

Branch `feat/invoices-billing-run-documents`. SB6, SB20.

**Files**

- `mig/00224_invoices_billing_run_documents.sql`: `billing_runs.documents` (`all`,
  `orders`, `subscriptions`), set to `all` on existing runs of orders, null for consumption.
  A run of orders may leave it null, read as `all`, because the previous release's processes
  write none while an upgrade rolls out; "null exactly for consumption" becomes a check in a
  contract migration of a later release. The down.
- `openapi/invoices.yaml`: `documents` on `InvoicesBillingRunRequest` and
  `InvoicesBillingRun`; the code `consumption_held_by_drafts`.
- `inv/queries/billing_runs.sql`, `inv/billing_runs.go` (validate; filter the `Every` read's
  customers by `DueOrder.Kind`), `inv/billing_worker.go` (the same filter in `billOrders`; the
  new code when settlements are due and all held).
- `fe/pages/-new-billing-run-modal.tsx`, `billing-runs.tsx`, `billing-run.tsx`,
  `fe/lib/errors.ts`, `fe/i18n.ts`.

**Tests**

- `billing_runs_test.go`: `documents` with consumption is a 400; absent means `all`; a
  customer with only the other kind due is not in the run.
- `billing_worker_test.go`: a customer with both, one kind taken, the other still due; the
  held code against a real draft; nothing due still answers `no_consumption_due`.
- Extend `srv/integration/subscriptions_invoicing_test.go` with a run of subscriptions only.
- The dialog and the two pages in both languages.

**Docs**

- `en/reference/invoices.md` (*Billing runs*, endpoints, codes). Correct the currency
  sentences design §1 found out of date in the same passages.
- `en/user/invoices.md` and `nb/user/invoices.md`: *A billing run of orders*; the new reason.
- `en/user/orders.md` and `nb/user/orders.md`: how a subscription's periods are invoiced.

**Verify:** in a running stack, one customer with an order and a subscription due; a run of
subscriptions leaves the order offered in From orders.

## PR 2 — Schedules that make drafts

Branch `feat/invoices-billing-schedules`. SB1–SB5, SB7, SB11–SB19, SB21–SB25, drafts only:
`issue` and `send` are not in the contract yet.

**Files**

1. `mig/<next free>_invoices_billing_schedules.sql`: the four tables of design §9, their
   checks, indexes and the history's trigger; `billing_runs.schedule_id` and
   `occurrence_id`; the fence's column on `billing_run_items` (step 5); the down.
2. `inv/billing_calendar.go`: pure functions — the latest planned date at or before a moment,
   the next *n*, the business-day move, the `through` rules. No database, no clock.
3. `inv/queries/billing_schedules.sql` and `inv/billing_schedules.go`: the handlers,
   `revision`, the history, `preview`.
4. `inv/billing_runs.go`: take the due-customers read and the run's insert out of the handler
   into cores both callers use. The handler's answers do not change.
5. `inv/billing_schedules_worker.go`: note, claim, run (SB12), the grace, the codes. Clock
   from `Deps.Clock`; add the file to `.golangci.yml`'s clock allow-list only if it needs the
   nil fallback.

   **Fence scheduled runs from old workers**, in this PR, before anything can issue. A worker
   of an earlier release claims every queued item whose `next_attempt_at` has passed and
   ignores settings it does not know: confirmed for `documents`, where it bills both kinds, and
   it would ignore `review_limit` in PR 3 the same way. So a scheduled run's items get a
   `next_attempt_at` in the far future — a real date, not `infinity`, which pgx cannot scan
   into the `time.Time` the old reads use — and their real due time in a new nullable column
   that only the new queries read. `ClaimBillingRunItem`, `RetryBillingRunItem` and
   `ReleaseBillingRunItem` take and write that column where it is set, and never move
   `next_attempt_at` back. A manual run's items leave it null and work as before.

   Checked by PR 1's reviewer against the old code: the old worker leaves such an item queued,
   and the old Cancel still works. After a rollback the run waits, holding the one place for an
   unfinished run, until someone cancels it; the upgrade notes say so.
6. `inv/module.go` (register it under the switch), `srv/config/config.go`
   (`INVOICES_BILLING_SCHEDULES_ENABLED`), `inv/meta.go`, `inv/live.go`
   (`schedule.changed`).
7. `inv/customer_slots.go`: re-point and erase the named customers; the noun
   `invoices.billingSchedules` in `srv/customers/timeline_events.go`.
8. `inv/attention.go` and `queries/attention.sql`: the three types; the host's title keys,
   sentences in both languages (`host/lib/dashboard-helpers.ts`), linking to **Billing runs**
   until PR 4 has a schedule's page to open.
9. `srv/openapi/openapi_test.go` (the new overlapping paths),
   `srv/openapi/testdata/api-marks.txt`.

**Tests**

- `billing_calendar_test.go`: the unit list of design §13.
- `billing_schedules_test.go`: every 400, 403 and 409; each action's permission; the trigger;
  what a save does to a waiting occurrence.
- `billing_schedules_worker_test.go` and `..._races_test.go`: two workers; a crash on each
  side of the commit; races with a manual run; grace; superseding; each waiting code; access
  lost and taken over; a pool of one.
- `billing_worker_test.go`: the fence. The previous release's claim statement, kept in the test
  as text, finds no item of a scheduled run — when it is made, after a retry and after a
  release — while the new claim does; cancel ends it; a manual run's item is found by both.
- `customer_slots_test.go`: merge onto a named customer and erasure of the last one, which
  must not become everyone.
- `attention_test.go`: each type appears and clears.
- `srv/integration/`: two months of a subscription; a blocked consumption month caught up;
  each source with the other module off.

**Docs**

- `en/reference/invoices.md`: a *Schedules* section after *Billing runs*; permissions,
  endpoints, attention, retention, API keys; *What comes next*.
- `en/admin/installation.md` and `nb/`: in the release's upgrade notes, what a rollback leaves of
  a scheduled run.
- `en/admin/configuration.md`, `en/admin/installation.md` and both `nb/`: the switch, the
  worker in the list of those safe on several instances, and **turn it off on a copy of
  production**.
- `en/contributing/module-boundaries.md` only where it lists workers and merge holders.

**Verify:** two server processes on one database, a schedule due in a minute: one run. Stop
both across an occurrence, start them: it runs once. Set the clock forward in a test, not on
the machine.

## PR 3 — Issue and send

Branch `feat/invoices-billing-schedules-issue`. SB8–SB10, SB16 per customer.

**Files**

- `mig/<next free>_invoices_billing_schedules_issue.sql`: `issue`, `review_limit` and `send`
  on schedules; `review_limit`, `send` and `send_enqueued_at` on runs; the checks.
- `openapi/invoices.yaml`: the three fields, on schedules and read-only on runs.
- `inv/billing_schedules.go`: the `invoices:issue` rule (design §10).
- `inv/billing_worker.go`: `UserHolds` before each item of a scheduled run; the limit in the
  one place both sources issue through (`billingClaim.issue`), so a retried item's earlier
  drafts are judged too; the send step for a run `done` with `send` and no
  `send_enqueued_at`.
- `inv/send_batches.go`: take the enqueue out of the handler into a core that runs on a given
  transaction. The handler keeps its limits and answers.

**Tests**

- The limit: equal is issued, one øre over is left, a foreign currency is left, two documents
  split, a retry after a crash does not issue what was left.
- Access lost between two customers; drafts-only schedules do not ask for `invoices:issue`.
- Sending: once through a crash and with two workers; 501 documents make two batches; only
  issued ones; none for a cancelled run; a document sent by hand meanwhile is skipped.
- Permissions: without `invoices:issue`, pause and end work on an issuing schedule; resume,
  take over and saving it as issuing are 403.
- The existing send-batch and manual-run tests pass unchanged.

**Docs:** `en/reference/invoices.md` (*Schedules*, *The billing worker*'s actor, *Send all*);
`en/admin/installation.md` and `nb/`: the billing worker now also starts sendings.

**Verify:** against a local mail catcher, an issuing and sending schedule with three
customers, one over the limit: two mails, one draft.

## PR 4 — The screens

Branch `feat/invoices-billing-schedules-ui`. Design §12.

**Files**

- `fe/api/billing-schedules.ts`, `fe/lib/billing-schedules.ts` (the rhythm in words),
  `fe/pages/billing-schedules.tsx`, `billing-schedule.tsx`, `-billing-schedule-form.tsx`;
  `billing-runs.tsx`, `billing-run.tsx` and `-new-billing-run-modal.tsx` (filled in by *Run
  now*); `fe/lib/routes.ts`, `fe/lib/errors.ts`, `fe/i18n.ts`, `fe/index.ts`.
- `host/lib/dashboard-helpers.ts`: the attention items open the schedule's page.
- `host/routes/invoices/billing-schedules.index.tsx` and `.$scheduleId.tsx`, the generated
  route tree, `host/apps.ts` if the entry must match the new path.
- `fe/assist-targets.json` and the server's copy (`invoices.billing-schedules.new`,
  `invoices.billing-schedule.take-over`); `srv/assistant/prompt.go`'s Invoices line with a
  new `promptVersion`.

**Tests:** the list, form, page and confirmation in both languages; the caller without
`invoices:issue`; a source module off; the switch off; *Run now* filled in and not started;
live refresh.

**Docs**

- `en/user/invoices.md` and `nb/user/invoices.md`: *Run billing on a schedule* — make one,
  choose the level, what the review limit does, when it did not run, pause, take over;
  corrected "Sending is not part of a run"; the permission table.
- `en/user/orders.md`, `en/user/energy.md` and both `nb/`: one sentence and a link.
- `en/user/index.md` and `nb/`: the attention items and the live pages.
- `en/reference/invoices.md`: the tour targets.

**Verify:** make, pause, take over and end a schedule in the browser in both languages;
keyboard only through the form.

## The public site — vantigo-landing

A separate pull request in `vantigo-io/vantigo-landing`, opened with PR 4 and linked both
ways. **That repository is not checked out here**, so its files were not read. AGENTS.md
there has the steps; the page is Invoices' (`web/src/apps/invoices.ts`, by AGENTS.md's
naming), written from the user guide in both languages. It must say:

- billing can run by itself, weekly or monthly, for subscriptions, orders and electricity;
- you choose how far it goes: drafts to approve, issued, or issued and sent the way each
  customer receives invoices;
- invoices above your limit wait for a person;
- a run that could not start, or customers left out, show on the dashboard;
- Norwegian: *faste fakturakjøringer*.

It must **not** say that hours, expenses or projects are invoiced on a schedule, that it
bills ahead, or that anyone is e-mailed about it. If issuing is rejected, drop the second and
third points. Run its checks and `mise run apps:check`.

## Shared files

**For the coordinator to change, not these PRs**

- `ROADMAP.md`: phase 5's "left out on purpose" (a run on a schedule), phase 6 E-1's
  "unblocked", and *Later*'s "recurring invoices", which subscriptions on a schedule now
  cover for installations with Orders.
- Migration numbers.

**Registries the PRs touch, listed so they can be sequenced**

| File | PR | Who else may be in it |
| --- | --- | --- |
| `openapi/invoices.yaml` and everything generated from it | 1, 2, 3 | the access point move; pricing |
| `inv/module.go`, `inv/meta.go` | 2 | the access point move |
| `srv/config/config.go`, `admin/configuration.md` | 2 | the access point move |
| `inv/from_orders.go`, `inv/order_lines.go` | none planned | pricing |
| `en/reference/invoices.md`, `user/invoices.md` | all | both |
| `srv/openapi/openapi_test.go`, `testdata/api-marks.txt` | 2 | any new endpoint |
| `srv/customers/timeline_events.go` | 2 | any merge holder |
| `host/lib/dashboard-helpers.ts`, `host/apps.ts`, `routeTree.gen.ts` | 2, 4 | any new screen |
| `srv/assistant/prompt.go`, `assist-targets.json` | 4 | any new screen |

The feature adds no module, so the *Adding a module* registries are untouched. Nothing here
imports `inv/accesspoint`: sending goes through `sendEhfCore`, so a move that keeps that core
is a textual conflict at most. Pricing matters only through `contracts.BillableOrders`, whose
amounts a run copies.

## If an answer differs

| Design §15 | Change |
| --- | --- |
| 1: no issuing | Drop PR 3, the level choice in 4, and two landing points |
| 1: issue, not send | Drop `send` from PR 3; people use Send all |
| 2: limit optional | The check becomes "only when `issue`"; the form warns |
| 3: not apart | PR 1 is only `consumption_held_by_drafts` |
| 4: a system user | Redesign before PR 2: identity, `UserHolds` and the issuer's name |
| 5: another limit | One constant and its sentences |
| 6: e-mail | A fifth PR: a mail when a run ends or an occurrence is missed, sent at most once |
