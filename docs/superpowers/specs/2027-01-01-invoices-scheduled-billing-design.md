# Invoices: scheduled billing runs — design

Revision 1, 2027-01-01. **Approved by the owner on 2027-01-02, with the recommended answer to
every question in §15.** Written against
`81196b0f1`. `srv/` is `apps/server/internal/`, `inv/` is `srv/invoices/`. Decisions are
numbered SB*n*; §15 holds the owner's questions, each with the default this text takes.

A billing run is started by a person today. This design lets one start by itself: a
**schedule** says what to invoice, how often and through which day, and a worker makes the
ordinary billing run when the time comes. It adds no second way of making, issuing or
sending an invoice.

It builds on
[energy billing](2026-10-24-energy-consumption-billing-design.md) D10 (billing runs),
[Orders](2026-11-05-orders-design.md) O40 and O43 (runs of orders, subscriptions) and
[Invoices phase 6](2026-11-17-invoices-phase6-design.md) I36 (send all), whose §13 names
"E's send jobs" as the one thing scheduled runs waited for.

## 1. What exists

**The promise.** `ROADMAP.md` says little: "a run on a schedule" was left out of phase 5 on
purpose, and phase 6's E-1 "unblocked" it. No rhythm, period, safeguard or actor is
promised, so all of those are decided here.

**Send all is built.** `POST /invoices/send-batches` takes up to 500 chosen documents or one
finished run. `invoices.send_batches` and `invoices.send_jobs` (`00205`) hold the work, and
the `invoices-send` worker carries it (`inv/send_batches.go`, `inv/send_worker.go`): channel
chosen per customer, a document delivered any way skipped, an e-mail never mailed twice by
itself (`uncertain`), the requester's permission asked again per job.

**A manual run** (`inv/billing_runs.go`, `inv/billing_worker.go`):

1. `POST /invoices/billing-runs` takes `source`, `through`, `customerIds?`, `issue` and
   `combine`. It needs `invoices:create`, and `invoices:issue` when `issue`.
2. The customers are the named ones, or everyone the source says has something due. More
   than 5,000 due rows is refused `too_many_customers`.
3. One transaction writes the run and one item per customer. `ux_billing_runs_active`
   allows **one unfinished run in the installation**.
4. `invoices-billing` carries the items under a 10-minute lease, as the run's creator,
   through the wizards' and the issue's own code. It polls every 5 seconds and takes at most
   five items a cycle, so 5,000 customers take about an hour and a half at the least.
5. An item ends `drafted`, `issued`, `skipped`, `failed` or `cancelled`. Issuing always uses
   the day the item is carried. Sending is a separate step by a person.

**What feeds a run: two sources, not every module.**

| Source | In a run | Through what |
| --- | --- | --- |
| Energy consumption | yes, `consumption` | `contracts.ConsumptionProvider` |
| Order lines and subscription periods | yes, `orders` | `contracts.BillableOrders` |
| Hours, expenses, project milestones | **no** | only the From work wizard (`POST /invoices/from-work`), for one customer at a time |

Bringing work into runs needs rules a person supplies today (grouping, timesheet, a-konto
deductions). It is a feature of its own and is out of scope (§14).

**Both sources are cumulative.** "Everything due through a date and not yet invoiced" is the
only question a run asks. What a draft or an issued invoice holds is not offered again:
`line_sources` holds settlements, and Orders' allocations hold quantities, with a unique
index per subscription line and period. This is what makes a missed or repeated run
harmless, and the design leans on it.

**Precedents for schedules.** `agents-wakeups` (`srv/agents/wakeups.go`) fires weekly and
monthly schedules in the business time zone, writes each occurrence once, and skips one
more than 12 hours late. `invoices-rates` works out the latest due moment from the clock.
Workers take time from `Deps.Clock`, which is anchored to the database, so replicas agree.
There is no general scheduler and no cron expression anywhere, and this adds neither.

**Differences between the documents and the code,** found on the way:

