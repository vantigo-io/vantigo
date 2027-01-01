---
title: "Identity, authentication and deployment"
description: "Local accounts, users Staff manages, the accounts it announces and the roles it may give, integrations and how their API keys are judged, shared shop-floor stations with their pairing, PINs, badges and backoff, the workforce OIDC provider and SCIM, email, proxy trust, APP_SECRET-derived key material and migrations."
sidebar:
  order: 20
sources:
  - apps/host/frontend/src/lib/oauth-return.ts
  - apps/host/frontend/src/components/oauth-return-notice.tsx
  - apps/server/internal/identity
  - apps/server/internal/config
  - apps/server/cmd/vantigo
  - apps/server/internal/db/migrations/00070_identity_managed_avatars.sql
  - apps/server/internal/db/migrations/00102_identity_assistant_grants.sql
  - apps/server/internal/db/migrations/00141_identity_agent_users.sql
  - apps/server/internal/db/migrations/00142_identity_agent_grants.sql
  - apps/server/internal/db/migrations/00174_identity_stations.sql
  - apps/server/internal/db/migrations/00199_identity_api_requests.sql
  - apps/server/internal/db/migrations/00217_identity_idempotency.sql
  - apps/server/internal/live/handler.go
  - apps/server/internal/module/router.go
---
Vantigo authenticates the browser SPA and the same-origin API with an application
cookie issued by the identity module. The API answers JSON `401`/`403` problems
rather than login redirects.

**There is no antiforgery token endpoint and no `X-XSRF-TOKEN` header.** Cross-site
request forgery is refused by origin, not by a token: the server wraps every `/api`
request in Go's `http.CrossOriginProtection`, which rejects unsafe cross-site browser
requests using `Sec-Fetch-Site` (falling back to `Origin` compared against `Host`).
`APP_URL` is registered as a trusted origin so a proxy that rewrites `Host` does not
turn same-origin requests into rejections, a rejection answers `403` as an RFC 7807
problem, and a request carrying neither header — a non-browser client — passes.
Session cookies are `SameSite=Strict` as the second layer.

Run the SPA and API under one public origin. A reverse proxy may serve both paths,
but it must preserve the `Host` header: `X-Forwarded-Host` is never honoured, and
host filtering is derived from `APP_URL`. Cross-origin SPA/API hosting is not a
supported deployment shape.

The workforce OIDC provider and SCIM 2.0 are set by an Owner on the **Single sign-on**
card, not in the environment; for provider setup and the operator recovery runbook,
see [SSO and SCIM operations](/en/admin/sso-scim/).

