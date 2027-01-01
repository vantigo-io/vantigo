---
title: "Usage metrics"
description: "The metrics GET /management/usage answers, for an operator who bills by them: each name with its unit, what counts as one and when, how a day becomes final, what is never counted twice, and what is kept and for how long."
sidebar:
  order: 6
sources:
  - apps/server/internal/usage
  - apps/server/internal/identity/usage.go
---

An operator who runs Vantigo for others reads what each installation uses from
`GET /management/usage` on the private
[management listener](/en/admin/management-listener/#the-usage): a few numbers as they are
now, and counters per day. This page is the contract of those counters. No user of the
installation and no API key reaches them.

**A metric's name and meaning never change.** Names are only ever added. If something must be
counted differently, that is a new metric, and the old one stops growing. A reader ignores
the names it does not know.

## The metrics

| Metric | Unit | What counts as one | Counted |
| --- | --- | --- | --- |
| `seats.max` | people | The day's highest number of seats | Every 15 minutes, and whenever an account is made, enabled, disabled or deleted, the directory changes one, or single sign-on settings such as SCIM are changed |
| `users.active` | people | A seat that made at least one request that day in a session of their own | At the person's first request of the day |
| `ai.requests.<model>` | requests | A request to the AI provider that was answered | In process |
| `ai.tokens.input.<model>` | tokens | A token the provider reported as read, cached ones included | In process |
| `ai.tokens.output.<model>` | tokens | A token the provider reported as written | In process |
| `invoices.sent.email` | documents | An invoice or credit note the mail channel accepted | With the delivery's record |
| `invoices.sent.ehf` | documents | One the Peppol access point is known to have accepted | With the record of its acceptance |
| `invoices.sent.efaktura` | documents | One the eFaktura provider is known to have accepted | With the record of its acceptance |
| `invoices.sent.print` | documents | One that *send all* left for printing | With the send job's end |
| `invoices.issued` | documents | An invoice or credit note issued | From `invoices.document.issued` |
| `orders.confirmed` | orders | A sales order confirmed | From `orders.sales_order.confirmed` |
| `purchasing.orders.sent` | orders | A purchase order sent, by mail or marked as sent | From `purchasing.order.sent` |
| `mail.sent` | messages | A mail a provider accepted, whatever sent it and however many it was addressed to | In process |
| `api.requests` | requests | A request an integration's API key or connection made to the API and was let through | In process |
| `mcp.requests` | requests | A request an integration made to the MCP endpoint and was let through | In process |
| `webhooks.delivered` | messages | An event's webhook message the receiver answered with a 2xx; test pings do not count | With the delivery's record |
| `accounting.vouchers.posted` | vouchers | A voucher posted in the books, by a person or by Vantigo | With the voucher |

`<model>` is the model's name as the installation's `AI_MODELS` has it. Vantigo sends no SMS,
so there is no metric for it.

- **A seat** is a person who can sign in: not disabled, not locked out, not waiting to accept
  their first invitation, and, while SCIM is on, not deactivated by the directory — except an
  Owner, who can sign in even then. Agents and integrations are not seats. A seat added and
  removed the same day is in that day's `seats.max`.
- **An active person** used Vantigo through a browser session, or as an operator signed in at a
  station. An API key and an OAuth connection never make anyone active. A browser tab left
  open that fetches by itself counts as use; the error reports the web app sends do not.
- **The browser's own requests are not `api.requests`.** They follow from seats. Nor is the
  request an MCP tool call makes on the integration's behalf: the call is one `mcp.requests`. A
  request refused — a bad key, a missing permission, over the rate limit — counts as neither,
  and a replay of an [idempotent request](/en/reference/api-introduction/#retrying-safely)
  counts as the request it is.
- **The sending channels overlap with `mail.sent`.** An invoice sent by e-mail is one
  `invoices.sent.email` and one `mail.sent`.
- **An EHF or eFaktura whose answer was lost** counts on the day it is settled, when the
  provider's event or status shows that it had the document, or a person resolves the transmission
  as delivered — and not at all when it turns out never to have been accepted. Each transmission
  counts at most once.
- **Sending the same invoice twice counts twice.**

## Days

A day is a UTC day, `YYYY-MM-DD`. A metric nothing was counted under on a day has no row for
it, and a missing row is a zero. While an event still waits to be counted under a metric, that
metric always has a row for the day — with the value `0` when nothing is counted yet — and it is
not final, so a missing row never hides an event on its way. Until 72 hours after the day ended, a
missing row is a zero so far. Only `seats.max` is different: a day without it is a day no one
measured, because no worker ran and no account changed.

A day is **final** 72 hours after it ends, once no event of that day still waits to be counted.
Until then its counters may still grow: an event counts on the day it happened, not the day it was
handled, and a handling that fails is retried for about 39 hours. When no worker has run, the days
stay open until one has caught up, however long that takes. Bill by adding up final days, and a
read repeated, a restart or a second replica changes nothing.

A delivery that is [dead](/en/admin/management-listener/#the-events-outbox) holds no day open, and
neither do those waiting behind it. So one thing can add to a final day: an operator who
[retries a dead delivery](/en/admin/management-listener/#retry-one) to the handler
`platform.usage` more than 72 hours after the day ended. The day is then not final until the
delivery is handled.

## Exactness

- What is counted **with a record** commits in the same database transaction as what it
  counts, and what is counted **from an event** in the transaction that marks the event
  handled. Each is counted once, or not at all if the change was undone.
- What is counted **in process** is added to the database every 30 seconds and once more when
  the process stops. A process that is killed loses at most those 30 seconds.
- A count that cannot be exact is low, never high: a provider that took a message and whose
  answer was lost, for instance, is not counted.
- Nothing is counted back from the invoices, orders and accounts themselves. Deleting or
  erasing them leaves the counters as they are. Counting starts with the release that added
  it: earlier days are not filled in.

## What is kept

`platform.usage_counters` holds the metric, the day and the value.
`platform.usage_active_users` holds the day and the person's internal id, an opaque UUID —
no name, no address, nothing of what they did. Both are kept for 400 days and then deleted by
the `platform.usage` worker. The days a person was active are kept for those 400 days **also
after the person is deleted or erased**, so that a bill already sent can be reproduced; the id
then names no one in Vantigo any more. The endpoint never answers an id, only how many.