- The reference says the From orders wizard and a run leave out an order not in the default
  currency. The code invoices any currency turned on in the settings
  (`invoiceableCurrency`) and answers `currency_not_enabled`.
- The worker does not re-check the creator's permission in a billing run; the send worker
  does in a send batch.
- The reference and the code comment say an API key's integration user may use send all, but
  `UserMayAct` requires `kind = 'person'`, so such a batch's jobs would all end
  `requester_not_allowed`. Read, not tested; not this feature's to fix.
- A customer whose due settlements are all on drafts is skipped `no_consumption_due`, as if
  nothing were due. The orders source says `orders_held_by_drafts`. SB20 fixes this, because
  an unattended run would hide it.

## 2. The schedule

- **SB1 — A schedule makes ordinary runs.** When it is time, the worker writes a row in
  `invoices.billing_runs` with its items, exactly as the handler does, naming the schedule.
  `invoices-billing` carries it unchanged. The run's page, cancel, live updates and Send all
  work as they do today.
- **SB2 — What it holds.** A name; the source; for orders, which documents (SB6) and whether
  to combine; the customers (SB7); the rhythm (SB3); the billing day (SB5); what happens to
  the drafts (§3); and the responsible person (§5). An installation may have up to 50, for
  example consumption monthly and orders every Friday.
- **SB3 — The rhythm** is one of:
  - **weekly**, on one or more weekdays (all five working days is "daily");
  - **monthly**, on a day from 1 to 28, or on the last day of the month.

  The time is a quarter-hour from 05:00 to 20:00, 06:00 unless changed. There is no
  quarterly or yearly rhythm: a quarterly supply or a yearly subscription is due when its own
  module says so, and a monthly schedule finds it then.
- **SB4 — The calendar.**
  - Days and times are in the **business time zone** (`contracts.BusinessCalendar`),
    `Europe/Oslo` unless the Owner changed it. Invoices gets no zone of its own.
  - Norwegian clocks change between 02:00 and 03:00, outside the allowed hours, so no run
    falls in a skipped or repeated hour. An occurrence is keyed by its **date**, so neither a
    clock change nor a changed zone can fire the same date twice.
  - Days 29 to 31 cannot be chosen, because February would need a hidden rule. "Last day"
    covers the month end.
  - A monthly schedule on a fixed day may be set to **move to the next business day**
    (`holidays.NextBusinessDay`: weekends and Norwegian public holidays). It is off unless
    chosen. The billing day is still worked out from the original date. It is not offered for
    the last day, where it would move the invoice date into the next month, nor for weekly,
    where two occurrences could land on one day.
- **SB5 — The period billed** is a rule that gives the run's `through` from the occurrence's
  planned date, never from when the worker got to it:
  - **through the run's day**, the default for orders;
  - **through the end of the previous month**, the default for consumption.

  A run has no start date: it also takes what earlier runs left. Billing *ahead* (the 20th,
  for next month) is not offered. One `through` bounds both subscription periods and order
  delivery dates, so a future one would also invoice orders not yet delivered. A subscription
  billed in advance is due on the period's first day, so a run on the 1st invoices it then.
- **SB6 — Orders, subscriptions or both.** A run of orders today takes both. A schedule, and
  a manual run with it, can take only one. Subscriptions are the natural thing to issue
  unattended; an order with no delivery date is always due and would be invoiced in full.
  `DueOrder.Kind` already tells them apart, so Orders does not change.
- **SB7 — The customers** are everyone with something due, or up to 5,000 named ones.
  "Everyone" is a stored flag and never inferred from an empty list: if merges or erasures
  empty the list, the occurrence is skipped `no_customers_left`.

## 3. Drafts, issuing and sending

- **SB8 — Three levels, and drafts is the default.**

  | Level | The run | Needs |
  | --- | --- | --- |
  | **Make drafts** (default) | leaves drafts for a person to review and issue | `invoices:create` |
  | **Issue** | also issues each draft, dated the day it runs | and `invoices:issue` |
  | **Issue and send** | also makes a Send all of what was issued | and `invoices:issue` |

  Sending without issuing is impossible (`ck_billing_schedules_send`).