Every setting this document names is read by
[`apps/server/internal/config/config.go`](https://github.com/vantigo-io/vantigo/blob/main/apps/server/internal/config/config.go),
whose field comments are the authoritative reference. Configuration is parsed once
at startup and **every** problem is reported at once, so a misconfigured container
fails its first boot with the complete list instead of one restart per mistake.

## Cookies

| Cookie | Purpose | Attributes |
| --- | --- | --- |
| `vantigo.session` | The authenticated session token | `HttpOnly`, `SameSite=Strict`, scoped to the base path |
| `vantigo.2fa` | A pending two-factor sign-in's ticket, 5 minutes | `HttpOnly`, `SameSite=Strict` |
| `vantigo.oidc` | OIDC state, nonce and PKCE verifier, sealed | `HttpOnly`, `SameSite=Lax` |
| `vantigo.identity.external` | The validated external identity between callback and completion, sealed | `HttpOnly`, `SameSite=Lax` |
| `vantigo.station` | A shared shop-floor station's token, 90 days (see [Shop-floor stations](#shop-floor-stations)) | `HttpOnly`, `SameSite=Strict`, scoped to the base path |

All five are `Secure` exactly when `APP_URL` is an https origin (a `Secure` cookie
never reaches an http one). The two OIDC cookies are `SameSite=Lax` on
purpose: the provider's redirect back is a cross-site top-level navigation, which
`Lax` admits and `Strict` would not. Both are sealed with AES-256-GCM under
distinct purposes, so a state cookie cannot be replayed as an external identity.

A persistent session cookie (`rememberMe` on the 2FA step) carries the standard
absolute lifetime as its `Max-Age`; the server still enforces the tighter
privileged bounds per request, whatever the cookie says.

## First Owner and local accounts

There is one deliberate, one-time bootstrap path, and it needs no secret: on a fresh
installation, visit `/setup` and provide the first Owner's email, display name and
password. That account becomes the installation's full administrator, holding both
`Owner` (every permission in every module) and `SystemAdmin` (`/admin` and
maintenance mode). No configuration names it, and no other path grants `SystemAdmin`.

**Complete setup before the installation is reachable by anyone else.** Whoever
submits `/setup` first owns the installation. While no Owner exists the process logs
a `WARN` at startup saying so; once the Owner exists, setup and bootstrap refuse every
further request.

`GET /api/v1/identity/bootstrap-status` is anonymous and returns
`{"available": true|false}`. `POST /api/v1/identity/bootstrap` remains available for
an orchestrated flow:

```bash
curl -X POST https://vantigo.example.com/api/v1/identity/bootstrap \
  -H 'Content-Type: application/json' \
  -d '{"email":"owner@example.com","displayName":"Owner","password":"a strong password"}'
```

Every change to who holds Owner — bootstrap, Owner creation, Owner invitation
acceptance and Owner demotion — serializes on a transaction advisory lock, so
concurrent bootstrap requests cannot both win. Setup and bootstrap become
unavailable once the first Owner exists. The bootstrap account is an ordinary local
password account, and a local Owner remains the break-glass path even when workforce
OIDC is enabled.

**`BOOTSTRAP_OWNER_EMAIL` replaces `/setup` with an emailed invitation**, for a
deployment that is reachable before an operator can sign in. While it is set and no
Owner exists, `/setup` and `POST /api/v1/identity/bootstrap` answer the same 409
`bootstrap_unavailable` a consumed bootstrap gets, and every start mails that
address an Owner invitation — once: a pending invitation is not re-sent before it
expires, and an expired one is re-issued on the next start. The invitation follows
the configured address, not a fixed one: changing `BOOTSTRAP_OWNER_EMAIL` while no
Owner exists revokes the invitation already issued to the previous address and
mails the new one on the next start, so a mistyped address does not keep the
installation's only live Owner token. An address some account already holds is
never invited — a warning is logged instead. A failed send revokes the invitation
and logs the failure without stopping startup; the next start retries. Whichever
account accepts the invitation becomes the installation's Owner and SystemAdmin,
exactly as `/setup` would create it.

The installation's first Owner holds `Owner` and `SystemAdmin`, and the bootstrap
marker is written, **however that account is created** — `/setup`'s anonymous form
and an accepted Owner invitation reach the same outcome.

Owners invite `User` or `Owner` accounts from `/settings`. Invitation tokens are
opaque and stored only as hashes. `INVITATION_LIFETIME` defaults to `168h` (seven
days) and is accepted from `24h` to `720h`; a value outside that range fails
startup.

Password recovery answers generically so it never discloses whether an address
exists, and password-policy detail is reported only after the token validates.

## Staff-managed users

A user is **Staff-managed** when identity marks them managed by Staff, with the
employee number that ties them to a person in the [Staff](/en/admin/staff/) register.
Staff's account provisioning may then enable, disable and update that user; it never
acts on a user who is not Staff-managed. The marking, the employee number and who
disabled a user are identity's own columns (`identity.users`): Staff reaches them only
through identity, never through its own tables.

`GET /api/v1/identity/owner/users` shows the state on each user: `pending` (always
sent: a user Staff created who has not chosen a credential yet, listed `disabled` and
not `active` until they do), and, only when set, `managedBy` (`staff`),
`employeeNumber` and `disabledBy` (`owner` or `staff`).

What an Owner may still do with a Staff-managed user:

- **Edit, reset the password or MFA, and enable** the user as any other — except that
  a **pending** user can neither be enabled nor given a password: both answer 409
  `account_pending`, since the account becomes usable only by accepting its invitation.
  Should a pending user hold a credential all the same, password, passkey and OIDC
  sign-in refuse them as they refuse a disabled account, and a session they already
  hold ends on its next request. No password is ever written to a pending user, by an
  Owner, a reset or the user: the write itself checks, so a user made pending while a
  password set waits still keeps none (409 `account_pending`; the user's own change
  answers 401 and ends no session). Password recovery sends a pending user no reset
  link, and answers as it does for any address.
- **Disable** the user. An Owner's disable is recorded as the Owner's
  (`disabledBy: owner`), also over a user Staff had disabled, and Staff never
  re-enables a user an Owner disabled. Enabling clears it. Overriding Staff's disable —
  disabling over it, or enabling a user Staff disabled — is also audited
  `user.disabled-by-changed`, with who had disabled the user before and after.
- **Promote** the user to Owner. Staff never manages an Owner, so the promotion stops
  Staff managing them in the same change, audited `user.staff-unmanaged` with the
  reason `promoted`. A pending user cannot be promoted (409 `account_pending`), and a
  pending user never counts as an active Owner, so disabling or demoting the last
  Owner who can sign in is refused `last_active_owner` whatever pending users hold.
- **Not delete** the user: the delete answers 409 `account_managed`. Stop Staff managing
  them first (below), then delete.

Users disabled before this version are recorded as disabled by an Owner, since only an
Owner could disable one.

A pending user's **invitation spell** begins when Staff creates them
(`identity.users.invitations_since`): the invitations Staff's provisioning delivers to
them since then count toward its three, and a fresh invitation (Staff's *Run now*) or a
new address before their first invitation was delivered starts another spell.

A pending user's **address follows the person's record in Staff only until the first
invitation naming the user has been delivered** (one whose delivery failed does not
count). From then on the address is the one the person was invited at: Staff's
provisioning no longer writes it, sends nothing to a new one, and reports the
difference (`accountEmailDiffers` in Staff) for an Owner, who changes the address on
the **Users** page — as for an active user.

### A pending user accepts their invitation

The invitation Staff's provisioning sends a pending user names that user
(`identity.invitations.user_id`). Accepting it completes the existing account instead
of creating one: under the owner lock, then the invitation's row lock, then the user's,
the user must still be the invitation's address, managed by Staff, pending, not
disabled (by an Owner or by Staff), neither an Owner nor a SystemAdmin, and hold no
password, passkey or OIDC link. The password must meet the policy; the user then has
it, a confirmed email, no pending mark and no lockout, keeps their display name (the one typed on the page is ignored) and the roles they
hold — an invitation naming a user grants no role and never makes the first Owner. The
audit records `invitation.accepted-completing-user`, and the user is signed in. Anything
else answers the same 400 `invitation_invalid` as an unknown or expired token, and
nothing is written.

The same conditions decide the rest of a named invitation's life. Validating its link
(`GET /api/v1/identity/invitations/validate`) answers `valid: false` once the user no
longer meets them, and names no role while they do, since the account keeps its own. A
resend keeps the user the invitation names, and is refused 409 `invitation_not_active`,
with nothing sent, once that user no longer meets them or is gone.

An Owner cannot invite a pending user's address by hand: the account exists, so the
invite answers 409 `account_exists`. A pending user's invitation is Staff's to send; an
Owner may resend one already sent.

### The audit's system actor

A change Staff's provisioning makes in identity is audited like an Owner's, in
`identity.authorization_audit_events`, but its actor is a system, not a user:
`actor_user_id` is empty, the `details` read
`{"action":"…","actor":"system:staff-accounts"}` (or `"system:staff-retention"` when the
retention worker erases the user), and there is no correlation id, since
no request made the change. Every other row's `details` are `{"action":"…"}` as before.

**After Staff erases a person.** Once Staff's retention worker has erased a former
employee's personnel administration (`erased_at`), it asks identity (`Erase`, actor
`system:staff-retention`, or the caller for a run by hand) to erase the disabled user
Staff managed for them: the user is deleted together with their sessions, credentials,
invitations, SCIM mapping, any unconsumed announcement (`identity.expected_accounts`) for
their employee number, and the delegations they granted (`created_by_user_id`), while
delegations granted to them stay with `delegate_user_id` cleared; the `actor_snapshot`
and `target_snapshot` of every row in `identity.authorization_audit_events` naming them
are pseudonymised in place (`displayName: "Erased user"`, `email` and `employeeNumber`
empty); and `user.staff-erased` is recorded without a target snapshot. A user HR linked
by hand (`managed = false`) is not Staff's and is left untouched.

### The authority mode

Staff's provisioning acts in one of two modes. **Local**: identity holds the
credentials, so it creates the users Staff asks for, enables them and invites them to
choose a password. **Federated**: an identity provider owns the accounts — workforce
OIDC or SCIM is on in the [single sign-on settings](/en/admin/sso-scim/#the-single-sign-on-card)
— so it only finds a user by
employee number, re-enables a user Staff disabled and disables; it never creates or
invites (see [SSO and SCIM operations](/en/admin/sso-scim/#staff-in-a-federated-installation)).

**Staff now decides per person.** Each person in Staff has an **account kind** —
`local`, `external` or `entra` — and every call Staff's provisioning makes carries it,
so the kind, not the installation's mode alone, decides what identity creates, gives
and invites ([below](#what-staffs-provisioning-does-in-identity)): a `local` person in
an installation whose single sign-on is on is still created and invited. The mode stays
for two things: a call that names no kind — from a Staff worker of the release before —
is judged by it (`local` from local, `external` from federated), and Staff seeds every
person's kind and its default from it once, when it first starts on this release.

The mode is derived from `identity.sso_settings` by every process — the API and the
workers alike — so none can disagree, and a worker needs no OIDC or SCIM settings of
its own. Turning SSO or SCIM on or off on the card changes the mode everywhere within
20 seconds, with no restart. The mode is also recorded, as the trail of its changes,
in `identity.system_settings.authority_mode` with `authority_mode_at`: by an Owner's
save on the card that changes it, in the save's own transaction, and at every API
start, in the transaction that holds the row for the import — the first after the
upgrade records the mode the
[imported settings](/en/admin/sso-scim/#before-the-card-the-environment-variables)
derive. A change is audited `authority-mode.changed` with the modes before and after,
no actor and no correlation id. A save or a start with the same mode changes
nothing.

The same row holds the **workspace's business time zone**
(`identity.system_settings.business_time_zone`, `Europe/Oslo` by default): the one
calendar every module judges a bookkeeping day in, read through the platform's
`BusinessCalendar` contract and set by an Owner with
`PUT /api/v1/identity/owner/workspace` or the **Workspace** card under
[Workspace administration](/en/user/workspace-administration/#workspace-settings). A
name the server cannot load, and a name the database reads differently from the
server (`CET`), are refused. A change is audited
`workspace.business_time_zone_changed` with the zone before and after, by the Owner
who made it. Before this setting Staff and Expenses each held a zone of their own;
an installation upgraded from there runs on `Europe/Oslo` until an Owner sets the
workspace's, and the migration log warns when either module's value was another.

Beside it, each user has a **personal time zone** (`identity.users.time_zone`): the
zone instants are shown to that user in, and a time they type is read in. It is
empty — "follow the workspace" — until the user picks one under **Personal settings**
([Getting started](/en/user/getting-started/#choose-your-time-zone)), or a client sends
`timeZone` to `PUT` or `PATCH /api/v1/identity/account/profile`. The name is held to the
same two checks as the workspace's, refused on `timeZone` with `400 invalid_request`
otherwise; `null` or a blank name empties it again, and a request that leaves
`timeZone` out keeps it. `GET /api/v1/identity/account` answers the stored choice
(`null` when the user follows the workspace), and `GET /api/v1/identity/session`
answers the zone in effect as `timeZone`, where it came from as `timeZoneSource`
(`personal` or `business`), and the workspace's as `businessTimeZone`. A personal zone
never moves a bookkeeping day; an empty one follows a later change of the workspace's
zone at once, since it is resolved when the session is read and not copied when the
user is created. It is a preference, so changing it is not audited, and no Owner or
directory sets it for the user: neither SCIM nor Staff's provisioning writes it.

### What Staff's provisioning does in identity

Staff reaches identity's users only through identity's provisioning, which runs each
change in a transaction of its own — under the owner lock, then the user's
invitations, then the user — audits it with its actor (the person who pressed a button
in Staff, or `system:staff-accounts`), and sends mail only once the change is
committed. It refuses anything with no valid actor, and acts by the **account kind
the call carries** — the person's in Staff — or, for a call that names none, by the
[authority mode](#the-authority-mode) the single sign-on settings derive, read in the
change's own transaction (`local` from local mode, `external` from federated). The
`external` kind is the federated mode's rules for one person; `entra` is the same
link-only path for a person whose account Staff has an external provider create and
[announces](#the-announced-account), with the employee roles given once.

| Step | `local` | `external` | `entra` | Audited |
| --- | --- | --- | --- | --- |
| Prepare | Finds the Staff-managed user with the employee number, else creates one: Staff-managed, pending, disabled by Staff, with the built-in `User` role, no credential and an unconfirmed address. An Owner's open invitation to that address is revoked `replaced` and named in the audit — but an open invitation to become an Owner keeps the address for its invitee. The answer says whether this call created the user (`Created`), so Staff never undoes a user it only found. | Finds the Staff-managed user with the number; creates nothing (`Not found` until an Owner adopts one) | Finds the Staff-managed user with the number — the one the announced account's arrival made; creates nothing (`Not found` until it has arrived) | `user.staff-prepared` |
| Activate | Enables a user Staff disabled — a prepared user among them — giving them the [employee roles](#the-employee-roles) on that call only, so a role an Owner removes later stays removed, and recording when (`provisioning_roles_at`); invites a pending user without a credential by name | Re-enables a user Staff disabled; gives no role and sends no invitation | Re-enables a user Staff disabled and, while `provisioning_roles_at` is empty, gives the employee roles and records it — once, enabled or not, never again; sends no invitation | `user.staff-activated` |
| Deactivate | Disables the user as Staff's (`disabledBy: staff`) — also one the directory already deactivated — ends their sessions and reset links, and revokes their open invitations `deactivated` | The same | The same | `user.staff-deactivated` |
| Update | Writes the display name, the language and the employee number; the address only while the user is pending and no invitation naming them has been delivered yet, which revokes their invitations `email_changed` and an Owner's open invitations to the new address `replaced` (named in the audit) | Writes the language and the employee number only | The same as `external` | `user.staff-updated` |
| Erase | Deletes the disabled Staff-managed user (with their sessions, credentials, invitations, SCIM mapping, any unconsumed announcement for the employee number and the delegations they granted, while delegations to them keep their row with `delegate_user_id` cleared) and pseudonymises the `actor_snapshot` and `target_snapshot` of the audit rows naming them (`displayName: "Erased user"`, `email` and `employeeNumber` empty) | The same | The same | `user.staff-erased` |
| Managed avatar (`SetManagedAvatar`) | Sets or clears the linked user's [managed avatar](#the-managed-avatar), HR's photo in front of the user's own — whether or not Staff manages the user | The same | The same | `user.avatar-managed`, `user.avatar-unmanaged` |
| Expect | — | — | Records or replaces the [announcement](#the-announced-account) for the employee number | `account.expected` |
| Unexpect | — | — | Withdraws an announcement nobody fulfilled | `account.unexpected` |

An activated pending user is enabled but still cannot sign in: password, passkey and
OIDC sign-in refuse them — OIDC's first sign-in by their address answers
`account_locked` and links nothing — until they accept their invitation. A user who has
accepted keeps the address identity holds; when Staff's record holds another, Staff
reports it for an Owner to change here.

Invitations follow the pending user's [invitation spell](#staff-managed-users): a
lapsed invitation is replaced at the next activation until three have been delivered;
then Staff reports it unanswered. An Owner's revoke of the invitation stands — Staff
does not send another — until someone runs the person's account in Staff by hand
(*Run now*), which starts a new spell. *Run now* never re-sends an invitation that can
still be accepted. No invitation is sent within ten minutes of the last one naming the
user — whether by *Run now*, after an address change or on the next scheduled run — so
pressing *Run now* again and again, or changing an address back and forth, sends at
most one invitation every ten minutes. A mail that cannot be sent revokes its
invitation `delivery_failed` and does not count; the next activation tries again.

Staff's provisioning never touches an Owner or a SystemAdmin, never re-enables a user
an Owner disabled and never deactivates the last active Owner. A leaver loses access
whatever the directory says: Staff disables them in identity even when the directory
already reports them inactive (SCIM never disables a user in identity, and its
deactivation counts only while SCIM is configured), so a directory that reactivates
them later, or SCIM turned off, does not let them back in. A Staff deactivation removes no role, so
a rehire keeps the roles an Owner gave the user earlier as well as the employee roles;
an Owner removes roles by hand when that is not wanted. A rehire re-enables what
Staff disabled; while the directory still reports the person inactive, it keeps them
out and Staff reports their account disabled by the directory. What it refuses:

| Refusal | Meaning | What to do |
| --- | --- | --- |
| Not managed | The user is not Staff-managed | Adopt them, or leave them to an Owner |
| Privileged | The user is an Owner or a SystemAdmin (refused for every step, an update included). Identity reports this when Staff reads the account, so Staff reports it without trying, also for a managed user since promoted to Owner | Handle the account by hand |
| Blocked by an Owner | An Owner disabled the user | Enable them here if Staff should manage them again |
| Account enabled | `Erase`: the user is still enabled | Disable the user first |
| Employee role missing | No employee role is named | Name the [employee roles](#the-employee-roles) |
| Employee role unsafe | A role in the set carries a permission that grants administration — possible only by a change outside identity's checks | Take the permission off the role, or the role out of the set |
| Address taken | Another user holds the person's address, or an Owner has invited someone to become an Owner at it and the invitation is still open | Give the person another address in Staff, or resolve the other account or the invitation |
| Employee number taken | A user Staff does not manage holds the number | Adopt that user, or correct the number in Staff |
| Not found | `external` or `entra`: no Staff-managed user holds the number yet | `external`: let the identity provider create the account, then adopt it; `entra`: the account arrives by SCIM or the person's first sign-in and is adopted by its announcement |
| Avatar invalid | `SetManagedAvatar`: the picture is not a PNG or a JPEG, is over 5 MiB or 4096 px a side, or its source is not `staff` | Staff's photos always pass; a refusal is a fault to report |
| Mode mismatch | Reported only by a worker still on the release before the Single sign-on card, during a rolling upgrade (refused for every step but deactivation) | Finish the upgrade |

### The announced account

For a person of the `entra` kind, Staff has the external provider create the account
and then **announces** it to identity (`Expect`), so the user that arrives — by the
provider's SCIM push, or at the person's first OIDC sign-in — is adopted for Staff on
arrival, managed, numbered and not pending, with no Owner in between. An announcement
is kept in `identity.expected_accounts`, one per employee number (a new one replaces
it): the employee number, the display name, the language, the issuer (identity's own
from the single sign-on settings — Staff leaves it empty), the provider's object id of
the account, its user principal name (stored normalised as addresses are) and, at
most, a user it replaces.

**The match, three keys in order.** A SCIM create of a User is matched first on the
[enterprise extension's](#scim) `employeeNumber`, by the number's key; then on
`userName` against the announced principal name; then on `externalId` against the
announced object id. An OIDC first sign-in is matched on the `oid` claim against the
object id, under the announced issuer — for a Google provider (`OIDC_PROVIDER=google`)
on the `sub` claim instead, whose ID token has no `oid` and whose `sub` is the account's
Directory user id, 21 digits, announced and matched exactly as they are (the audit's
`matchedBy` still says `oid`). The number comes first because the provider
writes it as the account's `employeeId`, which Entra's default SCIM mapping sends as
`employeeNumber`; the principal name second, since Entra sends `userName` from it by
default; and the object id last for SCIM, because Entra's default mapping sends the
**mail nickname**, not the object id, as `externalId` — it matches only when the Owner
maps `objectId` there — while OIDC always carries `oid`, which identity already
requires.

**What an arrival does.** Under the owner lock, in the arrival's own transaction:

- **A match** that nobody else's user holds the number for creates the user as SCIM or
  OIDC would, then marks them managed by Staff with the announced employee number, not
  pending (the credential is the provider's), in the announced language. A SCIM user
  takes the announced display name only when the resource carries no display name and
  no name part; an OIDC user is named by the claims, as before. The announcement is
  consumed, audited `account.adopted-from-provider` with `matchedBy`
  (`employeeNumber`, `userName`, `externalId` or `oid`) and the employee number — never
  an address — beside SCIM's own `scim.user.created`. An adopted OIDC user is then
  signed in by the linked account's rules, so a user Staff keeps disabled is
  `account_locked` until Staff enables them.
- **A match naming a user to replace** (`ReplaceUserID`: the person was `local` with a
  pending, credential-less user when HR changed their kind to `entra`) completes that
  user instead of inserting a second — as long as that user still holds the number and
  is still managed, unprivileged, pending and without a credential; otherwise the
  arrival is no adoption. The user is locked, their open invitations revoked
  `replaced`, `pending_since` and the invitation spell cleared, and the SCIM mapping or
  the OIDC link attached to them, their id, display name and disabled state kept;
  `account.adopted-from-provider` names `replacedUserId`. Their address becomes the
  arrival's: for SCIM the resource's **work email** (none is `InvalidEmail`, another
  user's `DuplicateEmail`, and a `userName` another mapping has is `uniqueness`); for
  OIDC the email claim when there is one, else the address is kept. For OIDC, the email
  claim colliding with that very user is the completion, not `oidc_email_conflict`;
  with anyone else it is refused as before.
- **No match** is what it was: a plain SCIM or OIDC user, whom an Owner adopts by hand
  if they are Staff's. The enterprise extension's `employeeNumber` is kept in the SCIM
  profile and **never** becomes the user's employee number: only Staff's provisioning
  and an Owner's adoption make that claim.

**What `Expect` refuses.** It reads no mode, and it judges the announcement first: an
employee number in Staff's alphabet, a display name of 1 to 200 characters, the
language `en`, `nb` or none, an issuer and an object id of at most 200 characters, a
principal name that is an address of at most 254 — and at least one of the object id
and the principal name, the keys an arrival can carry; anything else is an invalid
announcement. Then the user holding the number decides: an unmanaged user is
`ErrEmployeeNumberTaken`; a managed Owner or SystemAdmin `ErrAccountPrivileged`; a
managed user who is not pending has arrived already, or an Owner adopted them: nothing
is recorded and the call succeeds, so Staff's next `Prepare` finds them. A managed,
pending user without a credential is recorded only when the announcement names that
very user to replace. A user to replace named when nobody holds the number, or who is
not that pending, credential-less holder, is an invalid announcement. The same
announcement again changes nothing; any change replaces it whole, audited
`account.expected` with the number, the names of its keys and the user it replaces. An
announcement that records a user to replace revokes that user's open invitations
`replaced` in the same transaction — the person cannot accept a local invitation while
the provider's account is on its way — and the audit's after counts them
(`replacedInvitations`).
Staff records `ErrEmployeeNumberTaken` and `ErrAccountPrivileged` on the person's
provider link and retries an invalid announcement as a failure. `Unexpect` deletes an
announcement and is audited `account.unexpected` when one went; with none — never
announced, or fulfilled already, which consumed it — it succeeds and writes nothing.

**The roles, once.** An adopted user arrives enabled, so no `Activate` ever enables
them; `identity.users.provisioning_roles_at` records when Staff's `Activate` gave a
user the employee roles. For the `entra` kind the first `Activate` that finds it empty
gives them and sets it — once: an Owner's later removal of a role is not undone. The
`local` path sets it too when it gives them. Migration 00059 sets it, on the upgrade,
for every Staff-managed user who is not pending: the previous release's `Activate` or
an Owner's adoption gave them their roles already, so the once-only grant is spent for
them and a later `entra` activation gives nothing back over what an Owner has removed.
A pending user keeps it empty.

An announcement nobody fulfils stays until Staff withdraws it; after ninety days Staff
reports the person's account as not arrived (`accountNotArrived`). The Owner's manual
[adoption](#adopt-an-existing-user-for-staff) stays for the `external` kind and for any
user the provider made without an announcement. Migration
`00059_identity_expected_accounts.sql` adds the table and `provisioning_roles_at`
(filled for the managed users who are not pending, as above); its
Down drops both, and an unfulfilled announcement is made again after the provider's
next `Prepare`.

### Adopt an existing user for Staff

Adoption brings a user who already exists — a colleague with an account before Staff's
accounts were turned on — under Staff's management.

Preconditions: you are an Owner, signed in with MFA when `OWNERS_REQUIRE_MFA` is on;
the person exists in Staff's register with an employee number; the user is neither an
Owner nor a SystemAdmin.

1. Find the user's id in `GET /api/v1/identity/owner/users`.
2. Adopt them with the person's employee number:

   ```bash
   curl -X POST https://vantigo.example.com/api/v1/identity/owner/users/<id>/manage \
     -H 'Content-Type: application/json' \
     -d '{"module":"staff","employeeNumber":"1042"}'
   ```

3. Verify: the answer, and the user in the list, show `managedBy: staff` and the
   employee number. The audit records `user.staff-managed`.

An employee number is Staff's own alphabet: once trimmed, 1 to 16 characters, each a
letter `a`–`z` in either case, a digit or a hyphen — what the a-melding, a payroll file
and Entra's `employeeId` carry without escaping, and what Staff's register itself
holds. Numbers are compared by a key identity computes and stores beside the number
(`identity.users.employee_number_key`), the number upper-cased, so `a-17` and `A-17`
are one number and `E-1` and `E-01` are two. The database's collation plays no part.
Adopting a managed user again with another number
changes the number. A user SCIM
provisions may be adopted: in a federated installation the managed user is the
identity provider's.

What can go wrong:

| Answer | Meaning |
| --- | --- |
| 409 `account_privileged` | The user is an Owner or a SystemAdmin; Staff never manages them, and an Owner handles Owners by hand |
| 409 `employee_number_taken` | Another user already holds the number, however it is cased |
| 400 `invalid_request` | The module is not `staff`, or the number is blank, longer than 16 characters or holds anything but `a`–`z`, `A`–`Z`, digits and hyphens — a space inside it, an underscore, a letter such as `Å` or `ı`, a full-width digit, an invisible or control character — or the user is you |

### Stop Staff managing a user

`POST /api/v1/identity/owner/users/<id>/unmanage` clears the marking and the employee
number, audited `user.staff-unmanaged`. A user Staff does not manage is left as it is.
A pending user stays pending: finishing or deleting that user is then the Owner's.
The person Staff linked the user to **loses their My page** (Staff's Self view) until HR
links the user to them again by hand on the person's page in Staff, which makes it an
ordinary self-service link Staff never acts on.

### Connect an existing user to the provider

When single sign-on is turned on in an installation that already has users, an
address never links a provider sign-in to an existing account, so their first attempt is
refused `oidc_email_conflict`. An Owner **announces** that the user holds a directory
account; the user's next OIDC sign-in (matched on `oid` — Google's `sub` — under the configured issuer, else on the token's principal name, Entra's `preferred_username`, or the verified `email` claim for a provider without one, when the announcement names no other object id)
or SCIM push (matched on `userName` against the principal name, then `externalId`
against the object id) then links or maps to that user. How the arrival is matched is
described with [the announced link](/en/admin/sso-scim/#the-announced-link).

Preconditions: you are an Owner, signed in with MFA when `OWNERS_REQUIRE_MFA` is on;
the workforce OIDC provider is on; the user is not you, is not pending and has no link
under the configured issuer.

1. Find the user's id in `GET /api/v1/identity/owner/users`. The user's `ssoLink` says
   `state: none`.
2. Announce the link, with the user principal name, the object id, or both:

   ```bash
   curl -X POST https://vantigo.example.com/api/v1/identity/owner/users/<id>/sso-link \
     -H 'Content-Type: application/json' \
     -d '{"userPrincipalName":"kari@example.com","objectId":"3f2c1a40-8b1e-4c52-9d3a-6e7f5a1b2c3d"}'
   ```

3. Verify: the answer is the user, with `ssoLink` of `state: expected`, the keys and
   `expectedAt`. After the person has signed in, or the provider has pushed the
   account, it reads `state: linked`, and the audit records
   `account.linked-from-provider`.

The user principal name is stored normalised as addresses are (at most 254 characters);
the object id as SCIM's `externalId` is, a GUID in lower-case dashed form (at most 200
characters, no control character) — a Google Directory user id, 21 digits, is kept
exactly, and is what a Google sign-in's `sub` is compared with. A SCIM arrival replaces the user's address with the resource's work email and leaves
`email_confirmed` as it was; a user who was an Owner keeps their role. The same
announcement again changes nothing; any
change replaces it whole. A directory account is announced for at most one user. The
user's email address plays no part in the match, and the arrival's email claim is not
consulted. `ssoLink` is absent from the answers while OIDC is off.

What can go wrong, in the order the endpoint judges it:

| Answer | Meaning |
| --- | --- |
| 400 `invalid_request` | Neither key is given; the principal name is not an address or is longer than 254; the object id is longer than 200 or holds a control character; or the user is you (connect your own account by signing in) |
| 404 | No such user |
| 409 `sso_not_configured` | OIDC is off, so there is no issuer to announce under |
| 409 `account_pending` | The user is pending: their way in is the invitation, or the announced account that replaces them |
| 409 `account_linked` | The user already has a link under the configured issuer; disconnect them first |
| 409 `sso_link_taken` | The object id under the issuer, or the principal name, is announced for another user, named by Staff's [announced account](#the-announced-account), or named by another user's SCIM mapping (its `externalId` the object id, or its `userName` the principal name, ignoring case) |

A disabled user may be announced: the arrival signs them in by a linked account's
rules, `account_locked` until they are enabled. An Owner or a SystemAdmin may be
announced, and the local MFA rule stands. An announced link outranks an announced
account for the same arrival, and an arrival never fulfils both.

**With a directory to search.** While the configured provider's directory can be
searched — OIDC is on and an enabled module serves that provider's
`contracts.DirectorySearch`, `entra` or `google` — the Users screen picks the directory
account through `GET /api/v1/identity/owner/sso/directory/users` instead of having it
typed, and offers a review of every user who matches exactly one account through
`GET /api/v1/identity/owner/sso/directory/matches` (see
[the announced link](/en/admin/sso-scim/#the-announced-link) and, for Entra,
[connecting existing users](/en/reference/entra/#connecting-existing-users), and for
Google [the directory search](/en/reference/google/#the-directory-search)); each
chosen pair is announced through this same endpoint. Both are under
`policy:Owner+OwnerManagement`, at most 60 searches and 6 reviews a minute per client
address, 409 `no_directory` while there is no directory to search and 503
`provider_unreachable` when it could not be asked; `GET /owner/sso` names the directory
as `directory`, null while there is none. What the module needs of identity
for that — the users not yet connected, with the address and employee number they are
matched by, and who already holds a directory account's keys — identity answers through
the port `contracts.SSOConnections`, and only to an Owner under
`policy:Owner+OwnerManagement`, with a second factor when Owners must use one
(`OWNERS_REQUIRE_MFA`), as on every Owner endpoint: a request from anyone else gets
nothing, and while OIDC
is off there is nothing to connect under (`sso_not_configured`). The addresses are compared inside the provider's module and never answered, logged or
recorded. The review reads at most 1000 users not yet connected (identity is asked for one more, to tell
whether more wait), never proposes a guest account, and does not let a user's own SCIM
mapping of an account block its proposal.

**With Google as the provider.** The Google Workspace module serves the search while
`google` is the configured provider: the object id is the account's Directory user id,
the principal name its primary email, and a pick is announced with both. A Google
sign-in is matched on its `sub` against the object id; its verified email does not
fulfil a link announced with another object id, so should U1 (`sub` equals the Directory
id, not yet confirmed in a test organisation) turn out false, links must be announced
with the principal name alone. The module reads at most 10,000 accounts for the review;
past that the answer is truncated and it matches by address alone, as an address names
one account in a Google organisation and an employee number may not. The single sign-on
card is filled in from the module's connection — Google, the web client's ID and every
verified domain as the allowed domains; a user whose primary email is on a secondary
domain is covered in [SSO and SCIM](/en/admin/sso-scim/#google-workspace).

### Disconnect a user

`DELETE /api/v1/identity/owner/users/<id>/sso-link` withdraws the user's announced link
and removes every OIDC link of the user under the configured issuer, in one
transaction, and answers the user.

```bash
curl -X DELETE https://vantigo.example.com/api/v1/identity/owner/users/<id>/sso-link
```

Nothing to remove is `200` with the user unchanged. The user keeps their account; a
user left without a credential signs in again only after a password reset or a new
announcement. The SCIM mapping is **not** touched: it is the provider's record and ends
with the provider's delete. The refusals are `400` for your own account, `404` for no such user
and `409 sso_not_configured` while OIDC is off.

The audit, in `identity.authorization_audit_events`, records the four events of the
announced link, none with an address:

| Event | When | Detail |
| --- | --- | --- |
| `account.link-expected` | An announcement is recorded or changed | `keys`: the names of the keys given (`objectId`, `userPrincipalName`) |
| `account.link-unexpected` | The `DELETE` withdrew an announcement | — |
| `account.unlinked` | The `DELETE` removed OIDC links | `links`: how many |
| `account.linked-from-provider` | An arrival fulfilled the announcement | `matchedBy`: `oid`, `userName` or `externalId` |

Migration `00064_identity_expected_links.sql` adds `identity.expected_links`; its Down
drops the table, and an unfulfilled announcement is made again by an Owner.

### The employee roles

The built-in `User` role carries no permissions, so the users Staff provisions get the
**roles Staff may give**: custom roles an Owner names, typically one "Employee" role
with `staff:access`, `time:access` and `expenses:access`. Identity holds the set, and
only an Owner (with MFA when required) changes it, so `staff:manage` can never give an
account a role it chooses.

1. Create the role under the workspace's roles, if it does not exist.
2. Name the set, whole:

   ```bash
   curl -X PUT https://vantigo.example.com/api/v1/identity/owner/provisioning-roles \
     -H 'Content-Type: application/json' \
     -d '{"roleIds":["<role id>"]}'
   ```

3. Verify: `GET /api/v1/identity/owner/provisioning-roles` lists the roles by name, each
   with its permission keys. The audit records `provisioning-roles.replaced` with the
   set before and after.

The request replaces the set; an empty `roleIds` empties it. Deleting a role removes it
from the set. 400 `role_not_assignable` refuses, and nothing changes, for:

- a built-in, system or unknown role;
- a role carrying a permission that grants administration — `identity:manage` and any
  other permission that cannot be delegated, `staff:manage`, `staff:personal-data` or
  `staff:approve`. The message names the role and the key.

**Caution:** a role in the set is given to every user Staff provisions, and editing
that role's permissions later changes what all of them hold at once. Give the role only
what every employee needs, and review the set before widening one of its roles. An edit
that would give a role in the set one of the permissions above — by an Owner or by a
delegate stewarding the role, through `PUT /api/v1/identity/access/roles/{id}` or its
`/permissions` — is refused 403 `role_provisioning_protected`, and nothing changes;
take the role out of the set first; a caller with no authority over the role is
refused for that first (`role_edit_denied`). An edit of a role waits while the set is
being named with that role, and naming the set while one of its roles is being edited
waits for the edit and then judges the role as the edit left it — so a role widened
with one of those permissions meanwhile is refused `role_not_assignable`.

### Why an invitation was revoked

Every revoked invitation records why (`identity.invitations.revoked_reason`):

| Reason | Revoked by |
| --- | --- |
| `owner` | An Owner's revoke; also every invitation revoked before this version |
| `replaced` | A new invitation to the same address (an invite or a resend), an account created for the address, or a corrected `BOOTSTRAP_OWNER_EMAIL` |
| `delivery_failed` | The invitation's mail could not be sent |
| `email_changed` | An Owner changed a user's email to, or from, the invitation's address; or Staff's provisioning gave the pending user it named another address |
| `deactivated` | Staff's provisioning deactivated the user it named |

The Owner's invitation list (`GET /api/v1/identity/owner/invitations`, and the revoke
and resend answers) shows the reason as `revokedReason` on each revoked invitation, and
leaves it out on one that is not revoked.

### Who holds a permission

Identity answers other modules who holds a permission (for instance Staff, to know who
can decide an absence). A user holds it through a role assigned to them directly,
through a role mapped to an active access group they are a member of (forced in, or
present in the directory and not overridden out — the rule every permission check
applies), or by being an Owner, who holds every permission. An authorization
delegation lets its grantee manage roles; it grants no permission of its own. Only
active users count: a disabled user, a pending user who has not yet accepted their
invitation, and — while SCIM is configured — a user the directory deactivated, unless
an Owner, hold nothing. A lockout is temporary and does not change who holds a
permission. To make someone a holder, give them a role carrying the permission, or map
one to a group they belong to.

### The managed avatar

When HR sets a person's photo in [Staff](/en/reference/staff/#the-photo), Staff's
provisioning makes it the linked user's **managed avatar** (`SetManagedAvatar`): a second
picture, kept in `identity.managed_avatars` beside the user's own avatar
(`identity.profile_avatars`), never over it. The **effective avatar** is the managed one
while it stands, else the user's own. It is what `GET /api/v1/identity/account/avatar`,
an Owner's `GET /api/v1/identity/owner/users/{id}/avatar`, the user list's avatar and
the reads other modules make (`UserDirectory.Avatar`, and `AvatarInfo` — the stamp and
the time without the bytes) all answer. When HR removes the photo, Staff clears the
managed avatar and the user's own picture shows again, with nobody uploading it anew.

- **Who sets it.** Only Staff, through the contract — there is no endpoint for it — with
  the HR user who saved the photo, or `system:staff-accounts` when the accounts worker
  puts it right. It applies to any user a person's self-service link names, whether or
  not Staff manages the account. The source must be `staff`, and the image is judged as
  an upload is — a PNG or a JPEG whose bytes are what it declares, at most 5 MiB and
  4096 px a side — or the call is refused (*Avatar invalid*). The same picture again
  (the same stamp, type and bytes), or a clear with none standing, writes nothing and
  audits nothing.
- **Never set for an Owner or a SystemAdmin.** A set is refused *Privileged*: the people
  who run the installation keep their own picture, and Staff logs it and raises nothing.
  A clear is always allowed, so a user promoted after HR set a photo is freed of it — the
  accounts worker clears it at the person's next run.
- **The user's own avatar while it stands.** `POST`, `PUT` and `DELETE
  /api/v1/identity/account/avatar` answer **409** `avatar_managed`, *Your photo is kept by
  Staff and cannot be changed here.*, judged before an upload's body is read; the user's
  own avatar is left as it is. `GET /api/v1/identity/account`, and the profile writes'
  answers, carry **`avatarManagedBy`** — `staff` while the managed avatar stands, null
  otherwise — and `avatarUrl` points to the effective avatar. **Settings › Profile**
  then disables the photo controls with *Your photo is kept by Staff. Ask HR to change
  it.*
- **The stamp.** The contract's read answers which picture stands: `managed:<stamp>`,
  Staff's own stamp for its photo, or `own:<version>@<epoch>` for the user's own — the
  avatar's version and when it was stored, so an avatar removed and uploaded again never
  repeats a stamp. Staff compares it to know when to write the directory's photo.
- **The audit.** A set is `user.avatar-managed`, a clear `user.avatar-unmanaged`, with
  the actor and the target user; before and after record the source, the stamp, the
  content type and the size in bytes — never the bytes.
- **Gone with the user.** The managed avatar is deleted with the user
  (`ON DELETE CASCADE`), by an Owner's delete or Staff's erase.

Migration `00070_identity_managed_avatars.sql` adds `identity.managed_avatars` — one row
per user: the bytes, the type (`image/jpeg` or `image/png`, the CHECK `profile_avatars`
has), `source`, `source_stamp`, a `version` bumped on every write, and `updated_at`. Its
Down drops the table: every user's own avatar is their picture again, and once the
release is back Staff's accounts worker sets HR's photos anew at each person's next run.

## MFA

MFA is a six-digit TOTP authenticator plus one-use recovery codes, and passkeys
(WebAuthn) are a first-class second factor: a sign-in that verified a TOTP code, a
recovery code **or** a passkey is recorded as MFA-verified for that session.

`OWNERS_REQUIRE_MFA` requires MFA for the Owner and SystemAdmin policies. It
defaults **on outside development and off in development**. Outside development the
process refuses to start unless it is on or `OWNERS_ALLOW_INSECURE_NO_MFA=1`
deliberately accepts running without it — configuration reports:

```text
OWNERS_REQUIRE_MFA: must not be 0 outside development unless OWNERS_ALLOW_INSECURE_NO_MFA=1
(accepts that a compromised Owner or SystemAdmin password alone reaches every identity
and tenant control-plane endpoint)
```

The opt-out exists for demo deployments; set it deliberately, not by default. It takes
both keys: `OWNERS_REQUIRE_MFA=0` turns the requirement off, and
`OWNERS_ALLOW_INSECURE_NO_MFA=1` lets the process start with it off. The acknowledgement
alone changes nothing — the requirement stays on, and an administrator without an
enrolled authenticator is refused by every module and control-plane endpoint.
`MFA_ISSUER` (default `Vantigo`) is the label authenticator apps show.

MFA enrollment and status stay reachable to a session that has not enrolled yet, so
turning the requirement on never locks out the account that must enable it. Such a
session carries `mfaEnrollmentRequired: true` (GET `/session`, the sign-in and
invitation responses, GET `/account/mfa`) whenever the account holds Owner or
SystemAdmin, the requirement is on, and no authenticator is enrolled. The frontend
holds that session at `/settings/security`: every other signed-in page redirects
there, the page explains what to do, and enabling the authenticator marks the
session MFA-verified so access returns without a new sign-in.
Recovery codes are shown once. An MFA-authenticated Owner can reset another Owner's
MFA, which ends that account's sessions and requires re-enrollment.

## Session lifetime and revocation

Four bounds are enforced on every request. A privileged bound may not exceed its
standard counterpart, or startup fails.

| Key | Default | Meaning |
| --- | --- | --- |
| `SESSION_IDLE_TIMEOUT` | `8h` | Idle window for a standard session |
| `SESSION_PRIVILEGED_IDLE_TIMEOUT` | `2h` | Idle window for an Owner or SystemAdmin session |
| `SESSION_ABSOLUTE_LIFETIME` | `24h` | Hard cap on a standard session, from sign-in |
| `SESSION_PRIVILEGED_ABSOLUTE_LIFETIME` | `8h` | Hard cap on an Owner or SystemAdmin session |

The idle window slides, but the write is throttled: `last_seen_at` is rewritten only
once it is older than `min(idle/4, 5 minutes)`, not on every request. Presenting
credentials again is the only thing that starts a new absolute lifetime. The web app's error
reports ([Browser errors](/en/admin/installation/#browser-errors)) read the session to name the
person, but never slide the window: a page that reports errors by itself does not keep anyone
signed in.

**Revocation takes effect on the very next request.** Every request resolves the
session cookie to a row in `identity.sessions` and evaluates the operation's access
rule against that row and the user's current roles — there is no cached revocation
state and no security-stamp convergence window, so a revocation, a disable or a
role change applies immediately across every replica.

- `POST /api/v1/identity/account/sessions/revoke` signs the calling account out
  everywhere, including the browser that made the request.
- `POST /api/v1/identity/system/users/{userId}/sessions/revoke` does the same for
  any account and requires SystemAdmin.

Each sign-in also purges that user's dead sessions (revoked, or past the standard
absolute lifetime), so the table stays bounded by sessions that could still be valid.

The same holds for a read made on a user's behalf with no session behind it — today a
person's calendar address, which a phone reads with a token instead of a cookie.
Identity answers it through `UserHolds`, whose person checks are one query,
`UserMayAct`, applying the session query's own: not disabled, not pending, and while SCIM
is configured not deactivated by the directory unless an Owner — and not locked out, as
every permission check requires. The two queries are kept in step, so a disable, a
lockout, a deactivation in the directory or a role change stops such a read at its very
next request, as it stops a session ([Calendar → the feed](/en/admin/calendar/#the-feed-on-the-public-host)).

**An open live connection does not keep a session alive.** A signed-in tab holds a
WebSocket for [live updates](/en/admin/installation/#live-updates-and-your-proxy). Every
60 seconds the server re-checks the connection's session with a read that, unlike a request,
does not slide the idle window, so a tab left alone is signed out on schedule. A session
that was revoked, has expired or has idled out closes the connection with code `4401`, and
the browser then stops reconnecting; the person sees the sign-in page at their next action
like any other expired session.

## Assistant grants

The Assistant acts for a person through the same API the interface uses, and it does so
under an **assistant grant**: a record identity keeps for as long as one message is being
answered. A grant is not a credential and there is nothing to configure.

- **What it is.** When a person sends the Assistant a message, identity issues a grant bound
  to *that person's current session*, the conversation and the run, in
  `identity.assistant_grants`. It has no secret. Its id is carried only on the context of the
  Assistant's own in-process request, never in a header, a cookie or a query string, so a
  request that arrives over the network cannot present one: it is simply unauthenticated.
- **Whose it is.** While a grant is current, the Assistant is the person, exactly: the same
  user, the same session, the same roles and the same second-factor state. Every access rule
  is evaluated for that session as it would be for the person's own browser, and the handlers'
  own row-level rules apply as well, so the Assistant can do nothing the person could not do in
  the interface. Modules record the person as the actor of what it does, and the request carries
  that it came through the Assistant (`Principal.Via`).
- **What it is never.** A grant is refused an Owner-tier operation (`Owner`,
  `OwnerManagement`, `AuthorizationManagement`, `SystemAdmin`) and a SCIM operation,
  whatever the person holds, so an Owner's own settings stay out of the Assistant's reach.
  Operations that need a sensitive permission, handle files or would pass a secret through a
  model are not offered to the Assistant at all.
- **How it ends.** At the first of: its lifetime (the Assistant asks for minutes; no grant may
  live longer than an hour), its revocation, the end of its session — **signing out, the
  session's idle or absolute limit, a revocation of the person's sessions** — and the person
  being disabled, deactivated by the directory or locked out. The Assistant stops at its next
  step: the request it was about to make answers `401`, or `403` for a locked-out person.
  Grants that ended more than a day ago are deleted when the person's next is issued, and a
  deleted session or user takes its grants with it.

An installation without the Assistant never has a row in `identity.assistant_grants`.

## Agent users and agent grants

A **virtual employee** is an AI agent that works through the same API a person uses. Its
account in identity is a user of kind `agent` (`identity.users.kind`, `person` by default,
checked in the database); the agents module makes and changes it through identity's
`AgentAccounts` slot and nothing else does. There is nothing to configure.

- **Its address.** `agent-<id>@agents.invalid`. The `.invalid` domain is reserved by RFC 2606
  and never routes. The address is not shown, and a notice sent to an agent through the user
  directory is dropped without an error.
- **What an agent never does.** It has no password, no authenticator and no session. Identity
  refuses it, and the database refuses it again: sign-in (the sign-in answers
  `invalid_credentials`, as for an unknown address), a password reset (no mail is sent, and a
  reset token for it is invalid), an invitation, a link to an identity provider and a SCIM
  mapping. SCIM's lists never include an agent, and SCIM can never change one. A SCIM or OIDC
  sign-in that arrives with an agent's address finds the address taken and links nothing.
- **What an agent may never hold.** The **Owner** and **SystemAdmin** roles, a delegation, and
  the stewardship of a role. The Owner role passes every permission check, so an agent holding
  it would walk past every other limit. Any other role is given in
  [Roles & access](/en/user/workspace-administration/#manage-roles-and-access) as for a person.
- **Not editable as a person.** The Owner's user operations (edit, set a password, disable,
  enable, delete, link to single sign-on) answer `404` for an agent. An agent is changed in
  the agents module, and deleting an agent disables its user: the user is never deleted, so
  every audit reference to it stays true.
- **Listed apart.** `GET /api/v1/identity/owner/users` and `GET /api/v1/identity/access/users`
  list the people first and the agents after them, each user with `kind`.
  `GET /api/v1/identity/owner/user-counts` answers `{people, agents}`, disabled users
  included. Nothing enforces a limit: agents are counted, not charged. The user directory other
  modules read leaves agents out of `SearchUsers` and `PermissionHolders` unless the caller
  asks for them, so a customer's owner, a project's members, a rate card or a staff picker never
  offers an agent by accident. Only Communications' assignee select asks.

An agent acts under an **agent grant**, a record identity keeps for one run of one agent
(`identity.agent_grants`). Like an assistant grant it is not a credential:

- **What it is.** The agents module asks identity for a grant naming the agent, the run, the
  customer the run is scoped to and, for a reviewer's approval, the reviewer. Unlike an
  assistant grant it is bound to no session: an agent has none. Its id is carried only on the
  context of the in-process request, never in a header, a cookie or a query string.
- **Whose it is.** While a grant is current, the caller is the agent's own user, with the roles
  the agent holds, no session and no second factor. Every access rule is evaluated for that
  user as for a person, and the request carries that it came through an agent and which
  agent, run, customer and reviewer (`Principal.Via`).
- **What it is never.** It is admitted by a permission its roles hold and by nothing less. It
  is refused (`403`) every Owner-tier policy (`Owner`, `OwnerManagement`,
  `AuthorizationManagement`, `SystemAdmin`), SCIM, every `session` rule and every rule that
  is a policy alone (`ActiveAccount`, `Business`), which are a person's self-service
  endpoints: profile, email, avatar, passkeys and authenticator. An agent that somehow held
  Owner or SystemAdmin is refused too.
- **How it ends.** At the first of: ten minutes, which is twice a run's ceiling and is never
  renewed (a reviewer's approval gets a new grant), its revocation, and the agent being
  disabled. The agent stops at its next step: the request answers `401`, or `403` for a
  disabled agent. Grants that ended more than a day ago are deleted when the agent's next is
  issued. Ending a grant that is unknown or has ended already is not an error.

- **A reviewer's approval.** When a reviewer approves what an agent proposed, the agents module issues
  a grant that names the reviewer, and first asks identity whether the reviewer meets the access rule
  of the operation the item would call, through `UserSatisfies`: a permission rule is `UserHolds`; a
  policy rule is decided for the reviewer's roles as they stand, with no second factor assumed
  (`ActiveAccount` and `Business` are met by anyone who may act; `Owner`, `OwnerManagement` and
  `SystemAdmin` need their role; `AuthorizationManagement` the Owner role or a delegation). A reviewer
  therefore cannot get the agent to do what the reviewer may not. A user who may not act (disabled,
  locked out, pending, or deactivated by the directory) satisfies nothing, and a SCIM rule is no
  person's.

An installation without virtual employees never has a user of kind `agent` or a row in
`identity.agent_grants`.

## Integration users

An **integration** is the account of an external application that calls Vantigo's API. Its
account in identity is a user of kind `integration`, beside `person` and `agent`. It holds
roles as a person does, and it acts only with an API key on the request, never through a
session.

- **What an integration never has.** A password, an authenticator, a session, a passkey, an
  invitation, a link to an identity provider, a SCIM mapping, a delegation or the
  stewardship of a role, and never the **Owner** or **SystemAdmin** role. Identity refuses
  each, and the database refuses them again: the agents' guards cover every user who is not
  a person (`00194_identity_integration_kind`). It cannot be a shared station's operator.
- **Its roles have one writer.** An integration's roles are changed only by an Owner on its
  own page under **API access**, never in Roles & access or an access group, and only custom
  roles are accepted (`400 invalid_roles` for a built-in one). The database refuses a role
  written any other way. A delegated administrator who stewards a role an integration holds
  cannot edit that role (`403 role_edit_denied`): adding a permission to it would widen every
  key of the integration, which only an Owner may do.
- **Not a person anywhere.** The Owner's user operations and Roles & access answer `404`
  for an integration, and neither lists one. The user directory other modules read never
  offers one in a search or a permission holders' list, and connecting users to the
  workforce provider never proposes one. A lookup by id does answer it, with kind
  `integration`, so a record it made can name it, with an **API** badge on its avatar. It
  cannot be mentioned in a note, notified by an agent or offered as a conversation's
  assignee.
- **What a key may call.** Only operations behind a permission or `anonymous` rule, and
  never one the contract marks `x-vantigo-api: never`: identity's, Entra's, Google's,
  Meta's, the Assistant's and the agents' operations, browser flows, provider webhooks,
  public pages and operations whose later work runs as the person who started it. No key
  holds an `identity:` or `agents:` permission, or one that cannot be delegated, whatever
  the integration's roles say.

- **Not an owner, an assignee or a member.** A module that stores a person picked by id
  refuses an integration there as it refuses an unknown user: a customer's owner, a
  follow-up's or a task's assignee, a conversation's assignee, an appointment's attendee, a
  project role, a person's rate,
  an expense's or a claim's owner, a staff link, a purchase order's buyer, a manufacturing
  order's responsible, a time log's person, an article's member, an Assistant switch and a
  quote's or an order's salesperson. A quote or an order a key creates without naming a
  salesperson has none.
- **Not the subject of its own records.** Where a record is by default the caller's, a key
  never makes its integration the subject. An expense or a travel claim a key records must
  name the person in `userId`; a project a key creates has no manager; and logging time,
  changing a time entry and submitting a week are never available to a key, since nothing in
  them names another person. Each module's reference says what it answers.

Integrations and their API keys are made under **Workspace admin › API access**
([API access](/en/admin/api-access/)). A key reaches the MCP endpoint, `/api/mcp`, only when
an Owner has turned its integration's **MCP access** on, and through it only what it may call
over REST: the reads, and the writes too under **Read and write**
([API access › MCP](/en/admin/api-access/#mcp)).

### How a key is read

A request whose one `Authorization` header is `Bearer vtg_…` (the scheme in any case) is
judged as that key's alone: a session cookie it also carries is not read, and a refused key
never clears the cookie, so a bad key never signs a person out. A `Bearer` token without the
`vtg_` prefix is not a key, and the request is judged as it would be without it. A request with
several `Authorization` headers is refused `401 unauthenticated` on every rule but SCIM's. A key
in a query string or a cookie is never read.

The key is checked by its checksum first, so a mistyped one is refused without a database
read. Then one indexed read finds it with its integration; nothing is cached, so a revoked key,
a disabled integration or a changed role takes effect on the next request on every replica.
`last_used_at` and `last_used_ip` are written at most once a minute per key, outside the
request's transaction, and not for a request from outside the key's networks.

Before the operation's rule, two marks are checked: an operation marked
`x-vantigo-api: never` answers `403 api_not_available`, and a read-only key on an operation not
marked a read answers `403 api_key_read_only`. Then the rule decides:

| Rule | A valid key |
| --- | --- |
| `permission:…` | Evaluated as the integration's user. Every permission named must be held through its roles, not be one no key ever holds (every `identity:` and `agents:` permission, and every one that cannot be delegated), and, when the key is narrowed, be in its narrowing |
| `anonymous` | Admitted, with the integration as the principal, so a handler may attribute to it |
| `session` | `403 forbidden`: an account's self-service is a person's, the operations open to agents included |
| `policy:…` | `403 forbidden`: a key never manages users, roles, SSO, the workspace or keys |
| `scim` | Not a key request: the SCIM bearer is read as before, and a `vtg_` token fails it with `401` |

The principal of a key request is the integration's user, with its roles, no session, MFA not
verified and `Via` of kind `api_key` naming the key. The rule that holds Owners to MFA does not
apply, because an integration is never an Owner.

### What a refused key is answered

Every refusal is written in the API's usual JSON error body, `{"error": {"code", "message"}}`.

| Status | Code | When |
| --- | --- | --- |
| `401` | `unauthenticated` | A malformed, unknown or revoked key; a disabled or archived integration; a request from outside the key's networks; several `Authorization` headers |
| `401` | `api_key_expired` | The key matched but has expired |
| `403` | `forbidden` | A session or policy rule, or a permission the key does not reach |
| `403` | `api_not_available` | The operation is `x-vantigo-api: never` |
| `403` | `api_key_read_only` | A read-only key on an operation that is not a read |
| `409` | `api_key_already_rolled` | Rolling a key that has been rolled already |
| `409` | `api_key_revoked` | Rolling a key that is revoked or has expired |
| `429` | `rate_limited` | The integration's `rate_limit_per_minute` is spent for this minute, across its keys (`api`, below), with `Retry-After` |

A key's `401` carries `WWW-Authenticate: Bearer realm="vantigo"`. Making and rolling keys is
also held to `UserManagement` (below).

### The rate limit of a key request

Once `Check` has admitted a key, the router counts the request under the policy `api`, keyed by
the integration, with the integration's `rate_limit_per_minute` (60 to 6,000, default 600) as
the limit and a one-minute window. Every key of the integration shares the count. A refused key
is not counted, and the per-operation limits below, keyed by address, are still applied before
`Check`. Every admitted key response carries `RateLimit-Limit`, `RateLimit-Remaining` and
`RateLimit-Reset` (seconds); one over the limit is `429 rate_limited` with `Retry-After`, in the
body every rate limit writes.

The count lives in `platform.rate_limit` as the others do, but a key request does not wait on
it: the window's first request records a hit there, and each replica counts the rest in process
and a flusher adds them to the shared row every second, whether or not more requests arrive,
reading back what the others added, and once more when the limiter is closed at shutdown. A
flush adds only to the row of the window its hits were counted in: hits of a window the row has
since left are dropped. Each replica is therefore at most about a second of its own traffic
behind, and replicas may together let through up to a second's worth more than the limit. A
replica that stops without shutting down loses at most a second of its count.

### The request log

What a key did is recorded in `identity.api_requests`: every request a key made that identity
could attribute, admitted or refused — the time, the key, the integration, the method, the
`operationId`, the status, for a refusal the reason (`expired`, `revoked`, `disabled`,
`archived`, `network`, `read_only`, `never`, `forbidden` or `rate_limited`) and for an answer
replayed for an `Idempotency-Key` the reason `idempotent_replay`, the duration, the client
address and the trace id. A request whose key matched no key is not recorded. A body, a
query string and a path parameter's value are never recorded, since they can carry personal
data; the trace id finds the request in the server's traces and log lines. This is where to
look for what a key did, and why it was refused: a revoked key, a disabled or archived
integration and a request from outside the key's networks are all told only `401
unauthenticated`. Owners read it on the integration's **Requests** tab
([API access](/en/admin/api-access/#the-request-log)).

A creating `POST` sent with an `Idempotency-Key` is claimed in `identity.idempotency_keys`
before it runs, by the integration (or the person, with the way they came in), the operation
and the key, with the request as an HMAC of its digest under a key derived from `APP_SECRET`;
its answer — status, headers and body as one value — is sealed with another derived key, bound to
the row, and replayed to every retry for 24 hours. The router reaches the table through identity's
`Access`, as it reaches the request log; the `identity.api-keys` worker deletes expired rows every
cycle under a lease of its own, whatever `IDEMPOTENCY_ENABLED` says
([API access › Retrying safely](/en/admin/api-access/#retrying-safely)). A customer's
anonymisation raises a watermark in `identity.idempotency_erasure`: an answer kept before it is
never replayed. With `IDEMPOTENCY_ENABLED` off nothing is claimed, and an answer to a request that
sent a key to one of those operations carries `Idempotency-Key-Ignored: true`.

The router hands each answered request to identity's recorder, which queues it and never
waits. A writer in the API process writes the queue every 2 seconds or 500 rows, on a pooled
connection of its own, and once more at shutdown; a crash may lose the last two seconds. When
the queue is full, because the database is slow or away, rows are dropped and counted in the
`vantigo.identity.api_requests.dropped` metric (attribute `reason`: `queue_full` or
`write_failed`). The log is an operational record; the audit trail below is the record of
changes.

The table is partitioned by UTC day on `at`, with a DEFAULT partition, so a write never fails
for want of a partition. The `identity.api-keys` worker makes today's and the next 6 days'
partitions, moves rows that landed in DEFAULT into a partition of their day, and drops what is
older than the 30 days kept, today included ([Configuration](/en/admin/configuration/#workers)).
Each day is made in a transaction of its own that waits at most 5 seconds (`lock_timeout`) for
the table's lock; a day that cannot get it is logged and made on the next cycle, and the
notices go out regardless. Making and dropping a day's partition is DDL, which the runtime role
the server connects as may not run: the worker calls two functions that run as the schema's
owner, and the runtime role needs `EXECUTE` on them ([Database
roles](/en/admin/installation/#database-roles)). The table has no foreign key
to `api_keys`: a key's row is deleted 90 days after it expired, and its log rows age out on
their own.

### Connected apps

While `OAUTH_ENABLED` is on, the default, an integration can also be reached through a
**connection**: an MCP client or app an Owner approved by signing in, which
presents an OAuth access token, `Authorization: Bearer vta_…`, instead of a key
([OAuth connections](/en/reference/oauth/)). The token is judged as a key is — never with a
session cookie beside it, through the same roles, marks and rate limit — with the connection's
state where the key's would be read: its revocation and expiry, and whether it was approved for
Read only (`403 insufficient_scope`). A connection has no narrowing and no networks.

A connection also depends on the person who approved it. Every request checks that they are a
person, not disabled, not pending, an **Owner** now, and, while SCIM is on, not deactivated by
the directory — with no Owner exemption, and with a password lockout ignored, so nobody can end
an Owner's connections by failing their password. Disabling or deleting that person, or taking
their Owner role away under **Users**, revokes their connections in the same transaction
(`authorizer_removed`); a change that reaches them another way, such as a group mapping, leaves
the connection refused at once and listed as inactive until an Owner revokes it.

An Owner approves a connection on the consent page, `/oauth/authorize`, which the client sends
the browser to ([API access › Connecting by signing in](/en/admin/api-access/#connecting-by-signing-in)).
The session cookie is `SameSite=Strict`, so it does not arrive with that navigation, but the
page's own requests are same-origin and carry it. Without a session the page keeps its address
in the tab's `sessionStorage` (`oauth.return`) and goes to sign-in; after any sign-in —
password, two-factor or passkey, or OIDC — the application goes back to it at the first page
it loads. Only that page's address, younger than ten minutes, is followed, and no URL carries a
return-to, so the return cannot send anyone elsewhere. An Owner held at MFA enrolment, whether
by the sign-in or by the consent page, is sent to **Settings → Security** instead; the entry
waits there, its ten minutes started again while the page holds them, and once the
authenticator is on, **Continue to the app's request** below the recovery codes takes it and
loads the consent page. Nothing navigates away from the codes on its own.

### What is audited for integrations

`integration.created`, `integration.updated`, `integration.roles_changed`,
`integration.disabled`, `integration.enabled`, `integration.archived`, `api_key.created`,
`api_key.rolled` and `api_key.revoked`, each on the change's own transaction with the acting
Owner and whether they used MFA, and `api_key.expired`, written once per key by the
`identity.api-keys` worker as `system:api-keys`. The before and after carry names, roles, the
narrowing, read-only, the networks and the expiry, never a key's hash or secret; the target is
the integration's user. A key's secret is never logged, never in an error, never in a trace and
never in the audit trail: it appears only in the answer that creates or rolls it, which is sent
with `Cache-Control: no-store`. A connection is audited `connection.authorized` when its client
exchanges its code and `connection.revoked` with its reason when it ends; no token, code or
verifier is ever recorded.

## Rate limits

Authentication endpoints are rate limited by a fixed-window limiter whose counters
live in PostgreSQL (`platform.rate_limit`), so a limit holds **across replicas and
restarts** rather than per process. The limit is applied before the access check, except `api`, which counts an admitted key.

| Policy | Limit | Applies to |
| --- | --- | --- |
| `Login` | 100 / minute | `POST /login` |
| `login-attempts` | 10 / minute | Failed passwords for one email from one address, keyed `EMAIL\|ip`; answers without `Retry-After` |
| `Bootstrap` | 20 / minute | `POST /bootstrap` |
| `Mfa` | 20 / 5 minutes | The 2FA step, MFA management and passkey registration |
| `PasskeyLogin` | 30 / 5 minutes | Passkey sign-in |
| `PasswordRecovery` | 10 / 15 minutes | Recovery request, reset and account password change |
| `Invitations` | 30 / minute | Owner invitation management |
| `InvitationAcceptance` | 20 / minute | Invitation validate and accept |
| `UserManagement` | 30 / minute | Owner user management, adoption for Staff, the employee roles, and making or rolling an API key |
| `OAuthConsent` | 20 / minute | Previewing and approving OAuth authorization requests, per person, counted by the operations themselves; each may fetch a client's metadata document |
| `OAuthToken` | 120 / minute | The OAuth token endpoint, `POST /api/oauth/token`, per address |
| `api` | The integration's `rate_limit_per_minute` / minute | Every request an API key is admitted for, keyed by its integration, after the access check ([above](#the-rate-limit-of-a-key-request)) |
| `OwnerAvatarRead` | 300 / minute | Owner avatar reads |
| `StationPairing` | 10 / 15 minutes | Pairing a station with a code |
| `StationPairingGlobal` | 60 / hour | Pairing attempts across the installation, whatever their addresses |
| `StationOperatorSignIn` | 120 / minute | Operator sign-ins from one address, before any work (a site's tablets may share an address) |
| `station-operator-attempts` | 30 / 5 minutes | Operator sign-ins one station verifies, failed or not, keyed by the station; taken before the PIN is checked; answers without `Retry-After` |
| `station-operator-sign-in` | 10 failures / 5 minutes | Failed operator sign-ins at one station, keyed by the station; answers without `Retry-After` |
| `BadgeEnrolment` | 60 / 15 minutes | Enrolling badges |

Every policy except `login-attempts`, `StationPairingGlobal`, `station-operator-attempts`,
`station-operator-sign-in` and `api` keys on the client address, which is why
`TRUSTED_PROXY_HOPS` and `TRUSTED_PROXY_CIDRS` matter behind a proxy: get them
wrong and every request shares one bucket, or a client picks its own.

## Brands

Identity stores the workspace's brands: the tables `identity.brands`, `identity.brand_logos` and
`identity.brand_rules` (with the revision of the rule list), a person's own choice as
`identity.users.preferred_brand_id`, and the permission `identity:brands` ("Manage brands", in the
Administration category, **delegable**; an Owner holds it implicitly and no API key ever does).
It lets a person create and edit the brand, upload its logos, publish it and preview it; it does
not gate reading one's own brand, which every signed-in person can do. How a brand is edited and
what is checked, and the rules that assign brands to people, is in [Branding](/en/admin/branding/).

The sign-in page can show the brand of an e-mail domain before anyone is signed in: the browser
sends the domain (never the address) to `GET /api/v1/identity/brand/public?domain=`, which answers
the brand an admin attached to it with an e-mail domain rule, else the default brand, whether or
not any account exists on the domain. What that reveals, and its logs and limits, are in
[Sign-in by e-mail domain](/en/admin/branding/#sign-in-by-e-mail-domain). The same domain table is
what single sign-on discovery by e-mail domain would use later; nothing routes sign-in by it yet.

A person's brand is the first of: their own choice, while it is one of the brands of the rules
that match them; the brand of the first matching rule, in the list's order (an e-mail domain
equal to the domain of their address, membership of an active access group counted as role mapping
counts it, or an employment in force today under a Staff legal entity); the default brand. A
choice is a preference like the colour scheme and survives a change of profile; deleting or
archiving the brand clears it. Removing a user removes the row and the choice with it.

| Operation | Access |
| --- | --- |
| `GET /api/v1/identity/brand` (the signed-in person's brand with the brands they may choose among, `?preview={brandId}` for a draft), `PUT /api/v1/identity/account/brand` (their own choice, `409 brand_not_candidate`) | a session; a preview needs `identity:brands` |
| `GET /api/v1/identity/brand/public`, `GET /api/v1/identity/brand.css`, `GET /api/v1/identity/brand-assets/{sha256}.{png\|jpg}` | anonymous (`brand.css` reads the session cookie when there is one); rate limited per address |
| `GET`/`POST /brands`, `GET`/`PUT`/`DELETE /brands/{id}`, `POST /brands/{id}/publish`, `/discard-draft`, `/duplicate`, `/archive`, `/restore`, `/make-default`, `PUT`/`DELETE`/`GET /brands/{id}/logos/{slot}` | `identity:brands` |
| `GET`/`PUT /brand-rules` (the whole ordered list, `If-Match`), `GET /brand-rule-targets`, `GET /brands/resolution?userId=` or `?email=` | `identity:brands`; the lookup adds a person's groups and legal entities only for a caller who also holds `staff:view` while Staff is enabled |

Every write is audited in the transaction that makes it, as `brand.created`, `brand.updated`,
`brand.published`, `brand.draft_discarded`, `brand.archived`, `brand.restored`, `brand.deleted`, `brand.default_changed`,
`brand.logo_set`, `brand.logo_removed` and `brand_rules.changed` (the list before and after), with
names, versions and revisions and never the bytes of a logo. A person's own choice is not audited. What the brand endpoints send is cached carefully: an answer to a signed-in person (`brand`, and `brand.css` with a session cookie) is `private, no-store`, so a shared cache or a CDN that ignores `Vary` never keeps one person's brand; the anonymous `brand.css` and `brand/public` are public for 60 seconds (`brand/public?domain=`, 300 seconds, 30 requests a minute per address), and a published logo is immutable and answers a repeated request that carries its `ETag` with `304` without a read from the object store.
Counters `vantigo.identity.brand.css_requests`, `.public_lookups`, `.publishes`, `.imports`,
`.rule_changes`, `.choices` and `.entity_reads` are exported with the other metrics.

The live topics `identity.brand` (every signed-in person) and `identity.brand:{userId}` (that
person only) tell open sessions to ask for their brand again; their events carry no data. What
Staff answers about a person's legal entities is kept in memory for 30 seconds per process.

## Shop-floor stations

A **station** is a shared tablet on the shop floor (Manufacturing's, phase 2). It is a
registered **device**, never a person: with its cookie alone it can do nothing but list
who may switch in, switch operators in and out, and listen for live updates on its own
work centers. Every module request it makes is an **operator's** — a person who switched
in at the station with a PIN or a badge — and reaches only Manufacturing's shop floor.
Stations are listed under **Workspace admin → Stations** while Manufacturing is on; the
page and its endpoints need `identity:manage`.

### Register and pair a station

1. Under **Workspace admin → Stations**, choose **Register a station**: a name, the idle
   timeout (5 minutes by default, 1 to 60), whether a badge needs its holder's PIN too,
   an optional network allowlist and, for someone who holds `manufacturing:boms-manage`,
   the work centers it serves (without that permission the field is shown, not changed).
   Audited `station_registered`. If the work centers cannot be saved, the station is saved
   all the same and its code is shown; the page says the work centers were not saved, and
   they are set by editing the station.
2. The answer is a **pairing code**: eight characters of Crockford base32, valid **15
   minutes**, shown once and stored only as a SHA-256 hash.
3. On the tablet, open `/station` under `APP_URL` and enter the code. Pairing spends it,
   mints a 256-bit station token, stores its hash, and sets the `vantigo.station` cookie
   for **90 days**. Pairing is rate limited per address (`StationPairing`) and across the
   installation (`StationPairingGlobal`). A code tried from an address outside the
   station's [network allowlist](#the-network-allowlist) is refused as an invalid one.
   Audited `station_paired`; every refused attempt is audited `station_pairing_failed` with
   the address it came from.
4. **A browser is a station or a person's, never both.** If someone is signed in to
   Vantigo in the browser that pairs, that session is ended and its cookie cleared in the
   same answer (audited `station_session_signed_out`). If a person later signs in on the
   tablet, the station refuses every request with `409 station_has_session` and its page
   asks them to sign out: until they do, the tablet is their browser.

After 90 days the station answers `station_unknown` and shows the pairing form again:
choose **New pairing code** on the station's row and pair it once more (audited
`station_repaired`). Pairing with a new code replaces the token, so whichever browser held
the old one is no longer the station: its requests are `401 station_unknown`, and its
live socket closes at its next minute's re-check. Until the new code is used, a station in use stays
**Paired**, marked **New code waiting**: its token works until the code replaces it.

### Change a station

**Edit** on the station's row changes its name, idle timeout, badge rule, allowlist and
work centers. Every change is audited `station_changed` with the settings before and after;
a changed allowlist is audited `station_networks_changed` as well. If the station's work
centers cannot be read when the form opens, saving is blocked rather than taking them for
none. A change of the work centers is recorded by Manufacturing with who made it (see
[Manufacturing's reference](/en/reference/manufacturing/#the-stations-work-centers)).

**Turning off *Require the PIN with a badge*** — on a new station or an existing one —
needs your current password unless you signed in within the last ten minutes
(`403 reauthentication_required` otherwise), and mails every holder of `identity:manage`
that the station now takes a badge alone.

### Revoke a station

**Revoke** clears the station's token and any pending code and ends every operator session
at it in one transaction (audited `station_revoked`). The very next request with the old
cookie is `401 station_unknown`, and the station's live socket closes at its next minute's
re-check. Time logs left running keep running: a supervisor corrects them as any other.
A revoked station is put back to use with a new pairing code.

### The network allowlist

**Allowed networks** pins a station to the addresses it may be used from: one address or
CIDR network per line (`192.168.10.0/24`), at most 50. Every station request from any other
address is `station_unknown`, pairing from one is refused, and the station's live socket is
closed at its next minute's re-check once the address it connected from is no longer
inside the list. The address is the client's as the rate limiter resolves it
behind the proxy, so `TRUSTED_PROXY_HOPS` and `TRUSTED_PROXY_CIDRS` must be right before an
allowlist means anything. A change is audited `station_networks_changed`.

### PINs and badges

- **A PIN** is six digits, set by the person under **Settings → Security → Station PIN**
  with their current password or within ten minutes of signing in. One digit repeated and
  ascending or descending runs (`123456`) are refused. It is hashed with **argon2id at the
  password parameters over an HMAC-SHA-256 of the PIN** under a key derived from
  `APP_SECRET` (the *pepper*), so the table alone cannot be searched over the PIN's million
  values. An administrator can **clear** a PIN on the user's page, never set or read one.
  Audited `pin_set`, `pin_disabled` (the person) and `pin_cleared` (an administrator).
- **A badge** is the code a keyboard-wedge card reader types. An administrator enrols it
  by scanning the card into the field on the user's page, only for a person who holds
  `manufacturing:shop-floor`, and with their own current password unless they signed in
  within the last ten minutes. It is stored as an HMAC under its own key derived from
  `APP_SECRET`, unique per person. A card that cannot be enrolled is one
  `409 badge_unavailable`, which does not say whose it is. The person is mailed that a badge
  was enrolled for them. Enrolling is rate limited per address (`BadgeEnrolment`). Audited
  `badge_enrolled` and `badge_cleared`.
- **A wrong current password** given to set a PIN, enrol a badge or make a station take a
  badge alone counts on `login-attempts`, keyed on the account rather than an email and an
  address: ten wrong in a minute and the next is `429`.
- **A PIN or a badge set or cleared** — by the person or an administrator — ends the
  person's operator sessions at every station at once and clears their failed sign-ins
  everywhere.
- **A badge needs the PIN too by default** (*Require the PIN with a badge*), so a found
  card is not enough. Turning it off makes a card alone sign its holder in at that station
  — suitable only for a card-only terminal in a controlled area.
- Neither is ever a sign-in credential: sign-in, MFA, passkeys and single sign-on never
  read them.
- **Key version and re-enrolment.** Each PIN and badge is stored with the version of the
  derived key it was made under. One of an older version never verifies; the user's page
  shows it as **Needs re-enrolment**, and the person's **Settings → Security** tells them
  to set their PIN again. Rotating `APP_SECRET` makes every PIN and badge unusable without
  that mark: after a rotation, people set their PINs again and badges are enrolled again.

### Operator sign-in, backoff and alerts

Who may switch in is every active person holding `manufacturing:shop-floor` who has a PIN
or a badge; the station lists their names and initials and nothing more.

- **Thirty sign-ins in five minutes, and ten failed ones,** close the station to sign-ins
  for the rest of the window (`429`, no `Retry-After`). The thirty are counted before the PIN
  is checked, so however many attempts arrive at once, no more than thirty are checked.
- **One at a time per person:** attempts for one person at one station are taken in turn,
  so each sees the backoff the one before it left. The server checks at most six PINs at
  once; an attempt that finds no room within two seconds is `429`.
- **Escalating backoff per (station, person), never a lock-out:** from the fifth
  consecutive failure for one person at one station, the next attempt waits 30 seconds,
  doubling with each further failure up to 15 minutes. An attempt before then is refused
  without being checked, and counts on neither of the station's limits. A success clears
  it, a run whose last failure is an hour old starts again, and the same person at another
  station is not slowed. Nobody at a tablet can lock a colleague out of the floor.
- **Reset a person's backoff:** the station's row lists the people with a run of failures
  there; **Reset** clears one at once (audited `operator_backoff_reset`).
- Every failure gives the same `401 operator_sign_in_failed`, and the PIN is checked against
  a fixed dummy hash for an unknown person and one without a PIN, with the same reads made
  for a person who does not exist, so the time taken tells them apart no better than the
  answer does. Audited `operator_sign_in_failed` with the station and the person chosen,
  never the PIN. Attempts refused while a person is in backoff are audited too, but only
  the first five in a quarter of an hour per station and person.
- **Alert:** every tenth consecutive failure for one person, and the station's limit
  tripping, write `operator_backoff` to the audit trail and mail the holders of
  `identity:manage` through the system mail — **at most once an hour per station**. The
  station list marks the station.
- At most **ten** operators are signed in at a station at once (`too_many_operators`);
  signing in someone already signed in replaces their session.

### Operator sessions and what they reach

An operator's requests carry the station cookie and `Authorization: Station <token>`; the
page holds the token in memory only, so a reload asks the operators to switch in again. A
session ends, with its reason:

| Reason | When |
| --- | --- |
| `switched_out` | **Switch out** on the station (the station cookie alone, so a chip can be closed after a reload) |
| `ended_by_admin` | **End** beside the operator on the station's row under Workspace admin → Stations |
| `idle` | The station's **idle timeout** passed, by the server's clock, without a request with the operator's token |
| `expired` | **12 hours** after the sign-in, however active |
| `user_inactive` | The person may no longer act (disabled, pending, deactivated by the directory, deleted or erased) or no longer holds `manufacturing:shop-floor` — found at their next request, a read included |
| `credentials_changed` | The person's PIN or badge was set or cleared |
| `signed_out` | The person's sessions were signed out: a password reset or change, signing out everywhere, a disable |
| `revoked`, `replaced` | The station was revoked or paired again, or the same person signed in again here |

Every ending is audited `operator_signed_out` with its reason — those the server finds
when the next sign-in tidies the station up as well. A token copied to another station's
browser is `401 operator_session_ended`. The station page's idle warning follows the last
request answered for the operator; live updates refetch with the active operator's token,
so a station that shows changes keeps that operator signed in, and a tap on the screen
near the timeout sends a request that does too.

### Who can act as whom at a tablet

Every operator signed in at a station has a chip in its bar, and **anyone standing at the
tablet can tap any chip and act as that person** until they are switched out or their idle
timeout passes. The PIN proves who switched in, not who is at the screen afterwards. Keep
idle timeouts **short** — a few minutes — on stations where people walk away, ask operators
to switch out when they leave, and use **End** on the station's row to sign someone out
from your own desk.

What an operator may do is cut down three ways:

- **Only operations marked for stations.** The router answers a station's operator only
  for operations whose contract carries `x-vantigo-station: allowed` (Manufacturing's shop
  floor); any other operation is `403 station_scope`. Any access check made outside the
  router — a handler of its own, a platform endpoint, the documentation — treats station
  credentials as no caller at all.
- **Only the shop floor's permissions.** The operator's permissions are intersected with
  `manufacturing:access` and `manufacturing:shop-floor`: an Owner at a station holds those
  two and nothing more, and no cost is shown. An operator must hold **both** for every
  request, reads included: a person whose role loses `manufacturing:shop-floor` is signed
  out at their next request.
- **Only the station's work centers**, which Manufacturing checks on every request.

### Cross-site requests

The station cookie is `SameSite=Strict`, and operator requests carry the token in a header
a cross-site form cannot send, so stations need no CSRF token. The endpoints that take the
cookie alone (sign-in, switch out, pairing) are POSTs refused cross-site by the same
`CrossOriginProtection` as every other unsafe request; the live socket's handshake checks
the origin as it does for a person.

### What is audited

`station_registered`, `station_paired`, `station_pairing_failed`, `station_repaired`,
`station_revoked`, `station_changed`, `station_networks_changed`,
`station_session_signed_out`, `pin_set`, `pin_disabled`, `pin_cleared`, `badge_enrolled`,
`badge_cleared`, `operator_signed_in`, `operator_sign_in_failed`, `operator_backoff`,
`operator_backoff_reset` and `operator_signed_out` (with its reason), each in the
authorization audit trail beside the change it describes.

Deleting or erasing a user deletes their PIN and badge and ends their operator sessions;
the sessions' rows stay as the stations' history, without a token and without the user.
A deleted user's sessions keep the name they had; an erased user's name is replaced by
`[erased]`.

## Invitation and recovery URLs

The frontend routes are `/invitations/accept?token=…`, `/forgot-password` and
`/password-reset?email=…&token=…`.

Mailed links are derived from `APP_URL` plus `APP_BASE_PATH` by default, so setting
the public origin is usually all that is needed:

```text
APP_URL=https://vantigo.example.com
# yields https://vantigo.example.com/invitations/accept?token=...
# and    https://vantigo.example.com/password-reset?email=...&token=...
```

When the mailed links must differ, set the templates explicitly. Each must contain
its placeholders literally or startup fails:

```text
INVITATION_ACCEPT_URL=https://vantigo.example.com/invitations/accept?token={token}
PASSWORD_RESET_URL=https://vantigo.example.com/password-reset?email={email}&token={token}
```

`APP_URL` must be an origin only — scheme, host and optional port, no path, query or
credentials; a path prefix belongs in `APP_BASE_PATH`. `{email}` and `{token}` are
URL-encoded by the server. Do not put tokens in source control.

## Email delivery

`MAIL_DRIVER` is `smtp` (an SMTP server), `cloudflare` (Cloudflare Email Service's REST
API) or `log`. `MAIL_DRIVER=log` writes mail to the application log instead of sending
it. It defaults to `log` in development and `smtp` everywhere else, and is **rejected
outside development**: invitation and password-reset mails carry bearer links, so
logging them anywhere else is a leak, not a feature.

For production:

```text
MAIL_DRIVER=smtp
SMTP_HOST=smtp.example.com
SMTP_PORT=587
SMTP_FROM=no-reply@vantigo.example.com
SMTP_USERNAME=<from-secret-store>
SMTP_PASSWORD=<from-secret-store>
SMTP_TLS=starttls
```

`SMTP_HOST` and a valid `SMTP_FROM` address are required for the SMTP driver.
`SMTP_TLS` is `starttls` (the default), `implicit`, or `none` — the operator's
choice; see [transport security](/en/admin/transport-security/) for what `none` costs.
STARTTLS is mandatory rather than opportunistic — a server that offers no TLS
produces an error, not a plaintext delivery. `SMTP_USERNAME` is optional for servers
that need no authentication.

SMTP destinations are resolved and checked before the socket opens: private,
loopback, link-local, carrier-grade-NAT and cloud-metadata addresses are refused,
and the connection is made to the address that was checked rather than a fresh
lookup. See [transport security](/en/admin/transport-security/) for the rule and its escape
hatch. A destination reached only through DNS64 on the local-use prefix
`64:ff9b:1::/48` is refused outright (there is no single fixed offset to decode
an embedded address from); a resolver on the well-known `64:ff9b::/96` prefix
works as normal.

This is the **system mailbox**: identity's invitations and password resets, Staff's notices
and the notice Calendar mails a colleague on an appointment, through identity, at the
address identity holds. It writes to the tenant's **own employees** and to nobody else.
**Mail to customers never takes these settings.** Invoices' documents and reminder
letters, and Calendar's invitations to people outside the company, go out from a
Communications channel an Owner chose — in Invoice settings, and in the Calendar
settings —, and are not sent at all while that setting is Disabled, whatever `MAIL_DRIVER`
is ([Invoices](/en/reference/invoices/#the-sending-channel),
[Calendar](/en/admin/calendar/#invitations-to-people-outside-the-company)). An invitation
that Gmail is to put on the invitee's calendar needs the channel's domain to pass SPF,
DKIM and DMARC.

Communications' per-channel mailbox credentials are a different thing entirely —
configured through the Communications API and sealed at rest, never environment
variables — and a channel without them is **Unavailable**, not a channel that falls back
on this configuration. See [Communications](/en/reference/communications/).

### Cloudflare Email Service

`MAIL_DRIVER=cloudflare` sends the system mailbox's mail through
[Cloudflare Email Service](https://developers.cloudflare.com/email-service/api/send-emails/rest-api/)
instead of an SMTP server: one HTTPS `POST` to
`https://api.cloudflare.com/client/v4/accounts/<account>/email/sending/send` per mail.
No `SMTP_*` setting is read.

```text
MAIL_DRIVER=cloudflare
CLOUDFLARE_EMAIL_ACCOUNT_ID=0123456789abcdef0123456789abcdef
CLOUDFLARE_EMAIL_API_TOKEN=<from-secret-store>
CLOUDFLARE_EMAIL_FROM=no-reply@vantigo.example.com
```

Before the first send:

1. In the Cloudflare dashboard, onboard the sending domain under **Email** › **Email
   Sending**, and let it add the SPF, DKIM and DMARC records.
2. Create an API token with the Email Sending send permission for that account.
3. Set the four variables and restart. `CLOUDFLARE_EMAIL_ACCOUNT_ID` is the
   32-character account ID; `CLOUDFLARE_EMAIL_FROM` is a plain address on the onboarded
   domain, refused at startup in the `Name <address>` form. The three `CLOUDFLARE_EMAIL_*`
   settings are all required.

To verify, send yourself a password reset from the sign-in page. A refused send is
logged with the HTTP status and Cloudflare's error code, never the token or the
message: `401`/`403` (`email.sending.error.authentication.*`) is the token or its
permission, `403 email.sending.error.email.sending_disabled` the domain, `429
email.sending.error.throttled` the account's daily quota. A recipient Cloudflare
reports as permanently bounced fails the send too; one it queues succeeds.

The driver carries what the system mailbox sends — the recipients, both bodies,
attachments, the threading headers — and an inline image an HTML body names by `cid:`
(such as an invoice's logo), sent with disposition `inline` and its `content_id`. It
refuses, before any request, a message with more than 50 recipients or a calendar part. Cloudflare sets the
`Message-ID` itself. Redirects are not followed, and the connection goes through the
same check against private destinations as SMTP. The token is redacted wherever the
configuration is printed.

## Key material

`APP_SECRET` is the process-wide key material: at least 32 bytes, from which every
key the process uses is derived with HKDF-SHA256 — one derived key per purpose —
and used as AES-256-GCM (CSRF and cookie sealing, OIDC state, TOTP secret
encryption, the OIDC client secret, Communications channel passwords) or as an HMAC
key (the stations' PIN pepper and badge codes). The purpose
string is bound in as additional authenticated data, so a value sealed for one purpose
cannot be opened under another, and a key-id byte leaves room for a future rotation
scheme.

**There is no persisted key ring, no key-wrapping service and no external key
vault.** Nothing needs provisioning beyond the variable itself. Two consequences
matter operationally:

- **All replicas must share the same `APP_SECRET`** (and the same database), or
  sessions issued by one replica are unreadable by another.
- **Losing or rotating it is equivalent to losing a signing key**: every open
  session, every OIDC flow in progress, every stored TOTP secret, the sealed OIDC
  client secret and every sealed channel credential becomes unrecoverable. Rotate
  only with a migration plan, and save the client secret on the Single sign-on card
  again afterwards.

## Configuration reference

`config.go`'s field comments remain authoritative; this table is the operator-facing
summary. Booleans are strict `0`/`1` switches — anything else fails startup.

### Application

| Variable | Purpose | Default |
| --- | --- | --- |
| `APP_ENV` | `production` or `development`; only development relaxes anything | `production` |
| `APP_URL` | Public origin (scheme + host [+ port]); no path | **required** |
| `APP_BASE_PATH` | Path prefix on a shared domain, e.g. `/vantigo` | empty (domain root) |
| `PUBLIC_BASE_URL` | The `https` URL the Invoices pay page and the Calendar answer page are reachable at from the internet: an origin and `APP_BASE_PATH`, nothing else, its host name ASCII (punycode for an internationalised one) with no trailing dot, and never `APP_URL`'s host name on another port; on a host of its own only the public host's allowlist is served there. Unset, there are no pay links, and an invitation's answer link and a person's calendar address (the feed) are on `APP_URL` ([The public host](/en/admin/payments/#the-public-host), [Calendar](/en/admin/calendar/#preconditions), [the feed](/en/admin/calendar/#the-feed-on-the-public-host)) | unset |
| `PORT` | Listen port | `8080` |
| `DATABASE_URL` | Runtime connection, the least-privilege role | **required** |
| `MIGRATIONS_DATABASE_URL` | Connection `migrate` uses (the owner role) | `DATABASE_URL` |
| `SHUTDOWN_TIMEOUT` | Drain budget for in-flight requests and workers | `30s` |
| `LOG_LEVEL` | `debug`, `info`, `warn`, `error` | `info` |
| `MODULES` | Comma list of business modules to serve; `planning` requires `projects` and `staff`, `inventory` requires `products`, `orders` requires `products`, `customers` and `invoices`, and `entra` requires `staff` ([Microsoft Entra ID](/en/admin/entra/), which has no variable of its own: its settings are in the database) | `customers,products,energy,communications,projects,time,expenses,invoices,staff,planning,inventory,orders,calendar,entra` |
| `WORKERS_IN_PROCESS` | Whether `api` also runs background workers in-process — every enabled module's, and the platform's events dispatcher `events.dispatch` ([Background workers and scaling](/en/admin/installation/#background-workers-and-scaling)) | `1` |

### Secrets and identity

| Variable | Purpose | Default |
| --- | --- | --- |
| `APP_SECRET` | Process-wide key material, ≥ 32 bytes | **required** |
| `OWNERS_REQUIRE_MFA` | Require MFA for Owner and SystemAdmin | on outside development |
| `OWNERS_ALLOW_INSECURE_NO_MFA` | Lets the process start with the above set to `0`; does not turn it off by itself | `0` |
| `MFA_ISSUER` | Authenticator app label | `Vantigo` |
| `SESSION_IDLE_TIMEOUT` | Standard idle window | `8h` |
| `SESSION_PRIVILEGED_IDLE_TIMEOUT` | Privileged idle window | `2h` |
| `SESSION_ABSOLUTE_LIFETIME` | Standard absolute cap | `24h` |
| `SESSION_PRIVILEGED_ABSOLUTE_LIFETIME` | Privileged absolute cap | `8h` |
| `INVITATION_LIFETIME` | Invitation validity, `24h`–`720h` | `168h` |
| `INVITATION_ACCEPT_URL` | Template containing `{token}` | derived from `APP_URL` + `APP_BASE_PATH` |
| `PASSWORD_RESET_URL` | Template containing `{email}` and `{token}` | derived from `APP_URL` + `APP_BASE_PATH` |
| `BOOTSTRAP_OWNER_EMAIL` | Closes `/setup`; seats the first Owner by emailed invitation instead | unset (`/setup` open) |
| `OIDC_WORKLOAD_IDENTITY_TOKEN_DIR` | The directory a workload identity token file saved on the **Single sign-on** card must lie in, an absolute path: the deployment, not the Owner, bounds what the server stats and reads on the card's word ([Workload identity](/en/admin/sso-scim/#microsoft-entra-id-workload-identity)) | the directory of `OIDC_WORKLOAD_IDENTITY_TOKEN_FILE`, else of `AZURE_FEDERATED_TOKEN_FILE`, else `/var/run/secrets/azure/tokens` |

### Mail

| Variable | Purpose | Default |
| --- | --- | --- |
| `MAIL_DRIVER` | `smtp`, `cloudflare`, or `log` (development only) | `log` in development, else `smtp` |
| `SMTP_HOST` | SMTP server | required for `smtp` |
| `SMTP_PORT` | SMTP port | `587` |
| `SMTP_FROM` | The system mailbox's sender, for mail to your own employees | required for `smtp` |
| `SMTP_USERNAME` / `SMTP_PASSWORD` | Optional credentials | unset |
| `SMTP_TLS` | `starttls`, `implicit` or `none` | `starttls` |
| `CLOUDFLARE_EMAIL_ACCOUNT_ID` | Cloudflare account ID, 32 hexadecimal characters | required for `cloudflare` |
| `CLOUDFLARE_EMAIL_API_TOKEN` | API token with the Email Sending send permission | required for `cloudflare` |
| `CLOUDFLARE_EMAIL_FROM` | The system mailbox's sender, on a domain onboarded to Email Sending | required for `cloudflare` |

### Workforce OIDC and SCIM

**These variables are read for one import, and no longer configure anything.** The
provider and the SCIM credential are kept in `identity.sso_settings` and set on the
[Single sign-on card](/en/admin/sso-scim/#the-single-sign-on-card). The first process
serving the API that finds that row never written, while `OIDC_PROVIDER` or
`SCIM_TOKEN` is set, imports these into it, audited `sso-settings.imported` with their names; once the row is written
they are ignored, and each one still set is named in a warning at every start. This
release still validates them at startup, so remove them after the import; the next
release refuses them at startup. See
[Before the card](/en/admin/sso-scim/#before-the-card-the-environment-variables).

| Variable | Imported as | Default |
| --- | --- | --- |
| `OIDC_PROVIDER` | `entra` or `google`; unset, OIDC stays off | unset |
| `OIDC_AUTHORITY` | Exact issuer for the provider; over 200 characters, the provider is imported off | unset |
| `OIDC_CLIENT_ID` | Entra GUID, or a `.apps.googleusercontent.com` client ID; over 200 characters, the provider is imported off | unset |
| `OIDC_CLIENT_SECRET` | Client secret, sealed | unset |
| `OIDC_WORKLOAD_IDENTITY_TOKEN_FILE` | Absolute, readable assertion file (Entra only), in `OIDC_WORKLOAD_IDENTITY_TOKEN_DIR` when that is set; over 500 characters, the provider is imported off | unset |
| `AZURE_FEDERATED_TOKEN_FILE` | Platform-supplied fallback for the above | unset |
| `OIDC_ALLOWED_DOMAINS` | Comma list of bare DNS names (Google only, required there) | unset |
| `OIDC_DISPLAY_NAME` | Sign-in button label, cut to 100 characters | `Workforce SSO` |
| `SCIM_TOKEN` | The SCIM bearer token, kept as its digest; unset, SCIM stays off | unset |
| `SCIM_PREVIOUS_TOKEN` | Prior token during a rotation overlap, kept as its digest | unset |
| `SCIM_PREVIOUS_TOKEN_EXPIRES_AT` | The overlap's end; RFC 3339, in the future, ≤ 24h ahead | unset |

### Transport, storage and modules

| Variable | Purpose | Default |
| --- | --- | --- |
| `CSP_REPORT_ONLY` | Emit the CSP as report-only | `0` |
| `TRUSTED_PROXY_HOPS` | Number of proxies in front (0–10) | `0` |
| `TRUSTED_PROXY_CIDRS` | The proxies' own addresses, as CIDR prefixes | unset |
| `STORAGE_PROVIDER` | `fs`, or unset for fail-closed storage | unset |
| `STORAGE_FS_ROOT` | Absolute root for the `fs` driver | unset |
| `STORAGE_FS_ALLOW_INSECURE_ROOT` | Relax the root permission check (development only) | `0` |
| `BRREG_BASE_URL` | Brønnøysundregisteret origin | `https://data.brreg.no` |
| `BRREG_TIMEOUT` | Budget for one lookup, retries included | `15s` |
| `PEPPOL_LOOKUP_ENABLED` | On/off switch for the Peppol EHF-capability lookup | `1` |
| `PEPPOL_SML_ZONE` | SML zone a participant identifier is hashed into; must be a plain hostname — no scheme, path or whitespace | `participant.sml.prod.tech.peppol.org` |
| `PEPPOL_DNS_SERVER` | `host:port` of a resolver to use instead of `/etc/resolv.conf`; the port is required and must be numeric | unset |
| `PEPPOL_TIMEOUT` | Budget for one lookup end to end (DNS and SMP together) | `10s` |
| `INVOICES_EHF_ENABLED` | On/off switch for sending invoices as EHF over Peppol; also needs `PEPPOL_LOOKUP_ENABLED=1`, access-point credentials and the seller's Peppol id ([E-invoicing](/en/admin/e-invoicing/)) | `1` |
| `INVOICES_STORECOVE_BASE_URL` | Base URL of the Storecove access point's API — an absolute http or https URL, any trailing slash trimmed; point it at a mock host for a test (Storecove's sandbox is the same host with a sandbox key) | `https://api.storecove.com/api/v2/` |
| `INVOICES_VIPPS_ENABLED` | On/off switch for Vipps MobilePay payments of invoices; also needs the sales unit's credentials, and pay links `PUBLIC_BASE_URL` ([Payments](/en/admin/payments/)) | `1` |
| `INVOICES_VIPPS_BASE_URL` | Base URL of the Vipps MobilePay API — an absolute http or https URL, any trailing slash trimmed; `https://apitest.vipps.no` is Vipps' test environment | `https://api.vipps.no` |
| `INVOICES_BANK_FEED_ENABLED` | On/off switch for the bank feed of incoming payments and its worker, `invoices-bank-feed`; `0` sends no request to any bank, runs no worker and keeps what is stored, and a key is then refused `bank_feed_disabled`; on, it reads nothing until a workspace stores its API key and switches an account on ([The bank feed](/en/admin/payments/#the-bank-feed)) | `1` |
| `INVOICES_FOLIO_BASE_URL` | Base URL of Folio's API — an absolute https URL (http is refused at start, since the API key goes with every request), any trailing slash trimmed; the operator's, never the workspace's | `https://api.folio.no/v2` |
| `INVOICES_BANK_FEED_INTERVAL` | How often the bank feed worker reads each account, a duration from `5m` to `24h`; anything else stops the server at start | `30m` |
| `STAFF_IMPORT_MAX_ROWS` | People one Staff import takes and one Staff export writes, from `5000` to `20000` — one number for both, so an export always imports back (above 20000 people an export would outgrow the import's 5 MiB file) ([Staff](/en/admin/staff/#import-and-export-the-register)) | `5000` |
| `STAFF_RETENTION_ENABLED` | On/off switch for the Staff retention worker, `staff-retention`, which erases what the retention rules no longer let the register keep and finishes deleting documents' files; off, nothing is erased on a schedule and `POST /retention/run` still runs it by hand ([Staff](/en/admin/staff/#retention)) | `1` |
| `STAFF_ACCOUNTS_ENABLED` | On/off switch for the Staff accounts worker, `staff-accounts`, which prepares, enables, updates and disables the users the account flag asks for — with a flag on it creates the person's pending, disabled user even before an Owner names the employee roles, and enables nobody until they are named; off, nothing is done on a schedule — leavers keep their access until it is on again or an Owner disables them ([Staff](/en/admin/staff/#the-accounts-worker)) | `1` |
| `STAFF_COMPETENCE_ENABLED` | On/off switch for the Staff competence worker, `staff-competence`, which mails a person and their managers once when a certificate comes within its reminder of its end and once when it has expired; off, nobody is mailed, and the dashboard still shows expiring and expired certificates ([Staff](/en/admin/staff/#the-competence-worker)) | `1` |
| `STAFF_WORKERS_POLL` | How often the Staff workers look: an erase cycle of at most fifty people and a pass over the deletion ledger, at most fifty due account links, a failed one retried at the next poll, and the competence rows come due; a duration of at least `1m` | `1h` |
| `CALENDAR_CANCELLATIONS_ENABLED` | On/off switch for the Calendar cancellations worker, `calendar-cancellations`, which erases a cancelled appointment — one deleted after someone outside the company had been sent an invitation — once its last day has passed; off, cancelled appointments are kept until it is on again ([Calendar](/en/admin/calendar/#the-cancellations-worker)) | `1` |
| `CALENDAR_WORKERS_POLL` | How often the Calendar workers look: an erase cycle of at most 200 cancelled appointments; a duration of at least `1m` | `1h` |
| `CALENDAR_SUBSCRIPTIONS_ENABLED` | On/off switch for the Calendar subscriptions worker, `calendar-subscriptions`, which fetches the calendars people subscribe to from elsewhere through the outbound address guard — no private address, no redirect, at most 1 MiB; off, every subscription shows its last read, and a save or **Refresh now** still fetches it once ([Calendar](/en/admin/calendar/#the-subscriptions-worker)) | `1` |
| `CALENDAR_SUBSCRIPTIONS_POLL` | How often each subscription is fetched — later when its calendar asks to be read less often, at most daily — by the worker, which wakes every five minutes; a duration of at least `5m` | `30m` |
| `CALENDAR_MAILBOX_SYNC_ENABLED` | On/off switch for the Calendar mailbox sync worker, `calendar-mailbox-sync`, which keeps the copies of people's calendars in their Microsoft 365 mailboxes through the Microsoft Entra ID module; off, nothing is written to or removed from anyone's mailbox until it is on again ([Calendar](/en/admin/calendar/#the-mailbox-sync-worker)) | `1` |
| `CALENDAR_MAILBOX_SYNC_POLL` | How often each person's copies are synced when nothing made them due sooner — an appointment changed makes its people due at once — by the worker, which wakes every minute; a duration of at least `1m` | `15m` |
| `CALENDAR_MAILBOX_NOTIFICATIONS_ENABLED` | Whether Microsoft is asked to notify changes in synced mailboxes, so a change made in Outlook makes its person's sync due at once; needs `PUBLIC_BASE_URL`, and its webhook on the public host. `0` for a public host Microsoft cannot reach; the poll runs either way ([Microsoft Entra ID](/en/admin/entra/#change-notifications)) | `1` |
| `CUSTOMERS_IMPORT_ENABLED` | Run the customers import worker, which checks and imports uploaded files; `0` leaves imports waiting | `1` |
| `CUSTOMERS_IMPORT_POLL` | How often the customers import worker looks for a queued import | `5s` |
| `CUSTOMERS_IMPORT_RETENTION` | How long a finished or abandoned customer import and its rows are kept | `720h` |
| `ENERGY_IMPORT_ENABLED` | Run the energy import worker, which checks, imports and attaches uploaded metering-point files; `0` leaves imports waiting | `1` |
| `ENERGY_IMPORT_POLL` | How often the energy import worker looks for a queued import | `5s` |
| `ENERGY_IMPORT_RETENTION` | How long a finished or abandoned metering-point import and its rows are kept | `720h` |
| `ENERGY_SPOT_PRICE_FEED_ENABLED` | On/off switch for the energy spot price worker, `energy-spot-prices`, which fetches the day-ahead prices of the price areas in use, from seven days back to tomorrow, through the outbound address guard — no private address, no proxy, no redirect, at most 1 MiB; off, prices are imported from a file ([Spot prices](/en/reference/energy/#spot-prices)) | `0` |
| `ENERGY_SPOT_PRICE_FEED_URL` | The feed as a template: an absolute `https` URL carrying `{year}`, `{month}`, `{day}` and `{area}`, the month and the day zero-padded; anything else stops the start-up, even with the worker off | `https://www.hvakosterstrommen.no/api/v1/prices/{year}/{month}-{day}_{area}.json` |
| `ENERGY_SPOT_PRICE_FEED_POLL` | How often the spot price worker runs a cycle of at most twenty requests, **with either source** — the public feed or the spot-price service; while the service's history is still being copied the next cycle comes after a minute instead. A duration of at least `1m`, a shorter one stopping the start-up even with the worker off | `15m` |
| `ENERGY_SPOT_PRICE_SERVICE_URL` | The shared spot-price service's base URL — `http://vantigo-spotprices:8080` on our hosts. Set, it turns the spot price worker on with the service as its source: it copies the prices of every area in use or followed by the service, from fourteen days back to tomorrow, and their history. An absolute `http` or `https` URL with no user, path, query or fragment; an `http` URL is dialled only to a private address ([Transport security](/en/admin/transport-security/#the-private-network-exception)). **One source per installation**: set together with `ENERGY_SPOT_PRICE_FEED_ENABLED=1`, it stops the start-up ("set one spot price source") ([Spot prices](/en/reference/energy/#the-sources)) | unset |
| `ENERGY_SPOT_PRICE_SERVICE_KEY` | The installation's bearer key for the spot-price service. Required with `ENERGY_SPOT_PRICE_SERVICE_URL` and refused without it; at most 200 bytes of printable characters with no space. A secret: redacted wherever the configuration is printed, never logged | unset |
| `ENERGY_SPOT_PRICE_HISTORY_FROM` | The oldest day the spot-price service's history is copied from, `YYYY-MM-DD`; anything else stops the start-up. Unset copies everything the service holds for each area | unset |
| `APP_TITLE`, `APP_LOGO_URL`, `APP_SUPPORT_EMAIL`, `APP_SUPPORT_PHONE`, `APP_SUPPORT_URL` | SPA branding, imported once into the default brand ([Branding](/en/admin/branding/)) | unset |

The Peppol lookup treats NXDOMAIN and NOERROR-with-no-NAPTR-records as the same
definitive "not registered" answer ([Peppol lookup](/en/reference/customers/#peppol-lookup)), since
the SML publishes a name only for a registered participant. That makes the
resolver named by `PEPPOL_DNS_SERVER` matter: one that answers NODATA instead
of forwarding the authoritative NXDOMAIN — or that silently drops an
unfamiliar record type such as NAPTR rather than passing it through — would
turn a genuinely registered participant into a silent false negative, with
nothing in the answer to tell the two apart. Point `PEPPOL_DNS_SERVER` at a
plain recursive resolver, not one that synthesizes or filters answers.

### Management listener

| Variable | Purpose | Default |
| --- | --- | --- |
| `MANAGEMENT_PORT` | Port of the private control-plane listener (must differ from `PORT`) | unset (disabled) |
| `MANAGEMENT_TOKEN` | Bearer token for it, ≥ 32 characters, no whitespace | unset |
| `MANAGEMENT_USAGE_TOKEN` | Bearer token for its status and usage only, by the same rules | unset |

With the port alone, the listener serves only the health probes. See
[the management listener](/en/admin/management-listener/).

Communications' own settings (`COMMUNICATIONS_*`) — among them
`COMMUNICATIONS_INBOUND_MAX_BYTES`, the largest received message the mailbox sync reads
(25 MiB by default, 1–150 MiB) — are documented in
[Communications](/en/reference/communications/#retention-cleanup-and-staged-objects). OpenTelemetry is configured with the standard
`OTEL_EXPORTER_OTLP_*` variables, read by the OTel SDK rather than by `config.go`.

## Workforce OIDC

At most one workforce OpenID Connect provider is configured. It is a block of the
row `identity.sso_settings` — the provider, the authority, the client ID, the client
secret sealed under `APP_SECRET` or a token file, the allowed domains and the display
name — which an Owner sets on the **Single sign-on** card (`PUT
/api/v1/identity/owner/sso/oidc`, `policy:Owner+OwnerManagement`: an Owner, with MFA
while `OWNERS_REQUIRE_MFA` is on) and every process reads
through a 20-second cache, so a save is in effect within 20 seconds with no restart.
The rules are the ones the `OIDC_*` variables were held to, checked at the save; a
refusal is a `400` with field errors. The relying party is rebuilt when the row's
version moves.

**The client-authentication mode is inferred, not configured.** There is no
`ClientAuthentication` setting: the card's **Client secret** means client-secret
authentication, its **Token file** (an absolute path inside the directory
`OIDC_WORKLOAD_IDENTITY_TOKEN_DIR` names, to a regular file of at most 16 KiB that
the saving process can read; nothing outside the directory is looked at) workload
identity. Saving both at once is
refused, and so is saving neither, unless a client secret is stored for the same
provider and client ID, which is then kept; saving one clears the other. Workload identity is Entra-only; Google is
client-secret-only.

The flow is authorization code plus PKCE with a nonce. Provider metadata, issuer,
audience, signature, state, nonce and correlation are validated, the validated
identity is held in a sealed cookie, and provider tokens are never saved. The
browser starts at `/api/v1/identity/oidc/challenge`, the provider returns to the
fixed `/api/v1/identity/oidc/callback`, and local completion is
`/api/v1/identity/oidc/complete`. Every failure is a redirect to
`/sign-in?error=<code>`; no redirect target ever comes from the request.

Provider-specific checks then apply: Entra requires a `tid` matching the tenant GUID
in the configured authority and an `oid` GUID, and requires `azp` to equal the
client ID when the token carries multiple audiences; Google requires
`email_verified`, a valid email, and a non-empty `hd` that matches the email domain
and appears in the allowed domains.

New identities are provisioned just in time as local `User` accounts, keyed by the
validated issuer and case-sensitive `sub`. Provider email is informational: an email
collision **fails rather than auto-linking**. OIDC claims never grant local roles and
never satisfy the local MFA requirement.

`GET /api/v1/identity/providers` is anonymous and reports the configured sign-in
providers to the SPA, read from the row, so the button appears within 20 seconds of a
save.

### Required callback URI

Register the exact public HTTPS callback with the provider, including the base path
when one is configured:

```text
https://vantigo.example.com/api/v1/identity/oidc/callback
```

The callback path is fixed and is not a deployment setting; the **Single sign-on**
card shows the whole URL as **Callback URL**. The public origin, the forwarded scheme
and the provider registration must agree.

## SCIM

SCIM 2.0 is served at `/api/v1/identity/scim/v2` and authenticated by a bearer token
an Owner issues with **New token** on the **Single sign-on** card (`POST
/api/v1/identity/owner/sso/scim/token`): generated by the server, answered once, and
kept in `identity.sso_settings` as its SHA-256 alone. SCIM is on while a token exists,
and **Turn off** clears it. A rotation keeps the token it replaces for an overlap of at
most 24 hours, which **End overlap** ends early; both digests are compared, the
previous one only until its expiry. Every process reads the row through a 20-second
cache. The procedures are in
[SSO and SCIM operations](/en/admin/sso-scim/#scim).

SCIM never lists, maps or changes a user of kind `agent`: a create naming an agent's address
is refused as a duplicate email, and the database refuses a mapping to one.

The User resource accepts the **enterprise extension**,
`urn:ietf:params:scim:schemas:extension:enterprise:2.0:User` (RFC 7643 §4.3):
`employeeNumber`, `costCenter`, `organization`, `division`, `department` and `manager`
(`value`, `displayName`, and `$ref` answered as this server's path for that id), each
a string, trimmed, of at most 256 characters, or `invalidValue`. The block is named by
its URN exactly; its attributes are read in any ASCII case, as the core ones are. A
create carrying the block, a replace — which sets it whole, and clears it when it is
left out — and a PATCH are accepted and kept in the user's SCIM profile under
`enterprise`. A PATCH may name one of its paths (`urn:…:User:department`,
`urn:…:User:manager`, `urn:…:User:manager.value`, …), or carry no path and an object
whose member under the URN sets each attribute it names; `manager` takes an object
with a string `value`, or a bare string as its value, as Microsoft's provisioning
service sends it. An attribute the extension has no path for, and a path outside the
two schemas, is still `invalidPath`. `GET` answers the block, the URN among its
`schemas`, when it holds any value; `Schemas` and `ResourceTypes` advertise it
(`schemaExtensions`, not required); and `GET /Users` filters on
`urn:…:User:employeeNumber eq "…"` — the URN spelled exactly, the value compared as the
profile keeps it. Nothing in `identity.users` changes for it: its `employeeNumber` is
what an [announced account](#the-announced-account) is matched on, never the user's
employee number.

## Forwarded headers and HTTPS

`TRUSTED_PROXY_HOPS` **counts the proxies in front of the server** rather than
listing them: with `N > 0`, each of the N trusted proxies appended one entry to
`X-Forwarded-For`, so the client is the Nth entry from the right and everything to
its left is client-written and untrusted. `X-Forwarded-Proto`'s last entry becomes
the scheme. `X-Forwarded-Host` is never honoured — proxies must preserve `Host`.

Outside development, hops without `TRUSTED_PROXY_CIDRS` fails startup:

```text
TRUSTED_PROXY_HOPS: requires TRUSTED_PROXY_CIDRS outside development:
forwarded headers are honoured only from a peer inside that list
```

With the list set, forwarded headers are honoured only when the direct peer falls
inside one of its prefixes; any other peer is treated as the client itself. Without
it, every peer could choose the client address the rate limits key on.

```text
TRUSTED_PROXY_HOPS=1
TRUSTED_PROXY_CIDRS=10.0.0.0/24
```

Terminate TLS at the proxy, forward the original scheme, and expose the SPA, API and
OIDC callback on that HTTPS origin. Outside development cookies are `Secure` and
`APP_URL` must be `https`.

## Database migrations

One PostgreSQL database holds one schema per module — `identity`, `customers`,
`products`, `energy`, `communications`, `projects`, `time`, `expenses`, `invoices`,
`staff`, `planning`, `inventory`, `orders`, `calendar` and `entra` — migrated by plain SQL files embedded in the binary. Every schema is migrated regardless of which modules `MODULES` enables,
so enabling a module later needs no migration. See the
[contributor migration guide](https://github.com/vantigo-io/vantigo/blob/main/CONTRIBUTING.md#database-migrations) for how
migrations are written and applied.

**Both the `migrate` command and the `api` command apply migrations.** `api`
applies pending migrations under a PostgreSQL advisory lock and only serves once
they succeed; `server` mode never migrates. Migrators serialize on that lock, so an
old and a new binary starting at once wait for each other instead of racing.

Running a terminating `migrate` job first and waiting for it is still the right
deployment shape: the point is to see a migration failure **before** any serving
replica starts, not that `api` would otherwise leave the schema behind. Use
`MIGRATIONS_DATABASE_URL` for the owner role where a deployment separates it from
the runtime role.

Do not run `seed` in production; it is development-only and exits 2 outside it.