- **SB9 — Safeguards, because an issued invoice can only be credited.**
  1. Issuing is always an explicit choice, and the screen asks for confirmation in words:
     *Invoices will be issued without anyone looking at them first. An issued invoice cannot
     be changed, only credited.* It names the next date and the billing day.
  2. **A review limit**, in NOK including VAT, is required when the schedule issues. An
     invoice above it stays a draft, listed on the run as *Left for review*. This catches a
     wrong meter reading or a misplaced decimal. With several documents for one customer, each
     is judged alone. A document in another currency always stays a draft, so a rate is never
     a way around the limit.
  3. The responsible person's permissions are asked again when the run is made, and **for
     every customer** (SB15).
  4. Every refusal the issue knows still applies; nothing is overridden or acknowledged on
     the person's behalf.
  5. Anyone with `invoices:create` can pause a schedule or cancel its run at once.
  6. The operator can turn scheduling off for the whole installation (SB14).
- **SB10 — Sending reuses send all.**
  - When a run that sends is `done`, the worker writes its send batches through the core the
    handler uses, for the **issued** documents only, 500 to a batch.
  - `billing_runs.send_enqueued_at` is set in the same transaction, under the run's row lock.
    A restart or a second replica therefore never makes a second set. Send all's own
    per-document rules are the second barrier.
  - Send all's rate limit guards callers of the API, so the worker does not count against it.
  - A cancelled run sends nothing by itself. A person can still press Send all.
  - There is no pause between issuing and sending. Whoever wants to look first uses Issue, and
    sends from the run's page.

## 4. Once, whatever happens

- **SB11 — The occurrence is a row.** `invoices.billing_schedule_occurrences` has one row per
  schedule and planned date, unique. It is the lock, the history and the explanation:

  | State | Meaning |
  | --- | --- |
  | `waiting` | due, not yet run; `code` says what it waits for |
  | `started` | the run was made; `run_id` |
  | `nothing_due` | looked, and nobody had anything to invoice |
  | `skipped` | could not run as set up; `code` |
  | `missed` | the grace ran out, or a later occurrence took over; `code` |

- **SB12 — Two steps, each safe to repeat.**
  1. **Note it.** For every active schedule the worker works out the latest planned date whose
     moment has passed and is after `armed_at` (when the schedule was last saved with a new
     rhythm, or resumed). It inserts the occurrence with `ON CONFLICT DO NOTHING`, so replicas
     racing end in one row.
  2. **Run it.** A claim takes a `waiting` occurrence under a 5-minute lease (`FOR UPDATE SKIP
     LOCKED`) and commits. The permission, the source and the due customers are read on the
     pool, with no transaction open, as the module rules demand. Then one transaction checks
     the lease, writes the run and its items, and moves the occurrence to `started`. A crash
     before the commit leaves nothing but a lease that runs out; after it, the run exists once.
     `billing_runs.occurrence_id` is unique as the last guard.

  What the customer sees twice is prevented lower down, by the holds in §1.

  A scheduled run's items are **out of reach of a worker from a release before schedules**.
  During a rolling upgrade such a worker still claims any item that is due, and would carry it
  without the review limit, the per-customer permission check or whatever else it does not
  know, with no person watching. The items are therefore written so that only a worker that
  knows schedules finds them due (the plan's PR 2).
- **SB13 — Overlap with other runs.** Only one run is unfinished at a time.
  - An occurrence that meets one waits with `billing_run_active` and is tried each minute.
  - A person who starts a run while a scheduled one is going gets today's 409 with the run's
    number.
  - A manual run the same morning simply leaves less to invoice, perhaps `nothing_due`.
- **SB14 — Downtime.**
  - An occurrence may start up to **72 hours** late, which covers a weekend. Its `through` is
    the planned one; an issued invoice gets the actual day's date.
  - After that it is `missed` and a person is told. The limit exists so that an old database
    restored months later does not start invoicing.
  - When several dates were passed, only the latest is run. The earlier are recorded
    `missed`, `superseded`. Nothing is lost, as the latest covers their periods.
  - A new occurrence supersedes one still waiting. At most one is open per schedule
    (partial unique index).
  - **`INVOICES_BILLING_SCHEDULES_ENABLED`** (on by default, as `INVOICES_RATES_ENABLED`)
    leaves the worker out entirely. It is for a copy of production used for testing. The
    schedules page says when it is off.

## 5. Who it acts as

- **SB15 — A responsible person, not a system user.** An invoice records who issued it, and
  the worker already acts as a run's creator. The schedule names a **responsible** person:
  whoever last saved, resumed or took it over, since that is who approved it as it stands. Its
  runs are created, and its invoices issued and sent, in that name. The run also carries the
  schedule's id, so the history says "made by schedule *Strøm månedlig*, responsible Kari"
  and never looks like something Kari did at six in the morning.
- **SB16 — When the person loses access.** `Access.UserHolds` (active, not locked out, holding
  every key the level needs) is asked:
  - **before a run is made.** A no keeps the occurrence `waiting`,
    `responsible_not_allowed`, tried again every 15 minutes within the grace. A lock-out after
    wrong passwords lasts 15 minutes and so costs nothing. An attention item appears at once;
  - **for each customer** of a scheduled run. A no skips the customer with the same code. What
    was made stays, and the next occurrence picks up the rest.

  **Take over** makes the caller responsible and changes nothing else, so the waiting
  occurrence runs at its next try. The schedule is never handed to someone automatically.
- **SB17 — People only.** The schedule's writes are `x-vantigo-api: never`. A schedule is a
  standing authority that would outlive the key, and `UserHolds` answers no for an
  integration or an agent anyway. Reading is allowed to a key.

## 6. Failures and notices

- **SB18 — What can go wrong, and what follows.**

  | What | Outcome |
  | --- | --- |
  | The source module is off | `waiting`, `consumption_unavailable` or `orders_unavailable`; every 15 minutes; `missed` after the grace |
  | The source or the database fails | `waiting`, `source_failed`; every 5 minutes; the error is logged, not stored |
  | More than 5,000 rows due | `skipped`, `too_many_customers`; name customers, in several schedules |
  | One customer refused or failing | that item only, as today; the rest go on |
  | The source goes off mid-run | the remaining items are `skipped`, as today |
  | A document fails to send | send all's own states and attention item |

  A customer skipped or failed is not retried by the schedule in between. The next occurrence
  takes them, as they are still due. An item whose **draft** was made but refused at issue
  is different: the draft holds the work, so no later run takes it until someone issues or
  deletes it. The attention item says so.
- **SB19 — Notices are attention items** on the dashboard, derived from the rows, answered to
  a caller with `invoices:create`:

  | Type | When | Clears when |
  | --- | --- | --- |
  | `billingScheduleNotRun` | an active schedule's latest occurrence is `missed` or `skipped`, or `waiting` for anything but another run | a later one starts or finds nothing due, or the schedule is paused or ended |
  | `billingScheduleRunIncomplete` | its latest run is over, with customers failed, or skipped for anything but nothing due | its next run is made, or after 31 days |
  | `billingScheduleDrafts` | its runs of the last 31 days have documents still in draft | they are issued or deleted |

  The platform has no personal notification centre. E-mail to the responsible person is a
  question for the owner (§15).
- **SB20 — A hidden gap closed.** An item whose due settlements are all held by drafts is
  skipped `consumption_held_by_drafts`, not `no_consumption_due`. This also surfaces the draft
  a crash can leave off its item, a gap the reference already describes.

## 7. Pausing, changing and ending

- **SB21 — Pause** ends a waiting occurrence (`skipped`, `schedule_paused`) and starts no new
  one. A run already made goes on; cancel it on its page. **Resume** arms the schedule from
  now. Dates passed while paused are not run, but what they would have billed is still due and
  comes with the next one. The dialog says so, since a long pause gives a large first run.
- **SB22 — Saving** is a full replace with the `revision` the caller read; a stale one is a
  409. A changed rhythm arms the schedule from now and ends a waiting occurrence
  (`schedule_changed`). Any other change leaves it waiting, to run as the schedule now reads.
  A run already made is never changed: it carries its own copy of the settings.
- **SB23 — End** takes the schedule off the list for good. The row stays, as its runs name it.
- **SB24 — Run it now** is not an operation. The button opens **New billing run** filled in
  from the schedule, and the person starts an ordinary run in their own name.

## 8. Audit

- **SB25 —** `invoices.billing_schedule_changes` is append-only, guarded by a trigger: who,
  when, the action (`created`, `changed`, `paused`, `resumed`, `taken_over`, `ended`) and the
  settings after it as JSON, with the number of named customers, not their ids. Together with
  the occurrences, the run's own copied settings and the documents' issuer, it answers *who
  allowed this invoice, when, and as what*. The schedule's page shows it as **History**.

## 9. Data model

Migration numbers are the next free, assigned by the coordinator. No other schema is named.

- **`billing_schedules`**: `id`, `name`, `source`, `documents` (`all`, `orders`,
  `subscriptions`; null for consumption), `combine`, `every_customer`, `frequency`, `weekdays
  smallint[]`, `month_day` (1–28), `month_last`, `next_business_day`, `run_time`,
  `through_rule` (`run_day`, `previous_month_end`), `issue`, `review_limit numeric(14,2)`,
  `send`, `status` (`active`, `paused`, `ended`), `armed_at`, `responsible_user_id`,
  `revision`, `created_by_user_id`, `created_at`, `updated_at`, `ended_at`. Checks hold that
  the rhythm's columns match its frequency, `send` needs `issue`, and `review_limit` is set
  exactly when `issue`.
- **`billing_schedule_customers`**: `(schedule_id, customer_id)`. A merge re-points a row, or
  deletes it when the surviving customer is there already. An erasure deletes it.
- **`billing_schedule_occurrences`**: `id`, `schedule_id`, `planned_on date`, `due_at`,
  `through`, `state`, `code`, `run_id`, `next_attempt_at`, `lease_id`, `lease_until`,
  `created_at`, `finished_at`; unique `(schedule_id, planned_on)` and one `waiting` per
  schedule.
- **`billing_schedule_changes`** (SB25).
- **`billing_runs`** gains `documents`, `schedule_id`, `occurrence_id` (unique),
  `review_limit`, `send` and `send_enqueued_at`. Runs made before it read `documents = all`
  for orders and the rest empty.

An item left for review ends `drafted` in a run that issues, its `detail` giving the reason.
No new item status is needed.

## 10. Permissions

No new key. Reading is `invoices:access`. Creating, saving, pausing, resuming, taking over
and ending ask `invoices:create`. `invoices:issue` is asked too, in the handler as the manual
run does, when the schedule **as it will stand** issues. So someone who may not issue can
pause or end an issuing schedule, or save it as drafts only, but cannot resume, take over or
save it as issuing.

## 11. API

Under `/api/v1/invoices`; every write but `preview` is `x-vantigo-api: never`, and `preview`
is `read`.

| Operation | Notes |
| --- | --- |
| `GET /billing-schedules` | all but ended, with next date, latest occurrence and the responsible person's name |
| `POST /billing-schedules` | 400 on the field; 403 issue; 409 `consumption_unavailable`, `orders_unavailable`, `billing_schedule_limit` |
| `GET /billing-schedules/{id}` | with the named customers and the history; 404 |
| `PUT /billing-schedules/{id}` | with `revision`; also 409 `billing_schedule_ended` |
| `POST /billing-schedules/{id}/pause`, `/resume`, `/take-over`, `/end` | with `revision` |
| `GET /billing-schedules/{id}/occurrences` | paged, newest first |
| `POST /billing-schedules/preview` | a rhythm and billing-day rule: the next three dates with their `through`. Writes nothing |

`POST /billing-runs` takes `documents`. Runs answer `documents`, `scheduleId`,
`scheduleName`, `reviewLimit` and `send`. Meta answers `billingSchedulesEnabled`. The live
topic `invoices.billing-runs` gains the event `schedule.changed`. No domain event is added.

## 12. Screens

English and Norwegian. The Norwegian word is **Faste fakturakjøringer**.

- **Billing runs** gets a link to **Schedules** (`/invoices/billing-schedules`). A scheduled
  run shows its schedule's name in the list and on its page.
- **Schedules**: name, what, how often in words, next run and its billing day, level, the
  responsible person, status, and how the last one went.
- **New and edit**, one form: What, Customers, When, Through, Then. Beneath it the next three
  dates read as sentences: *Monday 1 February 2027 at 06:00, through 31 January 2027.*
- **A schedule's page**: its settings, its occurrences with links to the runs, History, and
  Pause, Resume, Take over, Run now, Edit and End.
- **A scheduled run's page** separates *Left for review* from other drafts.

Every sentence about a source follows that module being on, as the run dialog does today.

## 13. Workers, modules off and tests

- **The worker** `invoices-billing-schedules` polls every minute, under the switch in SB14.
  It reads the zone before any transaction and works on a pool of one. The automatic send and
  the per-customer checks belong to `invoices-billing`.
- **Energy or Orders off:** an existing schedule stays and shows *The Orders module is off*;
  its occurrences wait and are then missed (SB18). A new one for that source is refused.
  **Invoices off:** no worker runs. When it comes back, only an occurrence within the 72 hours
  starts. Each source works without the other.
- **Unit tests:** the calendar — both clock changes, leap February, last day, each Norwegian
  holiday the business-day move meets, a changed zone, `armed_at`, both `through` rules over a
  year's end.
- **Database tests:** two workers and one occurrence; a crash before and after the run's
  commit; a manual run racing a scheduled one, both ways round; 71 and 73 hours late; three
  weeks down; every code in SB18; access lost before and during a run, and taken over; the
  review limit at, over, in a foreign currency and on a retried item; the send batches once
  through a crash, and at 501 documents; pause, resume and a stale revision; merge and
  erasure, including the last named customer; the history's trigger; a pool of one.
- **Integration tests:** a monthly subscription invoiced by a schedule over two months with no
  period twice or lost; consumption with a blocked month caught up by the next run.
- **Frontend tests:** the form, the confirmation, the dates in both languages, what a caller
  without `invoices:issue` sees.

## 14. Out of scope

Hours, expenses and milestones in runs; recurring invoices without the Orders module; billing
ahead; several runs at a time, or more than 5,000 due rows in one; a schedule per
subscription, or following its printed invoice day, which today is information only; an
approval step by a second person; excluding named customers from "everyone"; scheduled
reminder runs; a general scheduler; e-mail and webhook notices.

## 15. Questions for the owner

1. **May a schedule issue, and send, by itself?** Default: **yes, as a choice, with drafts as
   the standard** and SB9's safeguards. If no, the plan's PR 3 is dropped and the rest stands.
2. **Is a review limit required when it issues?** Default: **required, with no suggested
   amount**, so someone decides what is normal for the business. Alternative: optional.
3. **May orders and subscriptions be scheduled apart?** Default: **yes** (SB6). Otherwise an
   issuing schedule for subscriptions also issues every open order.
4. **Whose name is on the invoices?** Default: **the responsible person's** (SB15).
   Alternative: a system user, which needs an identity that can issue and an issuer name on
   the document that is nobody.
5. **How late may a missed run start?** Default: **72 hours**. Shorter loses a weekend's
   outage; longer makes a restored copy more dangerous.
6. **Should the responsible person get an e-mail** when a run is done or did not start?
   Default: **not now**; attention items first. It would be a small PR of its own.
