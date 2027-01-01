---
title: "Identitet, autentisering og utrulling"
description: "Lokale kontoer, brukere Ansatte styrer, kontoene Ansatte kunngjør og rollene Ansatte kan gi, integrasjoner og hvordan API-nøklene deres vurderes, delte nettbrettstasjoner i verkstedet med tilkobling, PIN-koder, kort og ventetid, OIDC-leverandøren for arbeidsstyrken og SCIM, e-post, proxy-tillit, nøkkelmaterialet som utledes fra APP_SECRET og migreringer."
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
Vantigo autentiserer nettleser-SPA-en og API-et på samme opprinnelse med en
applikasjonsinformasjonskapsel utstedt av identitetsmodulen. API-et svarer med
JSON-problemer `401`/`403`, ikke med omdirigeringer til innlogging.

**Det finnes ikke noe antiforgery-tokenendepunkt og ingen `X-XSRF-TOKEN`-header.**
Forfalskede forespørsler på tvers av nettsteder (CSRF) avvises etter opprinnelse, ikke
med et token: serveren pakker hver `/api`-forespørsel inn i Gos
`http.CrossOriginProtection`, som avviser usikre nettleserforespørsler fra andre
nettsteder ved hjelp av `Sec-Fetch-Site` (med `Origin` sammenlignet mot `Host` som
reserve). `APP_URL` registreres som en klarert opprinnelse, slik at en proxy som skriver
om `Host` ikke gjør forespørsler fra samme opprinnelse til avvisninger; en avvisning
svarer `403` som et RFC 7807-problem, og en forespørsel uten noen av de to headerne — en
klient som ikke er en nettleser — slipper gjennom. Øktinformasjonskapsler er
`SameSite=Strict` som det andre laget.

Kjør SPA-en og API-et under én offentlig opprinnelse. En omvendt proxy kan betjene
begge stiene, men den må bevare `Host`-headeren: `X-Forwarded-Host` respekteres aldri,
og vertsfiltreringen utledes fra `APP_URL`. SPA og API på forskjellige opprinnelser er
ikke en støttet utrullingsform.

OIDC-leverandøren for arbeidsstyrken og SCIM 2.0 settes av en eier på kortet **Single
sign-on**, ikke i miljøet; for oppsett av leverandør og gjenopprettingsprosedyren for
operatører, se [SSO- og SCIM-drift](/nb/admin/sso-scim/).

Hver innstilling dette dokumentet nevner leses av
[`apps/server/internal/config/config.go`](https://github.com/vantigo-io/vantigo/blob/main/apps/server/internal/config/config.go),
der feltkommentarene er den autoritative referansen. Konfigurasjonen parses én gang
ved oppstart, og **alle** problemer rapporteres samtidig, slik at en feilkonfigurert
container feiler ved første oppstart med den komplette listen i stedet for én omstart
per feil.

## Informasjonskapsler

| Informasjonskapsel | Formål | Attributter |
| --- | --- | --- |
| `vantigo.session` | Tokenet for den autentiserte økten | `HttpOnly`, `SameSite=Strict`, avgrenset til basisstien |
| `vantigo.2fa` | Billetten for en ventende tofaktorinnlogging, 5 minutter | `HttpOnly`, `SameSite=Strict` |
| `vantigo.oidc` | OIDC-state, nonce og PKCE-verifikator, forseglet | `HttpOnly`, `SameSite=Lax` |
| `vantigo.identity.external` | Den validerte eksterne identiteten mellom tilbakekall og fullføring, forseglet | `HttpOnly`, `SameSite=Lax` |
| `vantigo.station` | Tokenet til en delt nettbrettstasjon i verkstedet, 90 dager (se [Nettbrettstasjoner i verkstedet](#nettbrettstasjoner-i-verkstedet)) | `HttpOnly`, `SameSite=Strict`, begrenset til basisbanen |

Alle fem er `Secure` nøyaktig når `APP_URL` er en https-opprinnelse (en
`Secure`-informasjonskapsel når aldri fram til en http-opprinnelse). De to
OIDC-informasjonskapslene er `SameSite=Lax` med vilje: leverandørens omdirigering
tilbake er en toppnivånavigasjon fra et annet nettsted, som `Lax` slipper gjennom og
`Strict` ikke ville gjort. Begge er forseglet med AES-256-GCM under hvert sitt formål,
slik at en state-informasjonskapsel ikke kan spilles av på nytt som en ekstern
identitet.

En varig øktinformasjonskapsel (`rememberMe` i 2FA-steget) bærer den standard absolutte
levetiden som sin `Max-Age`; serveren håndhever likevel de strammere privilegerte
grensene per forespørsel, uansett hva informasjonskapselen sier.

## Første eier og lokale kontoer

Det finnes én bevisst engangsvei for oppstart, og den trenger ingen hemmelighet: på en
fersk installasjon går du til `/setup` og oppgir e-post, visningsnavn og passord for den
første eieren. Den kontoen blir installasjonens fulle administrator og holder både
`Owner` (alle rettigheter i alle moduler) og `SystemAdmin` (`/admin` og
vedlikeholdsmodus). Ingen konfigurasjon utpeker den, og ingen annen vei gir
`SystemAdmin`.

**Fullfør oppsettet før installasjonen kan nås av noen andre.** Den som sender inn
`/setup` først, eier installasjonen. Så lenge det ikke finnes noen eier, logger
prosessen en `WARN` ved oppstart som sier det; når eieren finnes, avviser oppsett og
bootstrap alle videre forespørsler.

`GET /api/v1/identity/bootstrap-status` er anonymt og returnerer
`{"available": true|false}`. `POST /api/v1/identity/bootstrap` er fortsatt tilgjengelig
for en orkestrert flyt:

```bash
curl -X POST https://vantigo.example.com/api/v1/identity/bootstrap \
  -H 'Content-Type: application/json' \
  -d '{"email":"owner@example.com","displayName":"Owner","password":"a strong password"}'
```

Hver endring i hvem som holder Eier — bootstrap, opprettelse av eier, aksept av
eierinvitasjon og nedgradering av eier — serialiseres på en rådgivende lås
(advisory lock) i transaksjonen, slik at samtidige bootstrap-forespørsler ikke begge
kan vinne. Oppsett og bootstrap blir utilgjengelige når den første eieren finnes.
Bootstrap-kontoen er en vanlig lokal passordkonto, og en lokal eier forblir
nødveien (break-glass) selv når OIDC for arbeidsstyrken er slått på.

**`BOOTSTRAP_OWNER_EMAIL` erstatter `/setup` med en invitasjon på e-post**, for en
utrulling som kan nås før en operatør rekker å logge inn. Så lenge den er satt og ingen
eier finnes, svarer `/setup` og `POST /api/v1/identity/bootstrap` med den samme 409
`bootstrap_unavailable` som en forbrukt bootstrap får, og hver oppstart sender en
eierinvitasjon til den adressen — én gang: en ventende invitasjon sendes ikke på nytt
før den utløper, og en utløpt invitasjon utstedes på nytt ved neste oppstart.
Invitasjonen følger den konfigurerte adressen, ikke en fast: endrer du
`BOOTSTRAP_OWNER_EMAIL` mens ingen eier finnes, trekkes invitasjonen som allerede er
utstedt til den forrige adressen tilbake, og den nye adressen får sin ved neste
oppstart, slik at en feilskrevet adresse ikke beholder installasjonens eneste gyldige
eier-token. En adresse som en konto allerede holder, inviteres aldri — i stedet logges
en advarsel. En mislykket sending trekker invitasjonen tilbake og logger feilen uten å
stoppe oppstarten; neste oppstart prøver på nytt. Den kontoen som aksepterer
invitasjonen, blir installasjonens Eier og SystemAdmin, nøyaktig slik `/setup` ville
opprettet den.

Installasjonens første eier holder `Owner` og `SystemAdmin`, og bootstrap-markøren
skrives, **uansett hvordan den kontoen opprettes** — det anonyme skjemaet på `/setup`
og en akseptert eierinvitasjon gir samme resultat.

Eiere inviterer `User`- eller `Owner`-kontoer fra `/settings`. Invitasjonstokener er
ugjennomsiktige og lagres bare som hasher. `INVITATION_LIFETIME` er som standard `168h`
(sju dager) og godtas fra `24h` til `720h`; en verdi utenfor det området gjør at
oppstarten feiler.

Passordgjenoppretting svarer generisk, slik at den aldri avslører om en adresse finnes,
og detaljer om passordpolicyen rapporteres først etter at tokenet er validert.

## Brukere som Ansatte styrer

En bruker er **styrt av Ansatte** når identitetsmodulen merker brukeren som styrt av
Ansatte, med ansattnummeret som knytter brukeren til en person i
[Ansatte](/nb/admin/staff/)-registeret. Kontoklargjøringen i Ansatte kan da aktivere,
deaktivere og oppdatere den brukeren; den rører aldri en bruker som ikke er styrt av
Ansatte. Merkingen, ansattnummeret og hvem som deaktiverte en bruker er
identitetsmodulens egne kolonner (`identity.users`): Ansatte når dem bare gjennom
identitetsmodulen, aldri gjennom sine egne tabeller.

`GET /api/v1/identity/owner/users` viser tilstanden på hver bruker: `pending` (sendes
alltid: en bruker Ansatte har opprettet som ennå ikke har valgt en innloggingsmetode,
vist som `disabled` og ikke `active` til det skjer), og, bare når de er satt,
`managedBy` (`staff`), `employeeNumber` og `disabledBy` (`owner` eller `staff`).

Dette kan en eier fortsatt gjøre med en bruker som Ansatte styrer:

- **Redigere, tilbakestille passordet eller MFA, og aktivere** brukeren som enhver annen
  — bortsett fra at en **ventende** bruker verken kan aktiveres eller få et passord:
  begge svarer 409 `account_pending`, siden kontoen bare blir brukbar ved at
  invitasjonen aksepteres. Skulle en ventende bruker likevel ha en innloggingsmetode,
  avviser innlogging med passord, passnøkkel og OIDC brukeren slik de avviser en
  deaktivert konto, og en økt brukeren allerede har, avsluttes ved neste forespørsel.
  Ingen skriver noen gang et passord til en ventende bruker, verken en eier, en
  tilbakestilling eller brukeren selv: selve skrivingen sjekker, så en bruker som blir
  ventende mens et passord settes, får likevel ikke noe (409 `account_pending`;
  brukerens egen endring svarer 401 og avslutter ingen økt). Gjenoppretting av passord
  sender ingen tilbakestillingslenke til en ventende bruker, og svarer som for enhver
  annen adresse.
- **Deaktivere** brukeren. En eiers deaktivering registreres som eierens
  (`disabledBy: owner`), også over en bruker Ansatte hadde deaktivert, og Ansatte
  aktiverer aldri igjen en bruker en eier har deaktivert. Aktivering fjerner den. Å
  overstyre deaktiveringen til Ansatte — å deaktivere over den, eller å aktivere en
  bruker Ansatte deaktiverte — logges i tillegg som `user.disabled-by-changed`, med hvem
  som hadde deaktivert brukeren før og etter.
- **Forfremme** brukeren til eier. Ansatte styrer aldri en eier, så forfremmelsen
  slutter å la Ansatte styre brukeren i samme endring, logget som
  `user.staff-unmanaged` med årsaken `promoted`. En ventende bruker kan ikke
  forfremmes (409 `account_pending`), og en ventende bruker regnes aldri som en aktiv
  eier, så å deaktivere eller nedgradere den siste eieren som kan logge inn, avvises
  med `last_active_owner` uansett hva ventende brukere holder.
- **Ikke slette** brukeren: slettingen svarer 409 `account_managed`. Slutt å la Ansatte
  styre brukeren først (nedenfor), og slett deretter.

Brukere som var deaktivert før denne versjonen, er registrert som deaktivert av en eier,
siden bare en eier kunne deaktivere en bruker.

En ventende brukers **invitasjonsrunde** begynner når Ansatte oppretter brukeren
(`identity.users.invitations_since`): invitasjonene Ansattes klargjøring leverer til
brukeren fra da av, teller mot de tre, og en ny invitasjon (Ansattes *Kjør nå*) eller en
ny adresse før den første invitasjonen er levert, starter en ny runde.

En ventende brukers **adresse følger personens oppføring i Ansatte bare til den første
invitasjonen som navngir brukeren, er levert** (en som ikke kunne leveres, teller ikke).
Fra da av er adressen den personen ble invitert til: Ansattes klargjøring skriver den
ikke lenger, sender ingenting til en ny adresse, og melder forskjellen
(`accountEmailDiffers` i Ansatte) til en eier, som endrer adressen på siden
**Brukere** — som for en aktiv bruker.

### En ventende bruker godtar invitasjonen sin

Invitasjonen kontoklargjøringen i Ansatte sender en ventende bruker, navngir den
brukeren (`identity.invitations.user_id`). Når den godtas, fullføres den eksisterende
kontoen i stedet for at en ny opprettes: under eierlåsen, så invitasjonens radlås, så
brukerens, må brukeren fortsatt ha invitasjonens adresse, være styrt av Ansatte, være
ventende, ikke være deaktivert (av en eier eller av Ansatte), verken være eier eller
SystemAdmin og ikke ha passord, passnøkkel eller OIDC-kobling. Passordet må oppfylle
reglene; brukeren får det, en bekreftet e-post, ingen ventemerking og ingen utestenging,
beholder visningsnavnet sitt (det som skrives på
siden, brukes ikke) og rollene brukeren har — en invitasjon som navngir en bruker, gir
ingen rolle og gjør aldri noen til første eier. Revisjonsloggen registrerer
`invitation.accepted-completing-user`, og brukeren blir logget inn. Alt annet svarer
samme 400 `invitation_invalid` som en ukjent eller utløpt lenke, og ingenting skrives.

De samme vilkårene avgjør resten av en navngitt invitasjons liv. Å validere lenken
(`GET /api/v1/identity/invitations/validate`) svarer `valid: false` så snart brukeren
ikke lenger oppfyller dem, og navngir ingen rolle mens brukeren gjør det, siden kontoen
beholder sine egne. En ny sending beholder brukeren invitasjonen navngir, og avvises med
409 `invitation_not_active`, uten at noe sendes, så snart den brukeren ikke lenger
oppfyller dem eller er borte.

En eier kan ikke invitere adressen til en ventende bruker for hånd: kontoen finnes, så
invitasjonen svarer 409 `account_exists`. Det er Ansatte som sender invitasjonen til en
ventende bruker; en eier kan sende en som allerede er sendt, på nytt.

### Revisjonsloggens systemaktør

En endring kontoklargjøringen i Ansatte gjør i identitetsmodulen, logges som en eiers, i
`identity.authorization_audit_events`, men aktøren er et system, ikke en bruker:
`actor_user_id` er tom, `details` er
`{"action":"…","actor":"system:staff-accounts"}` (eller `"system:staff-retention"` når
oppbevaringsarbeideren sletter brukeren), og det er ingen korrelasjons-id, siden
ingen forespørsel gjorde endringen. Alle andre raders `details` er `{"action":"…"}` som
før.

**Etter at Ansatte har slettet en person.** Når Ansattes oppbevaringsarbeider har slettet
personaladministrasjonen til en tidligere ansatt (`erased_at`), ber den identitetsmodulen
(`Erase`, aktør `system:staff-retention`, eller innkalleren ved en kjøring for hånd) om å
slette den deaktiverte brukeren Ansatte styrte for dem: brukeren slettes sammen med øktene,
innloggingsmetodene, invitasjonene, SCIM-koblingen, en eventuell ubrukt kunngjøring
(`identity.expected_accounts`) for ansattnummeret og delegeringene brukeren selv har gitt
(`created_by_user_id`), mens delegeringer gitt til brukeren blir stående med
`delegate_user_id` tømt; `actor_snapshot` og `target_snapshot` i hver rad i
`identity.authorization_audit_events` som navngir dem, pseudonymiseres på stedet
(`displayName: "Erased user"`, `email` og `employeeNumber` tomme); og `user.staff-erased`
logges uten øyeblikksbilde for målet. En bruker HR koblet for hånd (`managed = false`), er
ikke Ansattes og røres ikke.

### Autoritetsmodusen

Ansattes klargjøring arbeider i én av to moduser. **Lokal**: identitetsmodulen har
innloggingsmetodene, så den oppretter brukerne Ansatte ber om, aktiverer dem og
inviterer dem til å velge et passord. **Føderert**: en identitetsleverandør eier
kontoene — OIDC for arbeidsstyrken eller SCIM er på i
[innstillingene for single sign-on](/nb/admin/sso-scim/#kortet-single-sign-on) — så den
bare finner en bruker etter ansattnummer, aktiverer igjen en bruker
Ansatte deaktiverte og deaktiverer; den oppretter og inviterer aldri (se
[SSO- og SCIM-drift](/nb/admin/sso-scim/#ansatte-i-en-føderert-installasjon)).

**Ansatte bestemmer nå per person.** Hver person i Ansatte har en **kontotype** —
`local`, `external` eller `entra` — og hvert kall Ansattes klargjøring gjør, har den med
seg, så typen, ikke installasjonens modus alene, bestemmer hva identitetsmodulen
oppretter, gir og inviterer ([under](#hva-ansattes-klargjøring-gjør-i-identitetsmodulen)):
en `local`-person i en installasjon der single sign-on er på, opprettes og inviteres
fortsatt. Modusen står igjen for to ting: et kall som ikke navngir noen type — fra en
Ansatte-worker fra utgivelsen før — dømmes etter den (`local` fra lokal, `external` fra
føderert), og Ansatte setter hver persons type og standardtypen fra den én gang, første
gang den starter på denne utgivelsen.

Modusen utledes av `identity.sso_settings` i hver prosess — API-et og workerne likt —
så ingen kan være uenige, og en worker trenger ingen OIDC- eller SCIM-innstillinger av
sine egne. Å slå SSO eller SCIM av eller på på kortet endrer modusen overalt innen 20
sekunder, uten omstart. Modusen registreres også, som sporet av endringene sine, i
`identity.system_settings.authority_mode` med `authority_mode_at`: av en eiers lagring
på kortet som endrer den, i lagringens egen transaksjon, og ved hver oppstart av
API-et, i transaksjonen som holder raden for importen — den første etter
oppgraderingen registrerer modusen de
[importerte innstillingene](/nb/admin/sso-scim/#før-kortet-miljøvariablene) gir. En
endring revisjonslogges `authority-mode.changed` med modusene før og etter, uten aktør
og uten korrelasjons-ID. En lagring eller en oppstart med samme modus endrer
ingenting.

Samme rad holder **arbeidsområdets forretningstidssone**
(`identity.system_settings.business_time_zone`, `Europe/Oslo` som standard): den ene
kalenderen hver modul dømmer en regnskapsdag etter, lest gjennom plattformens
`BusinessCalendar`-kontrakt og satt av en eier med
`PUT /api/v1/identity/owner/workspace` eller kortet **Arbeidsområde** under
[Administrasjon av arbeidsområdet](/nb/user/workspace-administration/#innstillinger-for-arbeidsområdet).
Et navn serveren ikke kan laste, og et navn databasen leser annerledes enn serveren
(`CET`), avvises. En endring revisjonslogges `workspace.business_time_zone_changed` med
sonen før og etter, av eieren som gjorde den. Før denne innstillingen hadde Ansatte og
Utlegg hver sin sone; en installasjon oppgradert derfra kjører på `Europe/Oslo` til en
eier setter arbeidsområdets, og migreringsloggen advarer når en av modulenes verdi var
en annen.

Ved siden av har hver bruker en **personlig tidssone** (`identity.users.time_zone`):
sonen tidspunkter vises i for den brukeren, og som et klokkeslett brukeren skriver inn,
leses i. Den er tom — «følg arbeidsområdet» — til brukeren velger en under **Personlige
innstillinger** ([Kom i gang](/nb/user/getting-started/#velg-tidssonen-din)), eller en klient
sender `timeZone` til `PUT` eller `PATCH /api/v1/identity/account/profile`. Navnet
holdes til de samme to kontrollene som arbeidsområdets, og avvises ellers på `timeZone`
med `400 invalid_request`; `null` eller et blankt navn tømmer den igjen, og en
forespørsel som utelater `timeZone`, beholder den. `GET /api/v1/identity/account`
svarer med det lagrede valget (`null` når brukeren følger arbeidsområdet), og
`GET /api/v1/identity/session` svarer med sonen som gjelder som `timeZone`, hvor den kom
fra som `timeZoneSource` (`personal` eller `business`), og arbeidsområdets som
`businessTimeZone`. En personlig sone flytter aldri en regnskapsdag; en tom sone følger
en senere endring av arbeidsområdets sone med en gang, siden den slås opp når økten
leses og ikke kopieres når brukeren opprettes. Den er en preferanse, så en endring
revisjonslogges ikke, og ingen eier eller katalog setter den for brukeren: verken SCIM
eller Ansattes klargjøring skriver den.

### Hva Ansattes klargjøring gjør i identitetsmodulen

Ansatte når identitetsmodulens brukere bare gjennom identitetsmodulens klargjøring, som
kjører hver endring i en egen transaksjon — under eierlåsen, deretter brukerens
invitasjoner, deretter brukeren — revisjonslogger den med aktøren (personen som trykket
på en knapp i Ansatte, eller `system:staff-accounts`), og sender e-post først når
endringen er lagret. Den avviser alt uten en gyldig aktør, og arbeider etter
**kontotypen kallet har med seg** — personens i Ansatte — eller, for et kall som ikke
navngir noen, etter [autoritetsmodusen](#autoritetsmodusen) innstillingene for single
sign-on gir, lest i endringens egen transaksjon (`local` fra lokal modus, `external` fra
føderert). Typen `external` er føderert modus' regler for én person; `entra` er den
samme bare-koblende veien for en person som Ansatte lar en ekstern leverandør opprette
kontoen til og [kunngjør](#den-kunngjorte-kontoen), med ansattrollene gitt én gang.

| Steg | `local` | `external` | `entra` | Revisjonslogg |
| --- | --- | --- | --- | --- |
| Klargjør | Finner brukeren Ansatte styrer med ansattnummeret, ellers oppretter den en: styrt av Ansatte, ventende, deaktivert av Ansatte, med den innebygde rollen `User`, uten innloggingsmetode og med ubekreftet adresse. En eiers åpne invitasjon til adressen trekkes tilbake `replaced` og navngis i revisjonsloggen — men en åpen invitasjon til å bli eier holder adressen for den inviterte. Svaret sier om kallet opprettet brukeren (`Created`), så Ansatte aldri omgjør en bruker den bare fant. | Finner brukeren Ansatte styrer med nummeret; oppretter ingenting (`Ikke funnet` til en eier tar en inn) | Finner brukeren Ansatte styrer med nummeret — den den kunngjorte kontoens ankomst laget; oppretter ingenting (`Ikke funnet` til den har kommet) | `user.staff-prepared` |
| Aktiver | Aktiverer en bruker Ansatte har deaktivert — også en klargjort bruker — og gir dem [ansattrollene](#ansattrollene) bare ved det kallet, så en rolle en eier fjerner senere, forblir fjernet, og registrerer når (`provisioning_roles_at`); inviterer en ventende bruker uten innloggingsmetode ved navn | Aktiverer igjen en bruker Ansatte deaktiverte; gir ingen rolle og sender ingen invitasjon | Aktiverer igjen en bruker Ansatte deaktiverte og, så lenge `provisioning_roles_at` er tom, gir ansattrollene og registrerer det — én gang, aktivert eller ikke, aldri igjen; sender ingen invitasjon | `user.staff-activated` |
| Deaktiver | Deaktiverer brukeren som Ansattes (`disabledBy: staff`) — også en katalogen allerede har deaktivert — avslutter øktene og tilbakestillingslenkene, og trekker tilbake de åpne invitasjonene `deactivated` | Det samme | Det samme | `user.staff-deactivated` |
| Oppdater | Skriver visningsnavnet, språket og ansattnummeret; adressen bare mens brukeren venter og ingen invitasjon som navngir dem, er levert ennå, og da trekkes invitasjonene tilbake `email_changed` og en eiers åpne invitasjoner til den nye adressen `replaced` (navngitt i revisjonsloggen) | Skriver bare språket og ansattnummeret | Det samme som `external` | `user.staff-updated` |
| Slett (`Erase`) | Sletter den deaktiverte brukeren Ansatte styrer (med øktene, innloggingsmetodene, invitasjonene, SCIM-koblingen, en eventuell ubrukt kunngjøring for ansattnummeret og delegeringene brukeren ga, mens delegeringer til brukeren beholder raden med `delegate_user_id` tømt) og pseudonymiserer `actor_snapshot` og `target_snapshot` i revisjonsradene som navngir dem (`displayName: "Erased user"`, `email` og `employeeNumber` tomme) | Det samme | Det samme | `user.staff-erased` |
| Styrt profilbilde (`SetManagedAvatar`) | Setter eller fjerner den koblede brukerens [styrte profilbilde](#det-styrte-profilbildet), HRs bilde foran brukerens eget — enten Ansatte styrer brukeren eller ikke | Det samme | Det samme | `user.avatar-managed`, `user.avatar-unmanaged` |
| Forvent (`Expect`) | — | — | Registrerer eller erstatter [kunngjøringen](#den-kunngjorte-kontoen) for ansattnummeret | `account.expected` |
| Trekk tilbake (`Unexpect`) | — | — | Trekker tilbake en kunngjøring ingen har oppfylt | `account.unexpected` |

En aktivert ventende bruker er aktivert, men kan fortsatt ikke logge inn: innlogging med
passord, passnøkkel og OIDC avviser dem — OIDCs første innlogging med adressen deres
svarer `account_locked` og kobler ingenting — til de godtar invitasjonen. En bruker som
har godtatt, beholder adressen identitetsmodulen har; når Ansattes register har en
annen, melder Ansatte det for en eier å endre her.

Invitasjonene følger den ventende brukerens [invitasjonsrunde](#brukere-som-ansatte-styrer):
en invitasjon som har gått ut, erstattes ved neste aktivering til tre er levert; deretter
melder Ansatte den som ubesvart. En eiers tilbaketrekking av invitasjonen står — Ansatte
sender ingen ny — til noen kjører personens konto for hånd i Ansatte (*Kjør nå*), som
starter en ny runde. *Kjør nå* sender aldri på nytt en invitasjon som fortsatt kan
godtas. Ingen invitasjon sendes innen ti minutter etter den forrige som navnga brukeren
— verken ved *Kjør nå*, etter en adresseendring eller ved neste planlagte kjøring — så
å trykke *Kjør nå* igjen og igjen, eller å endre en adresse fram og tilbake, sender
høyst én invitasjon hvert tiende minutt. En e-post som ikke kan sendes, trekker invitasjonen tilbake
`delivery_failed` og teller ikke; neste aktivering prøver igjen.

Ansattes klargjøring rører aldri en eier eller en SystemAdmin, aktiverer aldri igjen en
bruker en eier deaktiverte, og deaktiverer aldri den siste aktive eieren. En som slutter,
mister tilgangen uansett hva katalogen sier: Ansatte deaktiverer dem i
identitetsmodulen også når katalogen allerede melder dem inaktive (SCIM deaktiverer
aldri en bruker i identitetsmodulen, og deaktiveringen der teller bare mens SCIM er
konfigurert), så en katalog som aktiverer dem igjen senere, eller SCIM slått av, slipper
dem ikke inn. En deaktivering fra Ansatte fjerner ingen
rolle, så en ny ansettelse beholder rollene en eier har gitt brukeren tidligere i
tillegg til ansattrollene; en eier fjerner roller for hånd når det ikke er ønsket. En ny
ansettelse aktiverer igjen det Ansatte deaktiverte; så lenge
katalogen fortsatt melder personen inaktiv, holder den dem ute, og Ansatte melder
kontoen som deaktivert av katalogen. Dette avviser den:

| Avvisning | Betydning | Hva du gjør |
| --- | --- | --- |
| Ikke styrt | Brukeren styres ikke av Ansatte | Ta dem inn, eller overlat dem til en eier |
| Privilegert | Brukeren er eier eller SystemAdmin (avvist for hvert steg, også en oppdatering). Identitet melder dette når Ansatte leser kontoen, så Ansatte melder det uten å forsøke, også for en styrt bruker som siden er gjort til eier | Håndter kontoen for hånd |
| Sperret av en eier | En eier deaktiverte brukeren | Aktiver dem her hvis Ansatte skal styre dem igjen |
| Kontoen er aktivert | `Erase`: brukeren er fortsatt aktivert | Deaktiver brukeren først |
| Ansattrolle mangler | Ingen ansattrolle er valgt | Velg [ansattrollene](#ansattrollene) |
| Usikker ansattrolle | En rolle i settet har en tillatelse som gir administrasjon — bare mulig ved en endring utenom identitetsmodulens kontroller | Ta tillatelsen av rollen, eller rollen ut av settet |
| Adressen er tatt | En annen bruker har personens adresse, eller en eier har invitert noen til å bli eier på den og invitasjonen er fortsatt åpen | Gi personen en annen adresse i Ansatte, eller rydd i den andre kontoen eller invitasjonen |
| Ansattnummeret er tatt | En bruker Ansatte ikke styrer, har nummeret | Ta inn den brukeren, eller rett nummeret i Ansatte |
| Ikke funnet | `external` eller `entra`: ingen bruker Ansatte styrer, har nummeret ennå | `external`: la identitetsleverandøren opprette kontoen, og ta den inn; `entra`: kontoen kommer med SCIM eller personens første innlogging og tas inn av kunngjøringen sin |
| Ugyldig profilbilde | `SetManagedAvatar`: bildet er ikke en PNG eller en JPEG, er over 5 MiB eller 4096 piksler på en side, eller kilden er ikke `staff` | Ansattes bilder går alltid gjennom; en avvisning er en feil å melde |
| Ulik modus | Meldes bare av en worker som fortsatt kjører utgivelsen før kortet Single sign-on, under en rullerende oppgradering (avvist for hvert steg unntatt deaktivering) | Fullfør oppgraderingen |

### Den kunngjorte kontoen

For en person av typen `entra` lar Ansatte den eksterne leverandøren opprette kontoen og
**kunngjør** den så for identitetsmodulen (`Expect`), slik at brukeren som kommer — med
leverandørens SCIM-overføring, eller ved personens første OIDC-innlogging — tas inn under
Ansatte idet den kommer, styrt, nummerert og ikke ventende, uten en eier imellom. En
kunngjøring holdes i `identity.expected_accounts`, én per ansattnummer (en ny erstatter
den): ansattnummeret, visningsnavnet, språket, utstederen (identitetsmodulens egen fra
innstillingene for single sign-on — Ansatte lar den stå tom), leverandørens objekt-ID
for kontoen, brukerhovednavnet (UPN, lagret normalisert slik adresser er) og høyst én
bruker den erstatter.

**Treffet, tre nøkler i rekkefølge.** En SCIM-opprettelse av en User matches først på
[virksomhetsutvidelsens](#scim) `employeeNumber`, etter nummerets nøkkel; deretter på
`userName` mot det kunngjorte brukerhovednavnet; deretter på `externalId` mot den
kunngjorte objekt-ID-en. En første OIDC-innlogging matches på kravet `oid` mot
objekt-ID-en, under den kunngjorte utstederen — for en Google-leverandør
(`OIDC_PROVIDER=google`) på kravet `sub` i stedet, siden ID-tokenet fra Google ikke har
`oid`, og `sub` er kontoens bruker-ID i katalogen, 21 sifre, som kunngjøres og matches
nøyaktig som de er (revisjonsloggens `matchedBy` sier fortsatt `oid`). Nummeret kommer først fordi leverandøren
skriver det som kontoens `employeeId`, som Entras standardtilordning i SCIM sender som
`employeeNumber`; brukerhovednavnet som nummer to, siden Entra sender `userName` fra det
som standard; og objekt-ID-en sist for SCIM, fordi Entras standardtilordning sender
**e-postkallenavnet** (`mailNickname`), ikke objekt-ID-en, som `externalId` — den treffer
bare når eieren tilordner `objectId` dit — mens OIDC alltid har med `oid`, som
identitetsmodulen allerede krever.

**Hva en ankomst gjør.** Under eierlåsen, i ankomstens egen transaksjon:

- **Et treff** der ingen annens bruker har nummeret, oppretter brukeren slik SCIM eller
  OIDC ville gjort, og merker dem så som styrt av Ansatte med det kunngjorte
  ansattnummeret, ikke ventende (innloggingsmetoden er leverandørens), på det kunngjorte
  språket. En SCIM-bruker får det kunngjorte visningsnavnet bare når ressursen verken har
  visningsnavn eller navnedeler; en OIDC-bruker navngis av kravene, som før.
  Kunngjøringen brukes opp og revisjonslogges `account.adopted-from-provider` med
  `matchedBy` (`employeeNumber`, `userName`, `externalId` eller `oid`) og
  ansattnummeret — aldri en adresse — ved siden av SCIMs egen `scim.user.created`. En
  innlemmet OIDC-bruker logges så inn etter den koblede kontoens regler, så en bruker
  Ansatte holder deaktivert, får `account_locked` til Ansatte aktiverer dem.
- **Et treff som navngir en bruker å erstatte** (`ReplaceUserID`: personen var `local`
  med en ventende bruker uten innloggingsmetode da HR endret typen til `entra`) fullfører
  den brukeren i stedet for å legge inn en til — så lenge brukeren fortsatt har nummeret
  og fortsatt er styrt, uprivilegert, ventende og uten innloggingsmetode; ellers er
  ankomsten ikke noe inntak. Brukeren låses, de åpne invitasjonene trekkes tilbake
  `replaced`, `pending_since` og invitasjonsrunden tømmes, og SCIM-tilordningen eller
  OIDC-koblingen festes til dem, med ID-en, visningsnavnet og deaktiveringen beholdt;
  `account.adopted-from-provider` navngir `replacedUserId`. Adressen blir ankomstens:
  for SCIM ressursens **jobb-e-post** (ingen er `InvalidEmail`, en annen brukers
  `DuplicateEmail`, og en `userName` en annen tilordning har, er `uniqueness`); for OIDC
  e-postkravet når det finnes, ellers beholdes adressen. For OIDC er e-postkravet som
  kolliderer med nettopp den brukeren, fullføringen, ikke `oidc_email_conflict`; med
  noen annen avvises det som før.
- **Uten treff** er det som før: en vanlig SCIM- eller OIDC-bruker, som en eier tar inn
  for hånd hvis de hører til Ansatte. Virksomhetsutvidelsens `employeeNumber` beholdes i
  SCIM-profilen og blir **aldri** brukerens ansattnummer: bare Ansattes klargjøring og en
  eiers inntak gjør det kravet.

**Hva `Expect` avviser.** Den leser ingen modus, og den vurderer kunngjøringen først:
et ansattnummer i Ansattes alfabet, et visningsnavn på 1 til 200 tegn, språket `en`,
`nb` eller ingen, en utsteder og en objekt-ID på høyst 200 tegn, et brukerhovednavn som
er en adresse på høyst 254 — og minst én av objekt-ID-en og brukerhovednavnet, nøklene
en ankomst kan ha med seg; alt annet er en ugyldig kunngjøring. Så avgjør brukeren som
har nummeret: en bruker som ikke styres, er `ErrEmployeeNumberTaken`; en styrt eier
eller SystemAdmin `ErrAccountPrivileged`; en styrt bruker som ikke venter, har allerede
kommet, eller en eier har tatt dem inn: ingenting registreres og kallet lykkes, så
Ansattes neste `Prepare` finner dem. En styrt, ventende bruker uten innloggingsmetode
registreres bare når kunngjøringen navngir nettopp den brukeren som den som skal
erstattes. En bruker å erstatte som navngis når ingen har nummeret, eller som ikke er den
ventende innehaveren uten innloggingsmetode, er en ugyldig kunngjøring. Den samme
kunngjøringen igjen endrer ingenting; enhver endring erstatter den helt og
revisjonslogges `account.expected` med nummeret, navnene på nøklene og brukeren den
erstatter. En kunngjøring som registrerer en bruker å erstatte, trekker tilbake den
brukerens åpne invitasjoner `replaced` i samme transaksjon — personen kan ikke godta en
lokal invitasjon mens leverandørens konto er på vei — og revisjonsloggens etter-verdi
teller dem (`replacedInvitations`). Ansatte registrerer `ErrEmployeeNumberTaken` og `ErrAccountPrivileged` på
personens leverandørkobling og prøver en ugyldig kunngjøring igjen som en feil.
`Unexpect` sletter en kunngjøring og revisjonslogges `account.unexpected` når en ble
slettet; uten noen — aldri kunngjort, eller allerede oppfylt, som brukte den opp — lykkes
den og skriver ingenting.

**Rollene, én gang.** En innlemmet bruker kommer aktivert, så ingen `Activate` aktiverer
dem noen gang; `identity.users.provisioning_roles_at` registrerer når Ansattes
`Activate` ga en bruker ansattrollene. For typen `entra` gir den første `Activate` som
finner den tom, rollene og setter den — én gang: en eiers senere fjerning av en rolle
omgjøres ikke. Den lokale veien setter den også når den gir dem. Migrering 00059 setter
den ved oppgraderingen for hver bruker Ansatte styrer som ikke venter: forrige utgaves
`Activate` eller en eiers inntak har allerede gitt dem rollene, så engangstildelingen er
brukt opp for dem, og en senere `entra`-aktivering gir ingenting tilbake over det en
eier har fjernet. En ventende bruker beholder den tom.

En kunngjøring ingen oppfyller, står til Ansatte trekker den tilbake; etter nitti dager
melder Ansatte personens konto som ikke kommet (`accountNotArrived`). Eierens manuelle
[inntak](#ta-en-eksisterende-bruker-inn-under-ansatte) står igjen for typen `external` og
for enhver bruker leverandøren laget uten kunngjøring. Migreringen
`00059_identity_expected_accounts.sql` legger til tabellen og `provisioning_roles_at`
(fylt for de styrte brukerne som ikke venter, som over);
Down fjerner begge, og en kunngjøring som ikke er oppfylt, gjøres på nytt etter
leverandørens neste `Prepare`.

### Ta en eksisterende bruker inn under Ansatte

Å ta inn en bruker legger en bruker som allerede finnes — en kollega som hadde konto før
kontoene i Ansatte ble slått på — under styringen til Ansatte.

Forutsetninger: du er eier, innlogget med MFA når `OWNERS_REQUIRE_MFA` er på; personen
finnes i Ansatte-registeret med et ansattnummer; brukeren er verken eier eller
SystemAdmin.

1. Finn brukerens id i `GET /api/v1/identity/owner/users`.
2. Ta inn brukeren med personens ansattnummer:

   ```bash
   curl -X POST https://vantigo.example.com/api/v1/identity/owner/users/<id>/manage \
     -H 'Content-Type: application/json' \
     -d '{"module":"staff","employeeNumber":"1042"}'
   ```

3. Kontroller: svaret, og brukeren i listen, viser `managedBy: staff` og
   ansattnummeret. Revisjonsloggen registrerer `user.staff-managed`.

Et ansattnummer bruker Ansattes eget alfabet: etter trimming 1 til 16 tegn, hvert en
bokstav `a`–`z` (store eller små), et siffer eller en bindestrek — det a-meldingen, en
lønnsfil og Entras `employeeId` bærer uten escaping, og det Ansattes eget register
selv har. Numrene sammenlignes med en nøkkel identitetsmodulen beregner og lagrer ved
siden av nummeret (`identity.users.employee_number_key`), nummeret med store bokstaver,
så `a-17` og `A-17` er samme nummer, mens `E-1` og `E-01` er to. Databasens
sorteringsregler spiller ingen rolle.
Å ta inn en styrt bruker på nytt med et annet
nummer endrer nummeret. En bruker som
SCIM klargjør, kan tas inn: i en føderert installasjon er den styrte brukeren
identitetsleverandørens.

Dette kan gå galt:

| Svar | Betydning |
| --- | --- |
| 409 `account_privileged` | Brukeren er eier eller SystemAdmin; Ansatte styrer dem aldri, og en eier håndterer eiere for hånd |
| 409 `employee_number_taken` | En annen bruker har allerede nummeret, uansett store eller små bokstaver |
| 400 `invalid_request` | Modulen er ikke `staff`, nummeret er tomt, lengre enn 16 tegn eller inneholder noe annet enn `a`–`z`, `A`–`Z`, sifre og bindestreker — et mellomrom inni, en understrek, en bokstav som `Å` eller `ı`, et siffer i full bredde, et usynlig tegn eller et kontrolltegn — eller brukeren er deg selv |

### Slutte å la Ansatte styre en bruker

`POST /api/v1/identity/owner/users/<id>/unmanage` fjerner merkingen og ansattnummeret,
logget som `user.staff-unmanaged`. En bruker som Ansatte ikke styrer, blir som den er.
En ventende bruker forblir ventende: å fullføre eller slette den brukeren er da eierens
sak. Personen Ansatte koblet brukeren til, **mister Min side** (Ansattes egen visning)
til HR kobler brukeren til dem igjen for hånd på personsiden i Ansatte; da blir det en
vanlig selvbetjent kobling som Ansatte aldri handler på.

### Koble en eksisterende bruker til leverandøren

Når enkel pålogging slås på i en installasjon som allerede har brukere, kobler en
adresse aldri en innlogging gjennom leverandøren til en eksisterende konto, så det første
forsøket avvises med `oidc_email_conflict`. En eier **kunngjør** at brukeren har en
katalogkonto; brukerens neste OIDC-innlogging (matchet på `oid` — Googles `sub` — under den satte
utstederen, ellers på tokenets prinsipalnavn, Entras `preferred_username`, eller det verifiserte `email`-kravet for en leverandør uten et slikt, når kunngjøringen ikke navngir en annen objekt-ID) eller SCIM-push (matchet på `userName` mot prinsipalnavnet, så `externalId`
mot objekt-ID-en) kobler eller tilordner da til den brukeren. Hvordan ankomsten matches,
står under [den kunngjorte koblingen](/nb/admin/sso-scim/#den-kunngjorte-koblingen).

Forutsetninger: du er eier, innlogget med MFA når `OWNERS_REQUIRE_MFA` er på; OIDC-
leverandøren for arbeidsstyrken er på; brukeren er ikke deg, er ikke ventende og har
ingen kobling under den satte utstederen.

1. Finn brukerens id i `GET /api/v1/identity/owner/users`. Brukerens `ssoLink` har
   `state: none`.
2. Kunngjør koblingen, med brukerprinsipalnavnet, objekt-ID-en eller begge:

   ```bash
   curl -X POST https://vantigo.example.com/api/v1/identity/owner/users/<id>/sso-link \
     -H 'Content-Type: application/json' \
     -d '{"userPrincipalName":"kari@example.com","objectId":"3f2c1a40-8b1e-4c52-9d3a-6e7f5a1b2c3d"}'
   ```

3. Kontroller: svaret er brukeren, med `ssoLink` med `state: expected`, nøklene og
   `expectedAt`. Når personen har logget inn, eller leverandøren har sendt kontoen, står
   det `state: linked`, og revisjonsloggen har `account.linked-from-provider`.

Brukerprinsipalnavnet lagres normalisert som adresser (høyst 254 tegn); objekt-ID-en
slik SCIMs `externalId` er, en GUID med små bokstaver og bindestreker (høyst 200 tegn,
ingen kontrolltegn) — en bruker-ID fra Googles katalog, 21 sifre, beholdes nøyaktig, og er
det en Google-innloggings `sub` sammenlignes med. En SCIM-ankomst erstatter brukerens adresse med ressursens jobb-e-post og lar
`email_confirmed` være som den var; en bruker som var eier, beholder rollen. Den samme
kunngjøringen på nytt endrer ingenting; enhver endring
erstatter den helt. En katalogkonto kunngjøres for høyst én bruker. Brukerens
e-postadresse spiller ingen rolle i treffet, og ankomstens e-postkrav brukes ikke.
`ssoLink` mangler i svarene mens OIDC er av.

Hva som kan gå galt, i den rekkefølgen endepunktet vurderer det:

| Svar | Betydning |
| --- | --- |
| 400 `invalid_request` | Ingen av nøklene er oppgitt; prinsipalnavnet er ikke en adresse eller er lengre enn 254; objekt-ID-en er lengre enn 200 eller har et kontrolltegn; eller brukeren er deg (koble din egen konto ved å logge inn) |
| 404 | Ingen slik bruker |
| 409 `sso_not_configured` | OIDC er av, så det finnes ingen utsteder å kunngjøre under |
| 409 `account_pending` | Brukeren er ventende: veien inn er invitasjonen, eller den kunngjorte kontoen som erstatter dem |
| 409 `account_linked` | Brukeren har allerede en kobling under den satte utstederen; koble dem fra først |
| 409 `sso_link_taken` | Objekt-ID-en under utstederen, eller prinsipalnavnet, er kunngjort for en annen bruker, pekt ut av Ansattes [kunngjorte konto](#den-kunngjorte-kontoen), eller pekt ut av en annen brukers SCIM-tilordning (`externalId` lik objekt-ID-en, eller `userName` lik prinsipalnavnet, uten hensyn til store og små bokstaver) |

En deaktivert bruker kan kunngjøres: ankomsten logger dem inn etter reglene for en koblet
konto, `account_locked` til de aktiveres. En eier eller en SystemAdmin kan kunngjøres, og
den lokale MFA-regelen gjelder. En kunngjort kobling går foran en kunngjort konto for
samme ankomst, og en ankomst oppfyller aldri begge.

**Med en katalog å søke i.** Mens katalogen til den valgte leverandøren kan søkes i —
OIDC er på, og en påslått modul betjener leverandørens `contracts.DirectorySearch`,
`entra` eller `google` — velger brukerskjermen katalogkontoen gjennom
`GET /api/v1/identity/owner/sso/directory/users` i stedet for at den skrives inn, og
tilbyr en gjennomgang av alle brukere som passer nøyaktig med én konto gjennom
`GET /api/v1/identity/owner/sso/directory/matches` (se
[SSO- og SCIM-drift](/nb/admin/sso-scim/) og, for Entra,
[koble til eksisterende brukere](/en/reference/entra/#connecting-existing-users), og for
Google [katalogsøket](/en/reference/google/#the-directory-search));
hvert valgte par kunngjøres gjennom dette samme endepunktet. Begge er under
`policy:Owner+OwnerManagement`, høyst 60 søk og 6 gjennomganger i minuttet per
klientadresse, 409 `no_directory` mens det ikke finnes noen katalog å søke i, og 503
`provider_unreachable` når den ikke kunne spørres; `GET /owner/sso` navngir katalogen
som `directory`, null mens det ikke finnes noen. Det modulen trenger fra
identitetsmodulen til dette — brukerne som ikke er koblet til, med adressen og
ansattnummeret de sammenlignes på, og hvem som allerede har nøklene til en katalogkonto
— svarer identitetsmodulen på gjennom porten `contracts.SSOConnections`, og bare til en
eier under `policy:Owner+OwnerManagement`, med en andre faktor når eiere må bruke en
(`OWNERS_REQUIRE_MFA`), som på alle eierendepunkter: en forespørsel fra noen andre får
ingenting,
og mens OIDC er av, finnes det ingenting å koble til under (`sso_not_configured`).
Adressene sammenlignes inne i leverandørens modul og blir aldri svart ut, logget eller
registrert. Gjennomgangen leser høyst 1000 brukere som ikke er koblet til
(identitetsmodulen blir spurt om én til, for å se om flere venter), foreslår aldri en
gjestekonto, og lar ikke en brukers egen SCIM-tilordning av en konto stå i veien for
forslaget.

**Med Google som leverandør.** Google Workspace-modulen betjener søket mens `google` er
den valgte leverandøren: objekt-ID-en er kontoens bruker-ID i katalogen,
prinsipalnavnet primæradressen, og et valg kunngjøres med begge. En Google-innlogging
matches på `sub` mot objekt-ID-en; den verifiserte e-posten oppfyller ikke en kobling
kunngjort med en annen objekt-ID, så skulle U1 (`sub` er lik katalog-ID-en, ennå ikke
bekreftet i en testorganisasjon) vise seg ikke å holde, må koblinger kunngjøres med bare
prinsipalnavnet. Modulen leser høyst 10 000 kontoer til gjennomgangen; utover det er
svaret avkortet og den matcher bare på adresse, siden en adresse peker ut én konto i en
Google-organisasjon og et ansattnummer kanskje ikke gjør det. Kortet for enkel pålogging
fylles ut fra modulens tilkobling — Google, nettklientens ID og hvert verifiserte domene
som tillatte domener; en bruker med primæradresse på et sekundærdomene er beskrevet i
[SSO og SCIM](/nb/admin/sso-scim/#google-workspace).

### Koble fra en bruker

`DELETE /api/v1/identity/owner/users/<id>/sso-link` trekker tilbake brukerens kunngjorte
kobling og fjerner hver OIDC-kobling brukeren har under den satte utstederen, i én
transaksjon, og svarer med brukeren.

```bash
curl -X DELETE https://vantigo.example.com/api/v1/identity/owner/users/<id>/sso-link
```

Er det ingenting å fjerne, er svaret `200` med brukeren uendret. Brukeren beholder
kontoen; en bruker uten påloggingsopplysning kommer inn igjen først etter en
tilbakestilling av passord eller en ny kunngjøring. SCIM-tilordningen berøres **ikke**:
den er leverandørens oppføring og tar slutt med leverandørens sletting. Avvisningene er
`400` for din egen konto, `404` for ingen slik bruker og `409 sso_not_configured` mens
OIDC er av.

Revisjonsloggen, i `identity.authorization_audit_events`, har de fire hendelsene for den
kunngjorte koblingen, ingen med en adresse:

| Hendelse | Når | Detalj |
| --- | --- | --- |
| `account.link-expected` | En kunngjøring registreres eller endres | `keys`: navnene på nøklene som ble oppgitt (`objectId`, `userPrincipalName`) |
| `account.link-unexpected` | `DELETE` trakk en kunngjøring tilbake | — |
| `account.unlinked` | `DELETE` fjernet OIDC-koblinger | `links`: hvor mange |
| `account.linked-from-provider` | En ankomst oppfylte kunngjøringen | `matchedBy`: `oid`, `userName` eller `externalId` |

Migrasjonen `00064_identity_expected_links.sql` legger til `identity.expected_links`; dens
Down fjerner tabellen, og en ikke oppfylt kunngjøring gjøres på nytt av en eier.

### Ansattrollene

Den innebygde rollen `User` har ingen rettigheter, så brukerne Ansatte klargjør, får
**rollene Ansatte kan gi**: egendefinerte roller en eier utpeker, typisk én
«Ansatt»-rolle med `staff:access`, `time:access` og `expenses:access`.
Identitetsmodulen holder settet, og bare en eier (med MFA når det kreves) endrer det,
slik at `staff:manage` aldri kan gi en konto en rolle den selv velger.

1. Opprett rollen blant arbeidsområdets roller, hvis den ikke finnes.
2. Angi hele settet:

   ```bash
   curl -X PUT https://vantigo.example.com/api/v1/identity/owner/provisioning-roles \
     -H 'Content-Type: application/json' \
     -d '{"roleIds":["<rolle-id>"]}'
   ```

3. Kontroller: `GET /api/v1/identity/owner/provisioning-roles` lister rollene etter
   navn, hver med sine rettighetsnøkler. Revisjonsloggen registrerer
   `provisioning-roles.replaced` med settet før og etter.

Forespørselen erstatter settet; en tom `roleIds` tømmer det. Å slette en rolle fjerner
den fra settet. 400 `role_not_assignable` avviser, og ingenting endres, for:

- en innebygd rolle, en systemrolle eller en ukjent rolle;
- en rolle med en rettighet som gir administrasjon — `identity:manage` og enhver annen
  rettighet som ikke kan delegeres, `staff:manage`, `staff:personal-data` eller
  `staff:approve`. Meldingen navngir rollen og nøkkelen.

**Forsiktig:** en rolle i settet gis til hver bruker Ansatte klargjør, og å endre
rettighetene til den rollen senere endrer det alle de brukerne holder, på én gang. Gi
rollen bare det hver ansatt trenger, og gå gjennom settet før du utvider en av rollene
i det. En endring som ville gi en rolle i settet en av rettighetene ovenfor — av en eier
eller av en delegert som forvalter rollen, gjennom
`PUT /api/v1/identity/access/roles/{id}` eller dens `/permissions` — avvises med 403
`role_provisioning_protected`, og ingenting endres; ta rollen ut av settet først. Den
som ikke har myndighet over rollen, avvises for det først (`role_edit_denied`). En
endring av en rolle venter mens settet navngis med den rollen, og å navngi settet mens en
av rollene i det endres, venter på endringen og vurderer så rollen slik endringen
etterlot den — så en rolle som i mellomtiden fikk en av disse rettighetene, avvises med
`role_not_assignable`.

### Hvorfor en invitasjon ble trukket tilbake

Hver tilbaketrukket invitasjon registrerer hvorfor (`identity.invitations.revoked_reason`):

| Årsak | Trukket tilbake av |
| --- | --- |
| `owner` | En eiers tilbaketrekking; også hver invitasjon som ble trukket tilbake før denne versjonen |
| `replaced` | En ny invitasjon til samme adresse (en invitasjon eller en ny sending), en konto opprettet for adressen, eller en rettet `BOOTSTRAP_OWNER_EMAIL` |
| `delivery_failed` | E-posten med invitasjonen kunne ikke sendes |
| `email_changed` | En eier endret en brukers e-post til, eller fra, invitasjonens adresse; eller Ansattes klargjøring ga den ventende brukeren den navnga en annen adresse |
| `deactivated` | Ansattes klargjøring deaktiverte brukeren den navnga |

Eierens liste over invitasjoner (`GET /api/v1/identity/owner/invitations`, og svarene på
tilbaketrekking og ny sending) viser årsaken som `revokedReason` på hver tilbaketrukket
invitasjon, og utelater den på en som ikke er trukket tilbake.

### Hvem som har en tillatelse

Identitet svarer andre moduler på hvem som har en tillatelse (for eksempel Ansatte, for
å vite hvem som kan avgjøre et fravær). En bruker har den gjennom en rolle som er tildelt
dem direkte, gjennom en rolle som er koblet til en aktiv tilgangsgruppe de er medlem av
(tvunget inn, eller til stede i katalogen og ikke overstyrt ut — den samme regelen hver
tillatelsessjekk bruker), eller ved å være Eier, som har alle tillatelser. En delegering
av autorisasjon lar mottakeren administrere roller; den gir ingen tillatelse i seg selv.
Bare aktive brukere teller: en deaktivert bruker, en ventende bruker som ennå ikke har
godtatt invitasjonen sin, og — så lenge SCIM er konfigurert — en bruker katalogen har
deaktivert, med mindre det er en Eier, har ingenting. En utestengelse er midlertidig og
endrer ikke hvem som har en tillatelse. For å gjøre noen til innehaver, gi dem en rolle
med tillatelsen, eller koble en slik rolle til en gruppe de er med i.

### Det styrte profilbildet

Når HR legger inn et bilde av en person i [Ansatte](/en/reference/staff/#the-photo),
gjør Ansattes klargjøring det til den koblede brukerens **styrte profilbilde**
(`SetManagedAvatar`): et bilde nummer to, lagret i `identity.managed_avatars` ved siden av
brukerens eget profilbilde (`identity.profile_avatars`), aldri over det. Det **gjeldende
profilbildet** er det styrte så lenge det står, ellers brukerens eget. Det er det
`GET /api/v1/identity/account/avatar`, en eiers
`GET /api/v1/identity/owner/users/{id}/avatar`, brukerlistens profilbilde og lesingene
andre moduler gjør (`UserDirectory.Avatar`, og `AvatarInfo` — stempelet og tiden uten
bytene) alle svarer. Når HR fjerner bildet, fjerner Ansatte det styrte profilbildet, og
brukerens eget vises igjen, uten at noen laster det opp på nytt.

- **Hvem som setter det.** Bare Ansatte, gjennom kontrakten — det finnes ikke noe
  endepunkt for det — med HR-brukeren som lagret bildet, eller `system:staff-accounts`
  når kontoarbeideren retter det opp. Det gjelder enhver bruker en persons
  selvbetjeningskobling navngir, enten Ansatte styrer kontoen eller ikke. Kilden må være
  `staff`, og bildet vurderes som en opplasting — en PNG eller en JPEG der bytene er det
  den sier, høyst 5 MiB og 4096 piksler på hver side — ellers avvises kallet (*Ugyldig
  profilbilde*). Det samme bildet igjen (samme stempel, type og byter), eller en
  fjerning når ingenting står, skriver ingenting og revisjonslogger ingenting.
- **Aldri satt for en eier eller en SystemAdmin.** Å sette avvises som *Privilegert*:
  de som driver installasjonen, beholder sitt eget bilde, og Ansatte logger det og melder
  ingenting. Å fjerne er alltid tillatt, så en bruker som blir forfremmet etter at HR la
  inn et bilde, slipper det — kontoarbeideren fjerner det ved personens neste kjøring.
- **Brukerens eget profilbilde så lenge det står.** `POST`, `PUT` og `DELETE
  /api/v1/identity/account/avatar` svarer **409** `avatar_managed`, *Your photo is kept by
  Staff and cannot be changed here.*, vurdert før bodyen i en opplasting leses; brukerens
  eget profilbilde blir stående som det er. `GET /api/v1/identity/account`, og svarene på
  profilskrivingene, har **`avatarManagedBy`** — `staff` så lenge det styrte profilbildet
  står, ellers null — og `avatarUrl` peker på det gjeldende profilbildet. **Innstillinger
  › Profil** stenger da bildekontrollene med *Bildet ditt holdes av Ansatte. Be HR om å
  bytte det.*
- **Stempelet.** Kontraktens lesing svarer hvilket bilde som står: `managed:<stempel>`,
  Ansattes eget stempel for bildet sitt, eller `own:<versjon>@<epoke>` for brukerens
  eget — profilbildets versjon og når det ble lagret, så et profilbilde som fjernes og
  lastes opp igjen, aldri gjentar et stempel. Ansatte sammenligner det for å vite når
  bildet i katalogen skal skrives.
- **Revisjonsloggen.** Å sette er `user.avatar-managed`, å fjerne `user.avatar-unmanaged`,
  med aktøren og målbrukeren; før og etter registrerer kilden, stempelet, innholdstypen
  og størrelsen i byte — aldri bytene.
- **Borte med brukeren.** Det styrte profilbildet slettes med brukeren
  (`ON DELETE CASCADE`), ved en eiers sletting eller Ansattes sletting (`Erase`).

Migreringen `00070_identity_managed_avatars.sql` legger til `identity.managed_avatars` —
én rad per bruker: bytene, typen (`image/jpeg` eller `image/png`, samme CHECK som
`profile_avatars` har), `source`, `source_stamp`, en `version` som økes ved hver skriving,
og `updated_at`. Down dropper tabellen: hver brukers eget profilbilde er bildet deres
igjen, og når utgivelsen er tilbake, legger kontoarbeideren i Ansatte inn HRs bilder på
nytt ved hver persons neste kjøring.

## MFA

MFA er en sekssifret TOTP-autentisator pluss engangs gjenopprettingskoder, og
passnøkler (WebAuthn) er en fullverdig andre faktor: en innlogging som verifiserte en
TOTP-kode, en gjenopprettingskode **eller** en passnøkkel registreres som MFA-verifisert
for den økten.

`OWNERS_REQUIRE_MFA` krever MFA for Owner- og SystemAdmin-policyene. Den er som standard
**på utenfor utvikling og av i utvikling**. Utenfor utvikling nekter prosessen å starte
med mindre den er på eller `OWNERS_ALLOW_INSECURE_NO_MFA=1` bevisst godtar å kjøre uten
— konfigurasjonen rapporterer:

```text
OWNERS_REQUIRE_MFA: must not be 0 outside development unless OWNERS_ALLOW_INSECURE_NO_MFA=1
(accepts that a compromised Owner or SystemAdmin password alone reaches every identity
and tenant control-plane endpoint)
```

Unntaket finnes for demoutrullinger; sett det bevisst, ikke som standard. Det krever
begge nøklene: `OWNERS_REQUIRE_MFA=0` slår kravet av, og
`OWNERS_ALLOW_INSECURE_NO_MFA=1` lar prosessen starte med det av. Bekreftelsen alene
endrer ingenting — kravet forblir på, og en administrator uten registrert autentisator
avvises av hver modul og hvert kontrollplan-endepunkt. `MFA_ISSUER` (standard
`Vantigo`) er etiketten autentisator-apper viser.

MFA-registrering og -status forblir tilgjengelige for en økt som ennå ikke har
registrert seg, slik at det å slå på kravet aldri låser ute kontoen som må aktivere det.
En slik økt bærer `mfaEnrollmentRequired: true` (GET `/session`, svarene på innlogging
og invitasjon, GET `/account/mfa`) når kontoen holder Owner eller SystemAdmin, kravet er
på og ingen autentisator er registrert. Frontend-en holder den økten på
`/settings/security`: alle andre innloggede sider omdirigerer dit, siden forklarer hva
som må gjøres, og aktivering av autentisatoren markerer økten som MFA-verifisert, slik
at tilgangen kommer tilbake uten ny innlogging.
Gjenopprettingskoder vises én gang. En MFA-autentisert eier kan tilbakestille en annen
eiers MFA, noe som avslutter den kontoens økter og krever ny registrering.

## Øktens levetid og tilbakekalling

Fire grenser håndheves på hver forespørsel. En privilegert grense kan ikke overstige sin
standardmotpart, ellers feiler oppstarten.

| Nøkkel | Standard | Betydning |
| --- | --- | --- |
| `SESSION_IDLE_TIMEOUT` | `8h` | Inaktivitetsvindu for en standardøkt |
| `SESSION_PRIVILEGED_IDLE_TIMEOUT` | `2h` | Inaktivitetsvindu for en Owner- eller SystemAdmin-økt |
| `SESSION_ABSOLUTE_LIFETIME` | `24h` | Hard grense for en standardøkt, fra innlogging |
| `SESSION_PRIVILEGED_ABSOLUTE_LIFETIME` | `8h` | Hard grense for en Owner- eller SystemAdmin-økt |

Inaktivitetsvinduet glir, men skrivingen er begrenset: `last_seen_at` skrives om bare
når den er eldre enn `min(inaktivitet/4, 5 minutter)`, ikke på hver forespørsel. Bare
det å presentere legitimasjon på nytt starter en ny absolutt levetid. Nettappens feilmeldinger
til serveren ([Feil i nettleseren](/nb/admin/installation/#feil-i-nettleseren)) leser økten for å
knytte meldingen til personen, men flytter aldri vinduet: en side som melder feil av seg selv,
holder ingen innlogget.

**Tilbakekalling trer i kraft på aller neste forespørsel.** Hver forespørsel slår opp
øktinformasjonskapselen til en rad i `identity.sessions` og evaluerer operasjonens
tilgangsregel mot den raden og brukerens nåværende roller — det finnes ingen
mellomlagret tilbakekallingstilstand og ikke noe konvergensvindu for sikkerhetsstempel,
så en tilbakekalling, en deaktivering eller en rolleendring gjelder umiddelbart på tvers
av alle replikaer.

- `POST /api/v1/identity/account/sessions/revoke` logger den kallende kontoen ut
  overalt, inkludert nettleseren som sendte forespørselen.
- `POST /api/v1/identity/system/users/{userId}/sessions/revoke` gjør det samme for
  en hvilken som helst konto og krever SystemAdmin.

Hver innlogging rydder også bort den brukerens døde økter (tilbakekalte, eller forbi
den standard absolutte levetiden), slik at tabellen holdes avgrenset til økter som
fortsatt kan være gyldige.

Det samme gjelder en lesing på vegne av en bruker uten noen økt bak — i dag en persons
kalenderadresse, som en mobil leser med et token i stedet for en informasjonskapsel.
Identitetsmodulen svarer på den gjennom `UserHolds`, der kontrollene av personen er én
spørring, `UserMayAct`, som bruker øktspørringens egne: ikke deaktivert, ikke ventende,
og mens SCIM er konfigurert ikke deaktivert av katalogen med mindre de er Owner — og
ikke utestengt, som hver rettighetskontroll krever. De to spørringene holdes i takt, så
en deaktivering, en utestengning, en deaktivering i katalogen eller en rolleendring
stopper en slik lesing på aller neste forespørsel, slik den stopper en økt
([Kalender → strømmen](/nb/admin/calendar/#kalenderstrømmen-på-den-offentlige-verten)).

**En åpen sanntidsforbindelse holder ikke en økt i live.** En innlogget fane holder en
WebSocket for [sanntidsoppdateringer](/nb/admin/installation/#sanntidsoppdateringer-og-proxyen-din).
Hvert 60. sekund kontrollerer serveren forbindelsens økt med en lesing som, i motsetning til
en forespørsel, ikke skyver inaktivitetsvinduet fremover, så en fane som står i fred, logges
ut etter planen. En økt som er tilbakekalt, utløpt eller utløpt på inaktivitet, lukker
forbindelsen med kode `4401`, og nettleseren slutter da å koble til igjen; personen ser
innloggingssiden ved neste handling som ved enhver annen utløpt økt.

## Assistentens tilganger

Assistenten handler på vegne av en person gjennom samme API som grensesnittet bruker, og gjør
det under en **assistenttilgang**: en post identitetsmodulen holder så lenge én melding blir
besvart. En assistenttilgang er ikke legitimasjon, og det er ingenting å sette opp.

- **Hva den er.** Når en person sender Assistenten en melding, utsteder identitetsmodulen en
  tilgang bundet til *personens nåværende økt*, samtalen og kjøringen, i
  `identity.assistant_grants`. Den har ingen hemmelighet. Id-en bæres bare på konteksten til
  Assistentens egen forespørsel i prosessen, aldri i en header, en informasjonskapsel eller en
  spørrestreng, så en forespørsel som kommer over nettverket kan ikke presentere en: den er
  ganske enkelt ikke innlogget.
- **Hvem den er.** Så lenge en tilgang gjelder, er Assistenten personen, nøyaktig: samme
  bruker, samme økt, samme roller og samme tilstand for tofaktor. Hver tilgangsregel vurderes
  for den økten slik den ville blitt for personens egen nettleser, og håndtererens egne regler
  per rad gjelder også, så Assistenten kan ikke gjøre noe personen ikke selv kunne gjort i
  grensesnittet. Modulene registrerer personen som aktør for det den gjør, og forespørselen
  bærer at den kom gjennom Assistenten (`Principal.Via`).
- **Hva den aldri er.** En tilgang nektes en operasjon på eiernivå (`Owner`,
  `OwnerManagement`, `AuthorizationManagement`, `SystemAdmin`) og en SCIM-operasjon, uansett
  hva personen har, så en eiers egne innstillinger forblir utenfor Assistentens rekkevidde.
  Operasjoner som trenger en sensitiv tillatelse, håndterer filer eller ville sendt en
  hemmelighet gjennom en modell, tilbys ikke Assistenten i det hele tatt.
- **Hvordan den tar slutt.** Ved det første av: levetiden (Assistenten ber om minutter; ingen
  tilgang kan leve lenger enn en time), tilbakekallingen, slutten på økten — **utlogging,
  øktens inaktivitets- eller absolutte grense, en tilbakekalling av personens økter** — og at
  personen deaktiveres, deaktiveres av katalogen eller utestenges. Assistenten stopper ved sitt
  neste steg: forespørselen den skulle gjøre svarer `401`, eller `403` for en utestengt person.
  Tilganger som tok slutt for mer enn et døgn siden, slettes når personens neste utstedes, og en
  slettet økt eller bruker tar tilgangene sine med seg.

En installasjon uten Assistenten har aldri en rad i `identity.assistant_grants`.

## Agentbrukere og agenttilganger

En **virtuell medarbeider** er en KI-agent som arbeider gjennom samme API som en person bruker.
Kontoen i identitetsmodulen er en bruker av typen `agent` (`identity.users.kind`, `person` som
standard, kontrollert i databasen); agentmodulen oppretter og endrer den gjennom identitetsmodulens
`AgentAccounts`-spor, og ingenting annet gjør det. Det er ingenting å sette opp.

- **Adressen.** `agent-<id>@agents.invalid`. Domenet `.invalid` er reservert av RFC 2606 og
  rutes aldri. Adressen vises ikke, og en melding til en agent gjennom brukerkatalogen
  forkastes uten feil.
- **Hva en agent aldri gjør.** Den har ikke passord, ikke autentiseringsapp og ikke økt.
  Identitetsmodulen nekter den det, og databasen nekter det en gang til: innlogging
  (innloggingen svarer `invalid_credentials`, som for en ukjent adresse), tilbakestilling av
  passord (ingen e-post sendes, og et tilbakestillingstegn for den er ugyldig), en invitasjon,
  en kobling til en identitetsleverandør og en SCIM-kobling. SCIMs lister tar aldri med en
  agent, og SCIM kan aldri endre en. En SCIM- eller OIDC-innlogging som kommer med en agents
  adresse, finner adressen opptatt og kobler ingenting.
- **Hva en agent aldri kan ha.** Rollene **Eier** og **SystemAdmin**, en delegering og
  forvaltningen av en rolle. Eierrollen slipper gjennom enhver tillatelseskontroll, så en agent
  som hadde den, ville gått forbi alle andre grenser. Alle andre roller gis under
  [Roller og tilgang](/nb/user/workspace-administration/#administrer-roller-og-tilgang) som for en person.
- **Ikke redigerbar som en person.** Eierens brukeroperasjoner (rediger, sett passord,
  deaktiver, aktiver, slett, koble til enkel pålogging) svarer `404` for en agent. En agent
  endres i agentmodulen, og å slette en agent deaktiverer brukeren: brukeren slettes aldri, så
  hver revisjonsreferanse til den forblir sann.
- **Oppført for seg.** `GET /api/v1/identity/owner/users` og `GET /api/v1/identity/access/users`
  lister personene først og agentene etter dem, hver bruker med `kind`.
  `GET /api/v1/identity/owner/user-counts` svarer `{people, agents}`, deaktiverte brukere
  medregnet. Ingenting håndhever en grense: agenter telles, de faktureres ikke. Brukerkatalogen
  andre moduler leser, tar ikke med agenter i `SearchUsers` og `PermissionHolders` med mindre
  kalleren ber om det, så en kundes eier, et prosjekts medlemmer, et timeprissett eller en
  Ansatte-velger tilbyr aldri en agent ved en feiltakelse. Bare Kommunikasjons tildelingsvelger
  ber om dem.

En agent handler under en **agenttilgang**, en post identitetsmodulen holder for én kjøring av
én agent (`identity.agent_grants`). Som en assistenttilgang er den ikke legitimasjon:

- **Hva den er.** Agentmodulen ber identitetsmodulen om en tilgang som navngir agenten,
  kjøringen, kunden kjøringen er avgrenset til og, for en godkjenning fra en gjennomgåer,
  gjennomgåeren. I motsetning til en assistenttilgang er den ikke bundet til en økt: en agent
  har ingen. Id-en bæres bare på konteksten til forespørselen i prosessen, aldri i en header, en
  informasjonskapsel eller en spørrestreng.
- **Hvem den er.** Så lenge en tilgang gjelder, er den som kaller agentens egen bruker, med
  rollene agenten har, uten økt og uten tofaktor. Hver tilgangsregel vurderes for den brukeren
  som for en person, og forespørselen bærer at den kom gjennom en agent og hvilken agent,
  kjøring, kunde og gjennomgåer (`Principal.Via`).
- **Hva den aldri er.** Den slippes inn av en tillatelse rollene dens har, og av ingenting
  mindre. Den nektes (`403`) hver policy på eiernivå (`Owner`, `OwnerManagement`,
  `AuthorizationManagement`, `SystemAdmin`), SCIM, hver `session`-regel og hver regel som bare
  er en policy (`ActiveAccount`, `Business`); det er en persons egne endepunkter for profil,
  e-post, avatar, passnøkler og autentiseringsapp. En agent som mot formodning hadde Eier eller
  SystemAdmin, nektes også.
- **Hvordan den tar slutt.** Ved det første av: ti minutter, som er det dobbelte av en
  kjørings tak og aldri fornyes (en godkjenning fra en gjennomgåer får en ny tilgang),
  tilbakekallingen, og at agenten deaktiveres. Agenten stopper ved sitt neste steg:
  forespørselen svarer `401`, eller `403` for en deaktivert agent. Tilganger som tok slutt for
  mer enn et døgn siden, slettes når agentens neste utstedes. Å avslutte en tilgang som er ukjent eller allerede har tatt slutt, er ikke en feil.

- **En gjennomgåers godkjenning.** Når en gjennomgåer godkjenner det en agent foreslo, utsteder
  agentmodulen en tilgang som navngir gjennomgåeren, og spør først identitetsmodulen om gjennomgåeren
  oppfyller tilgangsregelen til operasjonen saken ville kalt, gjennom `UserSatisfies`: en
  tillatelsesregel er `UserHolds`; en policyregel avgjøres for gjennomgåerens roller slik de er, uten at
  tofaktor antas (`ActiveAccount` og `Business` oppfylles av alle som kan handle; `Owner`,
  `OwnerManagement` og `SystemAdmin` trenger sin rolle; `AuthorizationManagement` Eierrollen eller en
  delegering). En gjennomgåer kan derfor ikke få agenten til å gjøre det gjennomgåeren selv ikke kan.
  En bruker som ikke kan handle (deaktivert, utestengt, ventende eller deaktivert av katalogen)
  oppfyller ingenting, og en SCIM-regel er ingen persons.

En installasjon uten virtuelle medarbeidere har aldri en bruker av typen `agent` eller en rad i
`identity.agent_grants`.

## Integrasjonsbrukere

En **integrasjon** er kontoen til et eksternt program som kaller Vantigos API. Kontoen er en
bruker av typen `integration` i identity, ved siden av `person` og `agent`. Den har roller
slik en person har, og den handler bare med en API-nøkkel på forespørselen, aldri gjennom en
økt.

- **Hva en integrasjon aldri har.** Passord, autentiseringsapp, økt, passnøkkel, invitasjon,
  kobling til en identitetsleverandør, SCIM-tilordning, delegering eller forvaltning av en
  rolle, og aldri rollen **Owner** eller **SystemAdmin**. Identity avviser hver av dem, og
  databasen avviser dem igjen: agentenes vern gjelder alle brukere som ikke er en person
  (`00194_identity_integration_kind`). Den kan ikke være operatør på en delt stasjon.
- **Rollene har én skriver.** En integrasjons roller endres bare av en eier på dens egen side
  under **API-tilgang**, aldri under Roller og tilgang eller i en tilgangsgruppe, og bare
  egendefinerte roller godtas (`400 invalid_roles` for en innebygd). Databasen avviser en rolle
  som skrives på annen måte. En delegert administrator som forvalter en rolle en integrasjon
  har, kan ikke redigere den rollen (`403 role_edit_denied`): en tillatelse lagt til den ville
  utvidet alle integrasjonens nøkler, og det kan bare en eier gjøre.
- **Aldri en person.** Eierens brukeroperasjoner og Roller og tilgang svarer `404` for en
  integrasjon, og ingen av dem viser den. Brukerkatalogen andre moduler leser, foreslår den
  aldri i et søk eller en liste over hvem som har en tillatelse, og kobling av brukere til
  arbeidsstyrkens leverandør foreslår den aldri. Et oppslag på id svarer den, med typen
  `integration`, så en post den laget kan navngi den, med et **API**-merke på avataren. Den
  kan ikke nevnes i et notat, varsles av en agent eller foreslås som ansvarlig for en
  samtale.
- **Hva en nøkkel kan kalle.** Bare operasjoner bak en tillatelse eller regelen
  `anonymous`, og aldri en kontrakten merker `x-vantigo-api: never`: operasjonene til
  identity, Entra, Google, Meta, Assistenten og agentene, nettleserflyter,
  leverandør-webhooks, offentlige sider og operasjoner der arbeidet senere kjøres som
  personen som startet det. Ingen nøkkel har en tillatelse under `identity:` eller
  `agents:`, eller en som ikke kan delegeres, uansett hva integrasjonens roller sier.

- **Ikke eier, ansvarlig eller medlem.** En modul som lagrer en person valgt på id, avviser en
  integrasjon der slik den avviser en ukjent bruker: en kundes eier, ansvarlig for en
  oppfølging eller en oppgave, ansvarlig for en samtale, deltaker i en avtale, en
  prosjektrolle, en persons sats, en
  utgifts eller et kravs eier, en kobling i Ansatte, en innkjøpsordres innkjøper, en
  produksjonsordres ansvarlige, en timeføringslinjes person, et artikkelmedlem, en
  assistentbryter og et tilbuds eller en ordres selger. Et tilbud eller en ordre en nøkkel
  oppretter uten å navngi en selger, har ingen.
- **Ikke gjenstand for egne poster.** Der en post som standard er den som kaller, gjør en
  nøkkel aldri integrasjonen til den posten gjelder. En utgift eller en reiseregning en nøkkel
  registrerer, må navngi personen i `userId`; et prosjekt en nøkkel oppretter, har ingen
  prosjektleder; og å føre timer, endre en timeføring og levere en uke er aldri tilgjengelig
  for en nøkkel, siden ingenting i dem navngir en annen person. Hver moduls referanse sier hva
  den svarer.

Integrasjoner og API-nøklene deres lages under **Administrer arbeidsområde › API-tilgang**
([API-tilgang](/nb/admin/api-access/)). En nøkkel når MCP-endepunktet, `/api/mcp`, bare når en
eier har slått på integrasjonens **MCP-tilgang**, og gjennom det bare det den kan kalle med REST:
lesingene, og skrivingene også med **Lese og skrive**
([API-tilgang › MCP](/nb/admin/api-access/#mcp)).

### Hvordan en nøkkel leses

En forespørsel med én `Authorization`-header som er `Bearer vtg_…` (ordningen med store eller
små bokstaver), vurderes som nøkkelens alene: en øktkapsel den også har med, leses ikke, og en
avvist nøkkel fjerner aldri kapselen, så en feil nøkkel logger aldri en person ut. Et
`Bearer`-token uten prefikset `vtg_` er ingen nøkkel, og forespørselen vurderes som uten det. En
forespørsel med flere `Authorization`-headere avvises med `401 unauthenticated` under alle
regler unntatt SCIM. En nøkkel i en spørrestreng eller en informasjonskapsel leses aldri.

Nøkkelen sjekkes først mot kontrollsummen, så en feilskrevet nøkkel avvises uten et
databaseoppslag. Deretter finner ett indeksert oppslag den med integrasjonen; ingenting
mellomlagres, så en tilbakekalt nøkkel, en deaktivert integrasjon eller en endret rolle virker
fra neste forespørsel på alle replikaer. `last_used_at` og `last_used_ip` skrives høyst én gang
i minuttet per nøkkel, utenfor forespørselens transaksjon, og ikke for en forespørsel utenfra
nøkkelens nettverk.

Før operasjonens regel sjekkes to merker: en operasjon merket `x-vantigo-api: never` svarer
`403 api_not_available`, og en nøkkel for bare lesing på en operasjon som ikke er merket som
lesing, svarer `403 api_key_read_only`. Så avgjør regelen:

| Regel | En gyldig nøkkel |
| --- | --- |
| `permission:…` | Vurderes som integrasjonens bruker. Hver tillatelse som nevnes, må den ha gjennom rollene, den må ikke være en ingen nøkkel noen gang har (alle under `identity:` og `agents:`, og alle som ikke kan delegeres), og når nøkkelen er begrenset, må den være i begrensningen |
| `anonymous` | Slippes inn, med integrasjonen som aktør, så en handler kan føre det på den |
| `session` | `403 forbidden`: selvbetjening av en konto er en persons, også operasjonene som er åpne for agenter |
| `policy:…` | `403 forbidden`: en nøkkel administrerer aldri brukere, roller, SSO, arbeidsområdet eller nøkler |
| `scim` | Ingen nøkkelforespørsel: SCIM-tokenet leses som før, og et `vtg_`-token feiler med `401` |

Aktøren i en nøkkelforespørsel er integrasjonens bruker, med rollene, uten økt, uten bekreftet
MFA og med `Via` av typen `api_key` som navngir nøkkelen. Regelen som krever MFA av eiere,
gjelder ikke, for en integrasjon er aldri eier.

### Hva en avvist nøkkel får til svar

Alle avvisninger skrives i API-ets vanlige JSON-feil, `{"error": {"code", "message"}}`.

| Status | Kode | Når |
| --- | --- | --- |
| `401` | `unauthenticated` | En feilformet, ukjent eller tilbakekalt nøkkel; en deaktivert eller arkivert integrasjon; en forespørsel utenfra nøkkelens nettverk; flere `Authorization`-headere |
| `401` | `api_key_expired` | Nøkkelen passet, men er utløpt |
| `403` | `forbidden` | En regel av typen session eller policy, eller en tillatelse nøkkelen ikke når |
| `403` | `api_not_available` | Operasjonen er `x-vantigo-api: never` |
| `403` | `api_key_read_only` | En nøkkel for bare lesing på en operasjon som ikke er en lesing |
| `409` | `api_key_already_rolled` | Rotering av en nøkkel som allerede er rotert |
| `409` | `api_key_revoked` | Rotering av en nøkkel som er tilbakekalt eller utløpt |
| `429` | `rate_limited` | Integrasjonens `rate_limit_per_minute` er brukt opp dette minuttet, til sammen for nøklene (`api`, nedenfor), med `Retry-After` |

En nøkkels `401` har `WWW-Authenticate: Bearer realm="vantigo"`. Å lage og rotere nøkler er i
tillegg holdt til `UserManagement` (nedenfor).

### Hastighetsgrensen for en nøkkelforespørsel

Når `Check` har sluppet en nøkkel gjennom, teller ruteren forespørselen under policyen `api`,
med integrasjonen som nøkkel, integrasjonens `rate_limit_per_minute` (60 til 6 000, standard
600) som grense og et vindu på ett minutt. Alle integrasjonens nøkler deler tellingen. En avvist
nøkkel telles ikke, og grensene per operasjon nedenfor, med adressen som nøkkel, brukes
fortsatt før `Check`. Hvert svar til en nøkkel som er sluppet gjennom, har `RateLimit-Limit`,
`RateLimit-Remaining` og `RateLimit-Reset` (sekunder); en forespørsel over grensen får `429
rate_limited` med `Retry-After`, i kroppen alle hastighetsgrenser skriver.

Tellingen ligger i `platform.rate_limit` som de andre, men en nøkkelforespørsel venter ikke på
den: vinduets første forespørsel registrerer et treff der, og hver replika teller resten i
prosessen, og en tømmer legger dem til den delte raden hvert sekund, enten det kommer flere
forespørsler eller ikke, og leser tilbake det de andre la til, og en gang til når begrenseren
lukkes ved avslutning. En tømming legger bare til i raden for vinduet treffene ble talt i: treff
fra et vindu raden siden har forlatt, droppes. Hver replika ligger derfor høyst om lag ett sekund
av sin egen trafikk etter, og replikaene kan til sammen slippe gjennom opptil ett sekunds
forespørsler mer enn grensen. En replika som stopper uten å avslutte, mister høyst ett sekund av
tellingen.

### Forespørselsloggen

Det en nøkkel gjorde, registreres i `identity.api_requests`: hver forespørsel en nøkkel gjorde
som identitet kunne knytte til den, sluppet gjennom eller avvist — tidspunktet, nøkkelen,
integrasjonen, metoden, `operationId`, statusen, for en avvisning årsaken (`expired`,
`revoked`, `disabled`, `archived`, `network`, `read_only`, `never`, `forbidden` eller
`rate_limited`) og for et svar gjentatt for en `Idempotency-Key` årsaken `idempotent_replay`,
varigheten, klientadressen og sporings-ID-en. En forespørsel med en nøkkel som
ikke passet noen nøkkel, registreres ikke. En kropp, en spørrestreng og verdien til en
stiparameter registreres aldri, siden de kan inneholde personopplysninger; sporings-ID-en finner
forespørselen i serverens spor og logglinjer. Det er her du ser hva en nøkkel gjorde, og hvorfor
den ble avvist: en tilbakekalt nøkkel, en deaktivert eller arkivert integrasjon og en forespørsel
fra utenfor nøkkelens nettverk får alle bare `401 unauthenticated`. Eiere leser
den i integrasjonens fane **Forespørsler**
([API-tilgang](/nb/admin/api-access/#forespørselsloggen)).

En opprettende `POST` sendt med en `Idempotency-Key` gjøres krav på i
`identity.idempotency_keys` før den kjører, for integrasjonen (eller personen, med veien personen
kom inn), operasjonen og nøkkelen, med forespørselen som en HMAC av sammendraget under en nøkkel
avledet av `APP_SECRET`; svaret — status, headere og innhold som én verdi — forsegles med en annen
avledet nøkkel, bundet til raden, og gis igjen til hvert nytt forsøk i 24 timer. Ruteren når
tabellen gjennom identitets `Access`, slik den når forespørselsloggen; arbeideren
`identity.api-keys` sletter utløpte rader hver syklus under en egen lease, uansett hva
`IDEMPOTENCY_ENABLED` sier ([API-tilgang › Prøv på nytt uten å gjøre noe to ganger](/nb/admin/api-access/#prøv-på-nytt-uten-å-gjøre-noe-to-ganger)).
En kundes anonymisering hever et vannmerke i `identity.idempotency_erasure`: et svar lagret før
det gis aldri igjen. Med `IDEMPOTENCY_ENABLED` av gjøres det ikke krav på noe, og svaret på en
forespørsel som sendte en nøkkel til en av disse operasjonene, har
`Idempotency-Key-Ignored: true`.

Ruteren gir hver besvarte forespørsel til identitets registrator, som legger den i kø og aldri
venter. En skriver i API-prosessen skriver køen hvert annet sekund eller per 500 rader, på en
egen tilkobling fra poolen, og en gang til ved avslutning; et krasj kan miste de to siste
sekundene. Når køen er full, fordi databasen er treg eller borte, droppes rader og telles i
metrikken `vantigo.identity.api_requests.dropped` (attributtet `reason`: `queue_full` eller
`write_failed`). Loggen er en driftslogg; revisjonssporet nedenfor er loggen over endringer.

Tabellen er partisjonert per UTC-døgn på `at`, med en DEFAULT-partisjon, så en skriving aldri
feiler fordi en partisjon mangler. Arbeideren `identity.api-keys` lager partisjonene for i dag og
de neste 6 dagene, flytter rader som havnet i DEFAULT, til en partisjon for dagen sin, og sletter
det som er eldre enn de 30 dagene som beholdes, i dag medregnet
([Konfigurasjon](/nb/admin/configuration/#arbeidere)). Hver dag lages i en egen transaksjon som
venter høyst 5 sekunder (`lock_timeout`) på tabellens lås; en dag som ikke får den, logges og
lages ved neste syklus, og varslene sendes uansett. Å lage og slette en dags partisjon er DDL,
som kjøretidsrollen serveren kobler til som, ikke får kjøre: arbeideren kaller to funksjoner som
kjører som skjemaets eier, og kjøretidsrollen trenger `EXECUTE` på dem
([Databaseroller](/nb/admin/installation/#databaseroller)). Tabellen har ingen
fremmednøkkel til `api_keys`: en nøkkels rad slettes 90 dager etter at den utløp, og loggradene
eldes ut av seg selv.

### Tilkoblede apper

Mens `OAUTH_ENABLED` er på, som er standard, kan en integrasjon også nås gjennom en
**tilkobling**: en MCP-klient eller app en eier godkjente ved å logge inn, som
viser et OAuth-tilgangstoken, `Authorization: Bearer vta_…`, i stedet for en nøkkel
([OAuth connections](/en/reference/oauth/)). Tokenet vurderes som en nøkkel — aldri med en
øktinformasjonskapsel ved siden av, gjennom de samme rollene, merkene og hastighetsgrensen —
med tilkoblingens tilstand der nøkkelens ville blitt lest: om den er tilbakekalt eller utløpt,
og om den ble godkjent for bare lesing (`403 insufficient_scope`). En tilkobling har ingen
begrensning og ingen nettverk.

En tilkobling avhenger også av personen som godkjente den. Hver forespørsel kontrollerer at hen
er en person, ikke deaktivert, ikke ventende, **eier** nå, og, mens SCIM er på, ikke deaktivert
av katalogen — uten unntak for eiere, og med passordsperre ignorert, så ingen kan avslutte en
eiers tilkoblinger ved å skrive feil passord. Å deaktivere eller slette den personen, eller å ta
fra hen eierrollen under **Brukere**, tilbakekaller tilkoblingene i samme transaksjon
(`authorizer_removed`); en endring som når hen på en annen måte, for eksempel en
gruppekobling, gjør at tilkoblingen avvises med en gang og vises som inaktiv til en eier
tilbakekaller den.

En eier godkjenner en tilkobling på samtykkesiden, `/oauth/authorize`, som klienten sender
nettleseren til ([API-tilgang › Koble til ved å logge inn](/nb/admin/api-access/#koble-til-ved-å-logge-inn)).
Øktinformasjonskapselen er `SameSite=Strict`, så den følger ikke med den navigeringen, men
sidens egne forespørsler går til samme opprinnelse og har den med. Uten økt tar siden vare på
adressen sin i fanens `sessionStorage` (`oauth.return`) og går til innlogging; etter enhver
innlogging — passord, tofaktor eller passnøkkel, eller OIDC — går applikasjonen tilbake dit
ved den første siden den laster. Bare den sidens adresse, yngre enn ti minutter, følges, og
ingen URL har en tilbake-til-adresse, så returen kan ikke sende noen andre steder. En eier som
holdes ved MFA-registrering, enten av innloggingen eller av samtykkesiden, sendes i stedet til
**Innstillinger → Sikkerhet**; oppføringen venter der, med de ti minuttene startet på nytt mens
siden holder eieren, og når autentiseringsappen er på, tar **Fortsett til appens forespørsel**
under gjenopprettingskodene den og laster samtykkesiden. Ingenting navigerer bort fra kodene av
seg selv.

### Hva som revideres for integrasjoner

`integration.created`, `integration.updated`, `integration.roles_changed`,
`integration.disabled`, `integration.enabled`, `integration.archived`, `api_key.created`,
`api_key.rolled` og `api_key.revoked`, hver i endringens egen transaksjon med eieren som
handlet og om hen brukte MFA, og `api_key.expired`, som arbeideren `identity.api-keys` skriver
én gang per nøkkel som `system:api-keys`. Før og etter har navn, roller, begrensningen, bare
lesing, nettverkene og utløpet, aldri en nøkkels hash eller hemmelighet; målet er
integrasjonens bruker. En nøkkels hemmelighet logges aldri, står aldri i en feil, en sporing
eller revisjonssporet: den finnes bare i svaret som oppretter eller roterer den, og det sendes
med `Cache-Control: no-store`. En tilkobling revideres som `connection.authorized` når klienten
bytter inn koden sin, og som `connection.revoked` med årsaken når den avsluttes; ingen token,
kode eller verifikator registreres noen gang.

## Hastighetsbegrensninger

Autentiseringsendepunktene er hastighetsbegrenset av en begrenser med faste vinduer,
der tellerne ligger i PostgreSQL (`platform.rate_limit`), slik at en grense holder
**på tvers av replikaer og omstarter** og ikke per prosess. Grensen anvendes før
tilgangskontrollen, unntatt `api`, som teller en nøkkel som er sluppet gjennom.

| Policy | Grense | Gjelder for |
| --- | --- | --- |
| `Login` | 100 / minutt | `POST /login` |
| `login-attempts` | 10 / minutt | Mislykkede passord for én e-postadresse fra én adresse, nøkkel `EMAIL\|ip`; svarer uten `Retry-After` |
| `Bootstrap` | 20 / minutt | `POST /bootstrap` |
| `Mfa` | 20 / 5 minutter | 2FA-steget, MFA-administrasjon og registrering av passnøkkel |
| `PasskeyLogin` | 30 / 5 minutter | Innlogging med passnøkkel |
| `PasswordRecovery` | 10 / 15 minutter | Forespørsel om gjenoppretting, tilbakestilling og endring av kontopassord |
| `Invitations` | 30 / minutt | Eiers administrasjon av invitasjoner |
| `InvitationAcceptance` | 20 / minutt | Validering og aksept av invitasjon |
| `UserManagement` | 30 / minutt | Eiers brukeradministrasjon, å ta inn brukere under Ansatte, ansattrollene og å lage eller rotere en API-nøkkel |
| `OAuthConsent` | 20 / minutt | Forhåndsvisning og godkjenning av OAuth-autorisasjonsforespørsler, per person, telt av operasjonene selv; hver kan hente en klients metadatadokument |
| `OAuthToken` | 120 / minutt | OAuth-token-endepunktet, `POST /api/oauth/token`, per adresse |
| `api` | Integrasjonens `rate_limit_per_minute` / minutt | Hver forespørsel en API-nøkkel slippes gjennom for, med integrasjonen som nøkkel, etter tilgangskontrollen ([over](#hastighetsgrensen-for-en-nøkkelforespørsel)) |
| `OwnerAvatarRead` | 300 / minutt | Lesing av eieres avatarer |
| `StationPairing` | 10 / 15 minutter | Tilkobling av en nettbrettstasjon med en kode |
| `StationPairingGlobal` | 60 / time | Tilkoblingsforsøk i hele installasjonen, uansett adresse |
| `StationOperatorSignIn` | 120 / minutt | Operatørpålogginger fra én adresse, før noe arbeid (nettbrettene på et anlegg kan dele adresse) |
| `station-operator-attempts` | 30 / 5 minutter | Operatørpålogginger én nettbrettstasjon kontrollerer, mislykket eller ikke, nøkkel nettbrettstasjonen; tas før PIN-koden kontrolleres; svarer uten `Retry-After` |
| `station-operator-sign-in` | 10 feil / 5 minutter | Mislykkede operatørpålogginger på én nettbrettstasjon, nøkkel nettbrettstasjonen; svarer uten `Retry-After` |
| `BadgeEnrolment` | 60 / 15 minutter | Registrering av kort |

Alle policyer unntatt `login-attempts`, `StationPairingGlobal`, `station-operator-attempts`,
`station-operator-sign-in` og `api` bruker klientadressen som nøkkel, og det er
derfor `TRUSTED_PROXY_HOPS` og `TRUSTED_PROXY_CIDRS` betyr noe bak en proxy: setter du
dem feil, deler alle forespørsler én bøtte, eller en klient velger sin egen.

## Merkevarer

Identitet lagrer arbeidsområdets merkevarer: tabellene `identity.brands`, `identity.brand_logos` og
`identity.brand_rules` (med revisjonen til regellisten), en persons eget valg som
`identity.users.preferred_brand_id`, og tillatelsen `identity:brands` («Administrer merkevare», i kategorien
Administrasjon, **kan delegeres**; en Owner har den implisitt og ingen API-nøkkel har den noen
gang). Den lar en person opprette og redigere merkevaren, laste opp logoene, publisere den og
forhåndsvise den; den styrer ikke lesing av egen merkevare, som alle innloggede kan. Hvordan en
merkevare redigeres og hva som sjekkes, og reglene som tildeler merkevarer til folk, står i
[Merkevare](/nb/admin/branding/).

Påloggingssiden kan vise merkevaren til et e-postdomene før noen er innlogget: nettleseren sender
domenet (aldri adressen) til `GET /api/v1/identity/brand/public?domain=`, som svarer med merkevaren
en administrator har koblet til det med en e-postdomeneregel, ellers standardmerkevaren, enten det
finnes kontoer på domenet eller ikke. Hva det avslører, og loggene og grensene, står i
[Innlogging etter e-postdomene](/nb/admin/branding/#innlogging-etter-e-postdomene). Den samme
domenetabellen er det SSO-oppdagelse etter e-postdomene senere ville bruke; ingenting ruter
innlogging etter den ennå.

En persons merkevare er den første av: deres eget valg, så lenge det er en av merkevarene til
reglene som treffer dem; merkevaren til den første regelen som treffer, i listens rekkefølge (et
e-postdomene lik domenet i adressen deres, medlemskap i en aktiv tilgangsgruppe regnet slik
rollekoblingen regner, eller et ansettelsesforhold i kraft i dag under en juridisk enhet i Staff);
standardmerkevaren. Et valg er en preferanse som fargeskjemaet og består når profilen endres; å
slette eller arkivere merkevaren nullstiller det. Å fjerne en bruker fjerner raden og valget med den.

| Operasjon | Tilgang |
| --- | --- |
| `GET /api/v1/identity/brand` (den innloggedes merkevare med merkevarene de kan velge mellom, `?preview={brandId}` for et utkast), `PUT /api/v1/identity/account/brand` (deres eget valg, `409 brand_not_candidate`) | en økt; en forhåndsvisning krever `identity:brands` |
| `GET /api/v1/identity/brand/public`, `GET /api/v1/identity/brand.css`, `GET /api/v1/identity/brand-assets/{sha256}.{png\|jpg}` | anonym (`brand.css` leser øktinformasjonskapselen når det finnes en); begrenset per adresse |
| `GET`/`POST /brands`, `GET`/`PUT`/`DELETE /brands/{id}`, `POST /brands/{id}/publish`, `/discard-draft`, `/duplicate`, `/archive`, `/restore`, `/make-default`, `PUT`/`DELETE`/`GET /brands/{id}/logos/{slot}` | `identity:brands` |
| `GET`/`PUT /brand-rules` (hele den ordnede listen, `If-Match`), `GET /brand-rule-targets`, `GET /brands/resolution?userId=` eller `?email=` | `identity:brands`; oppslaget legger til en persons grupper og juridiske enheter bare for en som også har `staff:view` mens Staff er på |

Hver skriving revideres i transaksjonen som gjør den, som `brand.created`, `brand.updated`,
`brand.published`, `brand.draft_discarded`, `brand.archived`, `brand.restored`, `brand.deleted`, `brand.default_changed`,
`brand.logo_set`, `brand.logo_removed` og `brand_rules.changed` (listen før og etter), med navn,
versjoner og revisjoner og aldri byte av en logo. En persons eget valg revideres ikke. Hva merkevare-endepunktene sender bufres med omhu: et svar til en innlogget person (`brand`, og `brand.css` med øktcookie) er `private, no-store`, så en delt hurtigbuffer eller et CDN som ignorerer `Vary` aldri beholder én persons merkevare; den anonyme `brand.css` og `brand/public` er offentlige i 60 sekunder (`brand/public?domain=`, 300 sekunder, 30 forespørsler i minuttet per adresse), og en publisert logo er uforanderlig og svarer på en gjentatt forespørsel med `ETag` med `304`, uten lesing fra objektlageret. Tellerne
`vantigo.identity.brand.css_requests`, `.public_lookups`, `.publishes`, `.imports`, `.rule_changes`,
`.choices` og `.entity_reads` eksporteres sammen med de andre målingene.

Sanntidstemaene `identity.brand` (alle innloggede) og `identity.brand:{userId}` (bare den personen)
ber åpne økter hente merkevaren sin på nytt; hendelsene bærer ingen data. Det Staff svarer om en
persons juridiske enheter, holdes i minnet i 30 sekunder per prosess.

## Nettbrettstasjoner i verkstedet

En **nettbrettstasjon** er et delt nettbrett i verkstedet (Produksjon, fase 2). Den er en registrert
**enhet**, aldri en person: med informasjonskapselen alene kan den bare vise hvem som kan
logge på, logge operatører på og av, og lytte etter direkteoppdateringer for sine egne
arbeidsstasjoner. Hver modulforespørsel den gjør er en **operatørs** — en person som logget
på nettbrettstasjonen med PIN-kode eller kort — og når bare verkstedet i Produksjon. Nettbrettstasjonene står
under **Administrer arbeidsområde → Nettbrettstasjoner** når Produksjon er slått på; siden og
endepunktene krever `identity:manage`.

### Registrer og koble til en nettbrettstasjon

1. Under **Administrer arbeidsområde → Nettbrettstasjoner** velger du **Registrer en nettbrettstasjon**: et
   navn, tidsavbruddet ved inaktivitet (5 minutter som standard, 1 til 60), om et kort også
   krever eierens PIN-kode, en valgfri liste over tillatte nettverk og, for den som har
   `manufacturing:boms-manage`, arbeidsstasjonene den betjener (uten den tillatelsen vises
   feltet, men kan ikke endres). Revideres som `station_registered`. Kan ikke
   arbeidsstasjonene lagres, lagres nettbrettstasjonen likevel og koden vises; siden sier at
   arbeidsstasjonene ikke ble lagret, og de settes ved å redigere nettbrettstasjonen.
2. Svaret er en **koblingskode**: åtte tegn i Crockford base32, gyldig i **15 minutter**,
   vist én gang og lagret bare som en SHA-256-hash.
3. Åpne `/station` under `APP_URL` på nettbrettet og skriv inn koden. Tilkoblingen bruker
   den opp, lager et 256-biters nettbrettstasjonstoken, lagrer hashen og setter informasjonskapselen
   `vantigo.station` i **90 dager**. Tilkobling er hastighetsbegrenset per adresse
   (`StationPairing`) og for hele installasjonen (`StationPairingGlobal`). En kode som
   prøves fra en adresse utenfor nettbrettstasjonens [tillatte nettverk](#tillatte-nettverk), avvises
   som en ugyldig kode. Revideres som `station_paired`; hvert avvist forsøk revideres som
   `station_pairing_failed` med adressen det kom fra.
4. **En nettleser er en nettbrettstasjon eller en persons, aldri begge.** Er noen logget inn i
   Vantigo i nettleseren som kobles til, avsluttes den økten og informasjonskapselen
   fjernes i samme svar (revidert som `station_session_signed_out`). Logger en person seg
   senere inn på nettbrettet, avviser nettbrettstasjonen hver forespørsel med
   `409 station_has_session`, og siden ber dem logge ut: til de gjør det, er nettbrettet
   deres nettleser.

Etter 90 dager svarer nettbrettstasjonen `station_unknown` og viser tilkoblingsskjemaet igjen: velg
**Ny koblingskode** på nettbrettstasjonens rad og koble den til på nytt (revidert som
`station_repaired`). En ny kode erstatter tokenet, så den nettleseren som hadde det gamle,
er ikke lenger nettbrettstasjonen: forespørslene derfra er `401 station_unknown`, og
direktekoblingen lukkes ved neste minutts kontroll. Til den nye koden er brukt, er en nettbrettstasjon i bruk fortsatt
**Tilkoblet**, merket **Ny kode venter**: tokenet virker til koden erstatter det.

### Endre en nettbrettstasjon

**Rediger** på nettbrettstasjonens rad endrer navn, tidsavbrudd ved inaktivitet, kortregel, tillatte
nettverk og arbeidsstasjoner. Hver endring revideres som `station_changed` med
innstillingene før og etter; endrede tillatte nettverk revideres også som
`station_networks_changed`. Kan ikke nettbrettstasjonens arbeidsstasjoner leses når skjemaet åpnes,
sperres lagring i stedet for å ta dem for ingen. En endring av arbeidsstasjonene registreres
av Produksjon med hvem som gjorde den (se
[referansen for Produksjon](/en/reference/manufacturing/#the-stations-work-centers)).

**Å slå av *Krev PIN-kode sammen med kort*** — på en ny eller en eksisterende nettbrettstasjon —
krever det nåværende passordet ditt med mindre du logget inn for under ti minutter siden
(ellers `403 reauthentication_required`), og alle som har `identity:manage`, får e-post om at
nettbrettstasjonen nå godtar et kort alene.

### Tilbakekall en nettbrettstasjon

**Tilbakekall** fjerner nettbrettstasjonens token og en eventuell kode og avslutter alle
operatørøkter på den i én transaksjon (revidert som `station_revoked`). Den aller neste
forespørselen med den gamle informasjonskapselen er `401 station_unknown`, og nettbrettstasjonens
direktekobling lukkes ved neste kontroll hvert minutt. Tidsregistreringer som står åpne,
fortsetter: en arbeidsleder retter dem som alle andre. En tilbakekalt nettbrettstasjon tas i bruk
igjen med en ny koblingskode.

### Tillatte nettverk

**Tillatte nettverk** binder en nettbrettstasjon til adressene den kan brukes fra: én adresse eller
ett CIDR-nettverk per linje (`192.168.10.0/24`), høyst 50. Hver nettbrettstasjonsforespørsel fra en
annen adresse er `station_unknown`, tilkobling derfra avvises, og nettbrettstasjonens direktekobling
lukkes ved neste kontroll hvert minutt når adressen den koblet til fra ikke lenger er på
listen. Adressen er klientens slik hastighetsbegrenseren
leser den bak proxyen, så `TRUSTED_PROXY_HOPS` og `TRUSTED_PROXY_CIDRS` må være riktige før
en slik liste betyr noe. En endring revideres som `station_networks_changed`.

### PIN-koder og kort

- **En PIN-kode** er seks sifre, satt av personen selv under **Innstillinger → Sikkerhet →
  PIN-kode for nettbrettstasjoner** med nåværende passord eller innen ti minutter etter innlogging.
  Ett siffer gjentatt og stigende eller synkende rekker (`123456`) avvises. Den hashes med
  **argon2id med passordparametrene over en HMAC-SHA-256 av PIN-koden** under en nøkkel
  utledet fra `APP_SECRET` (en *pepper*), slik at tabellen alene ikke kan gjennomsøkes over
  PIN-kodens million verdier. En administrator kan **fjerne** en PIN-kode på brukerens side,
  aldri sette eller lese den. Revideres som `pin_set`, `pin_disabled` (personen) og
  `pin_cleared` (en administrator).
- **Et kort** er koden en kortleser som skriver som et tastatur, sender. En administrator
  registrerer det ved å skanne kortet inn i feltet på brukerens side, bare for en person som
  har `manufacturing:shop-floor`, og med sitt eget nåværende passord med mindre de logget inn
  for under ti minutter siden. Det lagres som en HMAC under en egen nøkkel utledet fra
  `APP_SECRET`, unik per person. Et kort som ikke kan registreres, gir ett
  `409 badge_unavailable` som ikke sier hvem det tilhører. Personen får e-post om at et kort
  ble registrert for dem. Registrering er hastighetsbegrenset per adresse (`BadgeEnrolment`).
  Revideres som `badge_enrolled` og `badge_cleared`.
- **Et feil nåværende passord** gitt for å sette en PIN-kode, registrere et kort eller la en
  nettbrettstasjon godta et kort alene teller på `login-attempts`, med kontoen som nøkkel i stedet for
  en e-postadresse og en adresse: ti feil på et minutt, og det neste er `429`.
- **En PIN-kode eller et kort som settes eller fjernes** — av personen eller en
  administrator — avslutter personens operatørøkter på alle nettbrettstasjoner med en gang og
  nullstiller de mislykkede påloggingene deres overalt.
- **Et kort krever også PIN-koden som standard** (*Krev PIN-kode sammen med kort*), så et
  funnet kort er ikke nok. Slås det av, logger et kort alene eieren på den nettbrettstasjonen — bare
  egnet for en kortterminal i et kontrollert område.
- Ingen av dem er noen gang en innloggingslegitimasjon: innlogging, MFA, passnøkler og
  enkel pålogging leser dem aldri.
- **Nøkkelversjon og ny registrering.** Hver PIN-kode og hvert kort lagres med versjonen av
  den utledede nøkkelen det ble laget under. En eldre versjon kontrolleres aldri som riktig;
  brukerens side viser den som **Må registreres på nytt**, og personens **Innstillinger →
  Sikkerhet** ber dem sette PIN-koden på nytt. Roteres `APP_SECRET`, blir alle PIN-koder og
  kort ubrukelige uten det merket: etter en rotasjon setter personene PIN-kodene sine på
  nytt, og kortene registreres på nytt.

### Operatørpålogging, ventetid og varsler

De som kan logge på, er alle aktive personer med `manufacturing:shop-floor` som har en
PIN-kode eller et kort; nettbrettstasjonen viser navn og initialer og ikke noe mer.

- **Tretti pålogginger på fem minutter, og ti mislykkede,** stenger nettbrettstasjonen for pålogging
  resten av vinduet (`429`, uten `Retry-After`). De tretti telles før PIN-koden
  kontrolleres, så uansett hvor mange forsøk som kommer samtidig, kontrolleres ikke flere
  enn tretti.
- **Én om gangen per person:** forsøk for én person på én nettbrettstasjon tas etter tur, så hvert
  forsøk ser ventetiden det forrige etterlot. Serveren kontrollerer høyst seks PIN-koder
  samtidig; et forsøk som ikke får plass innen to sekunder, er `429`.
- **Økende ventetid per (nettbrettstasjon, person), aldri en utestengning:** fra den femte feilen
  på rad for én person på én nettbrettstasjon venter neste forsøk 30 sekunder, doblet for hver
  videre feil opp til 15 minutter. Et forsøk før det avvises uten å bli kontrollert, og
  teller ikke på noen av nettbrettstasjonens grenser. Et vellykket forsøk nullstiller det, en rekke
  der siste feil er en time gammel begynner på nytt, og samme person på en annen nettbrettstasjon
  bremses ikke. Ingen ved et nettbrett kan stenge en kollega ute fra verkstedet.
- **Nullstill en persons ventetid:** nettbrettstasjonens rad viser personene med en rekke feil der;
  **Nullstill** fjerner én med en gang (revidert som `operator_backoff_reset`).
- Alle feil gir det samme `401 operator_sign_in_failed`, og PIN-koden kontrolleres mot en
  fast hash for en ukjent person og en uten PIN-kode, med de samme oppslagene for en person
  som ikke finnes, slik at tiden ikke skiller dem bedre enn svaret gjør. Revideres som
  `operator_sign_in_failed` med nettbrettstasjonen og personen som ble valgt, aldri PIN-koden.
  Forsøk som avvises mens en person har ventetid, revideres også, men bare de fem første i
  løpet av et kvarter per nettbrettstasjon og person.
- **Varsel:** hver tiende feil på rad for én person, og når nettbrettstasjonens grense nås, skrives
  `operator_backoff` til revisjonsloggen, og de som har `identity:manage`, får e-post
  gjennom systemets e-post — **høyst én gang i timen per nettbrettstasjon**. Nettbrettstasjonslisten merker
  nettbrettstasjonen.
- Høyst **ti** operatører er pålogget en nettbrettstasjon samtidig (`too_many_operators`); logger
  noen som allerede er pålogget, på igjen, erstattes økten deres.

### Operatørøkter og hva de når

En operatørs forespørsler har nettbrettstasjonens informasjonskapsel og `Authorization: Station
<token>`; siden holder tokenet bare i minnet, så en ny innlasting ber operatørene logge på
igjen. En økt avsluttes, med sin årsak:

| Årsak | Når |
| --- | --- |
| `switched_out` | **Logg av** på nettbrettstasjonen (med nettbrettstasjonens informasjonskapsel alene, så en brikke kan lukkes etter en innlasting) |
| `ended_by_admin` | **Avslutt** ved operatøren på nettbrettstasjonens rad under Administrer arbeidsområde → Nettbrettstasjoner |
| `idle` | Nettbrettstasjonens **tidsavbrudd ved inaktivitet** gikk, målt med serverens klokke, uten en forespørsel med operatørens token |
| `expired` | **12 timer** etter påloggingen, uansett aktivitet |
| `user_inactive` | Personen kan ikke lenger handle (deaktivert, ventende, deaktivert av katalogen, slettet eller slettet for godt) eller har ikke lenger `manufacturing:shop-floor` — oppdaget ved neste forespørsel, også en lesing |
| `credentials_changed` | Personens PIN-kode eller kort ble satt eller fjernet |
| `signed_out` | Personens økter ble logget ut: tilbakestilling eller endring av passord, utlogging overalt, deaktivering |
| `revoked`, `replaced` | Nettbrettstasjonen ble tilbakekalt eller koblet til på nytt, eller samme person logget på igjen her |

Hver avslutning revideres som `operator_signed_out` med årsaken — også de serveren finner
når neste pålogging rydder nettbrettstasjonen. Et token kopiert til en annen nettbrettstasjons nettleser er
`401 operator_session_ended`. Nettbrettstasjonssidens varsel om inaktivitet følger den siste
besvarte forespørselen for operatøren; direkteoppdateringer henter på nytt med den aktive
operatørens token, så en nettbrettstasjon som viser endringer holder den operatøren pålogget, og et
trykk på skjermen nær tidsavbruddet sender en forespørsel som også gjør det.

### Hvem kan handle som hvem ved et nettbrett

Hver operatør som er pålogget en nettbrettstasjon, har en brikke i linjen, og **den som står ved
nettbrettet, kan trykke på hvilken som helst brikke og handle som den personen** til de
logges av eller tidsavbruddet går. PIN-koden viser hvem som logget på, ikke hvem som står ved
skjermen etterpå. Hold tidsavbruddet **kort** — noen få minutter — på nettbrettstasjoner folk går fra,
be operatørene logge av når de går, og bruk **Avslutt** på nettbrettstasjonens rad for å logge noen av
fra din egen pult.

Det en operatør kan gjøre, begrenses på tre måter:

- **Bare operasjoner merket for nettbrettstasjoner.** Ruteren svarer en nettbrettstasjons operatør bare for
  operasjoner der kontrakten har `x-vantigo-station: allowed` (verkstedet i Produksjon);
  enhver annen operasjon er `403 station_scope`. En tilgangskontroll gjort utenfor
  ruteren — en egen handler, et plattformendepunkt, dokumentasjonen — behandler
  nettbrettstasjonslegitimasjon som ingen anroper i det hele tatt.
- **Bare verkstedets tillatelser.** Operatørens tillatelser snittes med
  `manufacturing:access` og `manufacturing:shop-floor`: en eier på en nettbrettstasjon har de to og
  ikke noe mer, og ingen kostnader vises. En operatør må ha **begge** for hver forespørsel,
  også lesinger: en person hvis rolle mister `manufacturing:shop-floor`, logges av ved neste
  forespørsel.
- **Bare nettbrettstasjonens arbeidsstasjoner**, som Produksjon kontrollerer ved hver forespørsel.

### Forespørsler på tvers av nettsteder

Nettbrettstasjonens informasjonskapsel er `SameSite=Strict`, og operatørforespørsler har tokenet i
en header et skjema fra et annet nettsted ikke kan sende, så nettbrettstasjoner trenger ikke noe
CSRF-token. Endepunktene som tar informasjonskapselen alene (pålogging, avlogging,
tilkobling), er POST-forespørsler som avvises på tvers av nettsteder av den samme
`CrossOriginProtection` som alle andre usikre forespørsler; direktekoblingens håndtrykk
kontrollerer opprinnelsen slik det gjør for en person.

### Hva som revideres

`station_registered`, `station_paired`, `station_pairing_failed`, `station_repaired`,
`station_revoked`, `station_changed`, `station_networks_changed`,
`station_session_signed_out`, `pin_set`, `pin_disabled`, `pin_cleared`, `badge_enrolled`,
`badge_cleared`, `operator_signed_in`, `operator_sign_in_failed`, `operator_backoff`,
`operator_backoff_reset` og `operator_signed_out` (med årsaken), hver i
autorisasjonsrevisjonsloggen ved siden av endringen den beskriver.

Sletting eller sletting for godt av en bruker sletter PIN-kode og kort og avslutter
operatørøktene; øktenes rader blir stående som nettbrettstasjonenes historikk, uten token og uten
brukeren. En slettet brukers økter beholder navnet de hadde; en bruker slettet for godt får
navnet erstattet med `[erased]`.

## URL-er for invitasjon og gjenoppretting

Frontend-rutene er `/invitations/accept?token=…`, `/forgot-password` og
`/password-reset?email=…&token=…`.

Lenker som sendes på e-post utledes som standard fra `APP_URL` pluss `APP_BASE_PATH`,
så det er vanligvis nok å sette den offentlige opprinnelsen:

```text
APP_URL=https://vantigo.example.com
# gir https://vantigo.example.com/invitations/accept?token=...
# og  https://vantigo.example.com/password-reset?email=...&token=...
```

Når de utsendte lenkene må være annerledes, setter du malene eksplisitt. Hver av dem
må inneholde plassholderne sine ordrett, ellers feiler oppstarten:

```text
INVITATION_ACCEPT_URL=https://vantigo.example.com/invitations/accept?token={token}
PASSWORD_RESET_URL=https://vantigo.example.com/password-reset?email={email}&token={token}
```

`APP_URL` må bare være en opprinnelse — skjema, vert og valgfri port, ingen sti,
spørring eller legitimasjon; et stiprefiks hører hjemme i `APP_BASE_PATH`. `{email}` og
`{token}` URL-kodes av serveren. Ikke legg tokener i kildekontroll.

## E-postlevering

`MAIL_DRIVER` er `smtp` (en SMTP-tjener), `cloudflare` (REST-API-et til Cloudflare Email
Service) eller `log`. `MAIL_DRIVER=log` skriver e-post til applikasjonsloggen i stedet for å sende den. Den er
som standard `log` i utvikling og `smtp` alle andre steder, og **avvises utenfor
utvikling**: invitasjons- og passordtilbakestillingsmeldinger bærer bærerlenker, så å
logge dem noe annet sted er en lekkasje, ikke en funksjon.

For produksjon:

```text
MAIL_DRIVER=smtp
SMTP_HOST=smtp.example.com
SMTP_PORT=587
SMTP_FROM=no-reply@vantigo.example.com
SMTP_USERNAME=<from-secret-store>
SMTP_PASSWORD=<from-secret-store>
SMTP_TLS=starttls
```

`SMTP_HOST` og en gyldig `SMTP_FROM`-adresse kreves for SMTP-driveren.
`SMTP_TLS` er `starttls` (standard), `implicit` eller `none` — operatørens valg; se
[transportsikkerhet](/nb/admin/transport-security/) for hva `none` koster.
STARTTLS er obligatorisk, ikke opportunistisk — en server som ikke tilbyr TLS gir en
feil, ikke en levering i klartekst. `SMTP_USERNAME` er valgfri for servere som ikke
trenger autentisering.

SMTP-mål slås opp og kontrolleres før socketen åpnes: private, loopback-, link-local-,
carrier-grade-NAT- og sky-metadata-adresser avvises, og tilkoblingen gjøres til
adressen som ble kontrollert, ikke et nytt oppslag. Se
[transportsikkerhet](/nb/admin/transport-security/) for regelen og nødutgangen dens. Et
mål som bare nås gjennom DNS64 på det lokale prefikset `64:ff9b:1::/48` avvises uten
videre (det finnes ingen fast forskyvning å dekode en innebygd adresse fra); en
resolver på det velkjente prefikset `64:ff9b::/96` fungerer som normalt.

Dette er **systempostboksen**: identitetens invitasjoner og passordtilbakestillinger,
Ansattes meldinger og meldingen Kalender sender en kollega på en avtale, gjennom
identitetsmodulen, på adressen identitetsmodulen har. Den skriver til tenantens **egne
ansatte** og til ingen andre. **E-post til kunder bruker aldri disse innstillingene.**
Fakturaers dokumenter og purrebrev, og Kalenders invitasjoner til folk utenfor bedriften,
går ut fra en Kommunikasjon-kanal en eier har valgt — i fakturainnstillingene og i
kalenderinnstillingene —, og sendes ikke i det hele tatt mens innstillingen er avslått,
uansett hva `MAIL_DRIVER` er
([Fakturaer](/en/reference/invoices/#the-sending-channel),
[Kalender](/nb/admin/calendar/#invitasjoner-til-folk-utenfor-bedriften)). En invitasjon
Gmail skal legge i mottakerens kalender, trenger at kanalens domene består SPF, DKIM og
DMARC.

Kommunikasjons postkasselegitimasjon per kanal er noe helt annet — den konfigureres
gjennom Kommunikasjons-API-et og forsegles i hvile, aldri via miljøvariabler — og en kanal
uten den er **Utilgjengelig**, ikke en kanal som faller tilbake på denne konfigurasjonen.
Se [Kommunikasjon](/en/reference/communications/).

### Cloudflare Email Service

`MAIL_DRIVER=cloudflare` sender systempostboksens e-post gjennom
[Cloudflare Email Service](https://developers.cloudflare.com/email-service/api/send-emails/rest-api/)
i stedet for en SMTP-tjener: én HTTPS-`POST` til
`https://api.cloudflare.com/client/v4/accounts/<konto>/email/sending/send` per e-post.
Ingen `SMTP_*`-innstilling leses.

```text
MAIL_DRIVER=cloudflare
CLOUDFLARE_EMAIL_ACCOUNT_ID=0123456789abcdef0123456789abcdef
CLOUDFLARE_EMAIL_API_TOKEN=<fra-hemmelighetslageret>
CLOUDFLARE_EMAIL_FROM=no-reply@vantigo.example.com
```

Før første sending:

1. I Cloudflare-dashbordet legger du til avsenderdomenet under **Email** › **Email
   Sending**, og lar det legge inn SPF-, DKIM- og DMARC-postene.
2. Opprett et API-token med Email Sending-rettigheten til å sende for den kontoen.
3. Sett de fire variablene og start på nytt. `CLOUDFLARE_EMAIL_ACCOUNT_ID` er
   konto-ID-en på 32 tegn; `CLOUDFLARE_EMAIL_FROM` er en ren adresse på det tilføyde
   domenet, og avvises ved oppstart i formen `Navn <adresse>`. Alle de tre
   `CLOUDFLARE_EMAIL_*`-innstillingene er påkrevd.

For å kontrollere: send deg selv en tilbakestilling av passord fra innloggingssiden. En
avvist sending logges med HTTP-statusen og Cloudflares feilkode, aldri tokenet eller
meldingen: `401`/`403` (`email.sending.error.authentication.*`) er tokenet eller
rettigheten, `403 email.sending.error.email.sending_disabled` domenet, `429
email.sending.error.throttled` kontoens daglige kvote. En mottaker Cloudflare melder som
permanent avvist (bounce), gjør også at sendingen feiler; en som settes i kø, lykkes.

Driveren bærer det systempostboksen sender — mottakerne, begge tekstene, vedlegg,
trådhodene — og et innebygd bilde som en HTML-tekst viser til med `cid:` (som en
fakturas logo), sendt med disposition `inline` og sin `content_id`. Den avviser, før
noen forespørsel, en e-post med flere enn 50 mottakere eller en kalenderdel. Cloudflare
setter `Message-ID` selv.
Omdirigeringer følges ikke, og tilkoblingen går gjennom den samme kontrollen mot private
mål som SMTP. Tokenet sladdes overalt der konfigurasjonen skrives ut.

## Nøkkelmateriale

`APP_SECRET` er nøkkelmaterialet for hele prosessen: minst 32 byte, som hver nøkkel
prosessen bruker utledes fra med HKDF-SHA256 — én utledet nøkkel per formål — og brukes
som AES-256-GCM (CSRF- og informasjonskapselforsegling, OIDC-state, kryptering av
TOTP-hemmeligheter, OIDC-klienthemmeligheten, kanalpassord i Kommunikasjon) eller som en
HMAC-nøkkel (nettbrettstasjonenes PIN-pepper og kortkoder).
Formålsstrengen bindes inn som ekstra autentiserte data, slik at en verdi forseglet for
ett formål ikke kan åpnes under et annet, og en nøkkel-id-byte gir rom for et
framtidig rotasjonsopplegg.

**Det finnes ingen lagret nøkkelring, ingen nøkkelinnpakkingstjeneste og ikke noe
eksternt nøkkelhvelv.** Ingenting trenger klargjøring utover selve variabelen. To
konsekvenser betyr noe i drift:

- **Alle replikaer må dele samme `APP_SECRET`** (og samme database), ellers kan ikke
  økter utstedt av én replika leses av en annen.
- **Å miste eller rotere den tilsvarer å miste en signeringsnøkkel**: hver åpen økt,
  hver pågående OIDC-flyt, hver lagret TOTP-hemmelighet, den forseglede
  OIDC-klienthemmeligheten og hver forseglet kanallegitimasjon blir umulig å
  gjenopprette. Roter bare med en migreringsplan, og lagre klienthemmeligheten på
  kortet Single sign-on igjen etterpå.

## Konfigurasjonsreferanse

Feltkommentarene i `config.go` er fortsatt autoritative; denne tabellen er
operatørsammendraget. Boolske verdier er strenge `0`/`1`-brytere — alt annet gjør at
oppstarten feiler.

### Applikasjon

| Variabel | Formål | Standard |
| --- | --- | --- |
| `APP_ENV` | `production` eller `development`; bare development lemper på noe | `production` |
| `APP_URL` | Offentlig opprinnelse (skjema + vert [+ port]); ingen sti | **påkrevd** |
| `APP_BASE_PATH` | Stiprefiks på et delt domene, f.eks. `/vantigo` | tom (domenets rot) |
| `PUBLIC_BASE_URL` | `https`-URL-en betalingssiden i Faktura og svarsiden i Kalender kan nås på fra internett: en opprinnelse og `APP_BASE_PATH`, ingenting annet, med et ASCII-vertsnavn (punycode for et internasjonalisert navn) uten avsluttende punktum, og aldri vertsnavnet til `APP_URL` på en annen port; på en egen vert serveres bare den offentlige vertens tillatelsesliste der. Uten den finnes det ingen betalingslenker, og svarlenken i en invitasjon og en persons kalenderadresse (strømmen) står på `APP_URL` ([Den offentlige verten](/nb/admin/payments/#den-offentlige-verten), [Kalender](/nb/admin/calendar/#forutsetninger), [strømmen](/nb/admin/calendar/#kalenderstrømmen-på-den-offentlige-verten)) | ikke satt |
| `PORT` | Lytteport | `8080` |
| `DATABASE_URL` | Kjøretidstilkoblingen, rollen med minst rettigheter | **påkrevd** |
| `MIGRATIONS_DATABASE_URL` | Tilkoblingen `migrate` bruker (eierrollen) | `DATABASE_URL` |
| `SHUTDOWN_TIMEOUT` | Budsjett for å tømme pågående forespørsler og arbeidere | `30s` |
| `LOG_LEVEL` | `debug`, `info`, `warn`, `error` | `info` |
| `MODULES` | Kommaseparert liste over forretningsmoduler som skal betjenes; `planning` krever `projects` og `staff`, `inventory` krever `products`, `orders` krever `products`, `customers` og `invoices`, og `entra` krever `staff` ([Microsoft Entra ID](/nb/admin/entra/), som ikke har noen egen variabel: innstillingene ligger i databasen) | `customers,products,energy,communications,projects,time,expenses,invoices,staff,planning,inventory,orders,calendar,entra` |
| `WORKERS_IN_PROCESS` | Om `api` også kjører bakgrunnsarbeidere i samme prosess — hver aktivert moduls, og plattformens hendelsesutsender `events.dispatch` ([Bakgrunnsjobber og skalering](/nb/admin/installation/#bakgrunnsjobber-og-skalering)) | `1` |

### Hemmeligheter og identitet

| Variabel | Formål | Standard |
| --- | --- | --- |
| `APP_SECRET` | Nøkkelmateriale for hele prosessen, ≥ 32 byte | **påkrevd** |
| `OWNERS_REQUIRE_MFA` | Krev MFA for Owner og SystemAdmin | på utenfor utvikling |
| `OWNERS_ALLOW_INSECURE_NO_MFA` | Lar prosessen starte med den over satt til `0`; slår den ikke av alene | `0` |
| `MFA_ISSUER` | Etikett i autentisator-appen | `Vantigo` |
| `SESSION_IDLE_TIMEOUT` | Standard inaktivitetsvindu | `8h` |
| `SESSION_PRIVILEGED_IDLE_TIMEOUT` | Privilegert inaktivitetsvindu | `2h` |
| `SESSION_ABSOLUTE_LIFETIME` | Standard absolutt grense | `24h` |
| `SESSION_PRIVILEGED_ABSOLUTE_LIFETIME` | Privilegert absolutt grense | `8h` |
| `INVITATION_LIFETIME` | Invitasjonens gyldighet, `24h`–`720h` | `168h` |
| `INVITATION_ACCEPT_URL` | Mal som inneholder `{token}` | utledet fra `APP_URL` + `APP_BASE_PATH` |
| `PASSWORD_RESET_URL` | Mal som inneholder `{email}` og `{token}` | utledet fra `APP_URL` + `APP_BASE_PATH` |
| `BOOTSTRAP_OWNER_EMAIL` | Stenger `/setup`; setter inn den første eieren ved invitasjon på e-post i stedet | ikke satt (`/setup` åpen) |
| `OIDC_WORKLOAD_IDENTITY_TOKEN_DIR` | Katalogen en workload identity-tokenfil lagret på kortet **Single sign-on** må ligge i, en absolutt sti: distribusjonen, ikke eieren, avgrenser hva serveren undersøker og leser på kortets ord ([Workload identity](/nb/admin/sso-scim/#microsoft-entra-id-workload-identity)) | katalogen til `OIDC_WORKLOAD_IDENTITY_TOKEN_FILE`, ellers til `AZURE_FEDERATED_TOKEN_FILE`, ellers `/var/run/secrets/azure/tokens` |

### E-post

| Variabel | Formål | Standard |
| --- | --- | --- |
| `MAIL_DRIVER` | `smtp`, `cloudflare`, eller `log` (bare utvikling) | `log` i utvikling, ellers `smtp` |
| `SMTP_HOST` | SMTP-server | påkrevd for `smtp` |
| `SMTP_PORT` | SMTP-port | `587` |
| `SMTP_FROM` | Avsenderpostkasse | påkrevd for `smtp` |
| `SMTP_USERNAME` / `SMTP_PASSWORD` | Valgfri legitimasjon | ikke satt |
| `SMTP_TLS` | `starttls`, `implicit` eller `none` | `starttls` |
| `CLOUDFLARE_EMAIL_ACCOUNT_ID` | Cloudflare-konto-ID, 32 heksadesimale tegn | påkrevd for `cloudflare` |
| `CLOUDFLARE_EMAIL_API_TOKEN` | API-token med Email Sending-rettigheten til å sende | påkrevd for `cloudflare` |
| `CLOUDFLARE_EMAIL_FROM` | Systempostboksens avsender, på et domene tilføyd Email Sending | påkrevd for `cloudflare` |

### OIDC og SCIM for arbeidsstyrken

**Disse variablene leses for én import, og konfigurerer ikke lenger noe.**
Leverandøren og SCIM-legitimasjonen ligger i `identity.sso_settings` og settes på
[kortet Single sign-on](/nb/admin/sso-scim/#kortet-single-sign-on). Den første
prosessen som betjener API-et og finner den raden aldri skrevet, mens `OIDC_PROVIDER`
eller `SCIM_TOKEN` er satt, importerer disse inn i den, revisjonslogget `sso-settings.imported` med navnene deres; når
raden er skrevet, ignoreres de, og hver som fortsatt er satt, navngis i en advarsel ved
hver oppstart. Denne utgivelsen validerer dem fortsatt ved oppstart, så fjern dem etter
importen; neste utgivelse avviser dem ved oppstart. Se
[Før kortet](/nb/admin/sso-scim/#før-kortet-miljøvariablene).

| Variabel | Importeres som | Standard |
| --- | --- | --- |
| `OIDC_PROVIDER` | `entra` eller `google`; ikke satt forblir OIDC av | ikke satt |
| `OIDC_AUTHORITY` | Nøyaktig utsteder for leverandøren; over 200 tegn importeres leverandøren av | ikke satt |
| `OIDC_CLIENT_ID` | Entra-GUID, eller en `.apps.googleusercontent.com`-klient-ID; over 200 tegn importeres leverandøren av | ikke satt |
| `OIDC_CLIENT_SECRET` | Klienthemmelighet, forseglet | ikke satt |
| `OIDC_WORKLOAD_IDENTITY_TOKEN_FILE` | Absolutt, lesbar assertion-fil (bare Entra), i `OIDC_WORKLOAD_IDENTITY_TOKEN_DIR` når den er satt; over 500 tegn importeres leverandøren av | ikke satt |
| `AZURE_FEDERATED_TOKEN_FILE` | Plattformlevert reserve for den over | ikke satt |
| `OIDC_ALLOWED_DOMAINS` | Kommaseparert liste over rene DNS-navn (bare Google, påkrevd der) | ikke satt |
| `OIDC_DISPLAY_NAME` | Etikett på innloggingsknappen, avkortet til 100 tegn | `Workforce SSO` |
| `SCIM_TOKEN` | SCIM-bærertokenet, beholdt som sammendrag; ikke satt forblir SCIM av | ikke satt |
| `SCIM_PREVIOUS_TOKEN` | Forrige token under en rotasjonsoverlapping, beholdt som sammendrag | ikke satt |
| `SCIM_PREVIOUS_TOKEN_EXPIRES_AT` | Slutten på overlappingen; RFC 3339, i framtiden, ≤ 24h fram | ikke satt |

### Transport, lagring og moduler

| Variabel | Formål | Standard |
| --- | --- | --- |
| `CSP_REPORT_ONLY` | Send CSP-en som report-only | `0` |
| `TRUSTED_PROXY_HOPS` | Antall proxyer foran (0–10) | `0` |
| `TRUSTED_PROXY_CIDRS` | Proxyenes egne adresser, som CIDR-prefikser | ikke satt |
| `STORAGE_PROVIDER` | `fs`, eller ikke satt for lagring som feiler lukket | ikke satt |
| `STORAGE_FS_ROOT` | Absolutt rot for `fs`-driveren | ikke satt |
| `STORAGE_FS_ALLOW_INSECURE_ROOT` | Lemp på rettighetskontrollen av roten (bare utvikling) | `0` |
| `BRREG_BASE_URL` | Opprinnelse for Brønnøysundregistrene | `https://data.brreg.no` |
| `BRREG_TIMEOUT` | Budsjett for ett oppslag, inkludert nye forsøk | `15s` |
| `PEPPOL_LOOKUP_ENABLED` | Av/på-bryter for oppslaget av Peppol EHF-kapasitet | `1` |
| `PEPPOL_SML_ZONE` | SML-sonen en deltakeridentifikator hashes inn i; må være et rent vertsnavn — ingen skjema, sti eller blanktegn | `participant.sml.prod.tech.peppol.org` |
| `PEPPOL_DNS_SERVER` | `host:port` for en resolver som skal brukes i stedet for `/etc/resolv.conf`; porten er påkrevd og må være numerisk | ikke satt |
| `PEPPOL_TIMEOUT` | Budsjett for ett oppslag fra ende til ende (DNS og SMP samlet) | `10s` |
| `INVOICES_EHF_ENABLED` | Av/på-bryter for å sende fakturaer som EHF i Peppol-nettverket; krever også `PEPPOL_LOOKUP_ENABLED=1`, påloggingsdata for aksesspunktet og selgerens Peppol-ID ([E-faktura](/nb/admin/e-invoicing/)) | `1` |
| `INVOICES_STORECOVE_BASE_URL` | Basis-URL for API-et til Storecove-aksesspunktet — en absolutt http- eller https-URL, en avsluttende skråstrek fjernes; pek den på en testvert for en test (Storecoves sandkasse er den samme verten med en sandkassenøkkel) | `https://api.storecove.com/api/v2/` |
| `INVOICES_VIPPS_ENABLED` | Av/på-bryter for betaling av fakturaer med Vipps MobilePay; krever også påloggingsdataene til salgsenheten, og for betalingslenker `PUBLIC_BASE_URL` ([Innbetalinger](/nb/admin/payments/)) | `1` |
| `INVOICES_VIPPS_BASE_URL` | Basis-URL for API-et til Vipps MobilePay — en absolutt http- eller https-URL, en avsluttende skråstrek fjernes; `https://apitest.vipps.no` er testmiljøet til Vipps | `https://api.vipps.no` |
| `INVOICES_BANK_FEED_ENABLED` | Av/på-bryter for bankintegrasjonen for innbetalinger og jobben dens, `invoices-bank-feed`; `0` sender ingen forespørsel til noen bank, kjører ingen jobb og beholder det som er lagret, og en nøkkel avvises da med `bank_feed_disabled`; på leser den ingenting før et arbeidsområde lagrer API-nøkkelen sin og slår på en konto ([Bankintegrasjonen](/nb/admin/payments/#bankintegrasjonen)) | `1` |
| `INVOICES_FOLIO_BASE_URL` | Basis-URL for API-et til Folio — en absolutt https-URL (http avvises ved oppstart, fordi API-nøkkelen følger med hver forespørsel), en avsluttende skråstrek fjernes; driftsansvarliges, aldri arbeidsområdets | `https://api.folio.no/v2` |
| `INVOICES_BANK_FEED_INTERVAL` | Hvor ofte bankintegrasjonens jobb leser hver konto, en varighet fra `5m` til `24h`; alt annet stopper serveren ved start | `30m` |
| `STAFF_IMPORT_MAX_ROWS` | Personer én import i Ansatte tar og én eksport skriver, fra `5000` til `20000` — ett tall for begge, så en eksport alltid kan importeres tilbake (over 20000 personer ville en eksport bli større enn importens fil på 5 MiB) ([Ansatte](/nb/admin/staff/#importer-og-eksporter-registeret)) | `5000` |
| `STAFF_RETENTION_ENABLED` | Av/på-bryter for oppbevaringsarbeideren i Ansatte, `staff-retention`, som sletter det oppbevaringsreglene ikke lenger lar registeret beholde og fullfører slettingen av dokumentenes filer; slått av slettes ingenting etter tidsplanen, og `POST /retention/run` kjører den fortsatt for hånd ([Ansatte](/nb/admin/staff/#oppbevaring)) | `1` |
| `STAFF_ACCOUNTS_ENABLED` | Av/på-bryter for kontoarbeideren i Ansatte, `staff-accounts`, som klargjør, aktiverer, oppdaterer og deaktiverer brukerne kontoflagget ber om — med flagget på oppretter den personens ventende, deaktiverte bruker også før en Owner har navngitt ansattrollene, og aktiverer ingen før de er navngitt; slått av gjøres ingenting etter tidsplanen — de som slutter, beholder tilgangen til den slås på igjen eller en Owner deaktiverer dem ([Ansatte](/nb/admin/staff/#kontoarbeideren)) | `1` |
| `STAFF_COMPETENCE_ENABLED` | Av/på-bryter for kompetansearbeideren i Ansatte, `staff-competence`, som sender en person og lederne deres én e-post når et sertifikat kommer innenfor påminnelsen før det utløper, og én når det har utløpt; slått av får ingen e-post, og dashbordet viser fortsatt sertifikater som snart utløper og som er utløpt ([Ansatte](/nb/admin/staff/#kompetansearbeideren)) | `1` |
| `STAFF_WORKERS_POLL` | Hvor ofte arbeiderne i Ansatte ser etter: en sletterunde på høyst femti personer og en runde i sletteloggen, høyst femti kontolenker som står for tur, der en som feilet prøves igjen ved neste kjøring, og kompetanseradene som forfaller; en varighet på minst `1m` | `1h` |
| `CALENDAR_CANCELLATIONS_ENABLED` | Av/på-bryter for avlysningsarbeideren i Kalender, `calendar-cancellations`, som sletter en avlyst avtale — en som ble slettet etter at noen utenfor bedriften hadde fått en invitasjon — når den siste dagen er passert; slått av beholdes avlyste avtaler til den slås på igjen ([Kalender](/nb/admin/calendar/#avlysningsarbeideren)) | `1` |
| `CALENDAR_WORKERS_POLL` | Hvor ofte arbeiderne i Kalender ser etter: en sletterunde på høyst 200 avlyste avtaler; en varighet på minst `1m` | `1h` |
| `CALENDAR_SUBSCRIPTIONS_ENABLED` | Av/på-bryter for abonnementsarbeideren i Kalender, `calendar-subscriptions`, som henter kalenderne folk abonnerer på fra andre steder gjennom vakten for utgående adresser — ingen privat adresse, ingen videresending, høyst 1 MiB; slått av viser hvert abonnement det det sist leste, og en lagring eller **Oppdater nå** henter det likevel én gang ([Kalender](/nb/admin/calendar/#abonnementsarbeideren)) | `1` |
| `CALENDAR_SUBSCRIPTIONS_POLL` | Hvor ofte hvert abonnement hentes — sjeldnere når kalenderen ber om det, høyst daglig — av arbeideren, som våkner hvert femte minutt; en varighet på minst `5m` | `30m` |
| `CALENDAR_MAILBOX_SYNC_ENABLED` | Av/på-bryter for postbokssynkroniseringen i Kalender, `calendar-mailbox-sync`, som holder kopiene av folks kalendere i Microsoft 365-postboksene deres gjennom Microsoft Entra ID-modulen; slått av skrives ingenting til eller fjernes fra noens postboks før den slås på igjen ([Kalender](/nb/admin/calendar/#postbokssynkroniseringen)) | `1` |
| `CALENDAR_MAILBOX_SYNC_POLL` | Hvor ofte hver persons kopier synkroniseres når ingenting har gjort dem forfalt tidligere — en endret avtale gjør personene sine forfalt med en gang — av arbeideren, som våkner hvert minutt; en varighet på minst `1m` | `15m` |
| `CALENDAR_MAILBOX_NOTIFICATIONS_ENABLED` | Om Microsoft bes varsle om endringer i synkroniserte postbokser, slik at en endring gjort i Outlook gjør personens synkronisering forfalt med en gang; krever `PUBLIC_BASE_URL`, og webhooken på den offentlige verten. `0` for en offentlig vert Microsoft ikke kan nå; pollingen går likevel ([Microsoft Entra ID](/nb/admin/entra/#endringsvarsler)) | `1` |
| `CUSTOMERS_IMPORT_ENABLED` | Kjør kundemodulens importjobb, som kontrollerer og importerer opplastede filer; `0` lar importer vente | `1` |
| `CUSTOMERS_IMPORT_POLL` | Hvor ofte kundemodulens importjobb ser etter en import i kø | `5s` |
| `CUSTOMERS_IMPORT_RETENTION` | Hvor lenge en ferdig eller forlatt kundeimport og radene dens beholdes | `720h` |
| `ENERGY_IMPORT_ENABLED` | Kjør energimodulens importjobb, som kontrollerer, importerer og knytter til kunder opplastede målepunktfiler; `0` lar importer vente | `1` |
| `ENERGY_IMPORT_POLL` | Hvor ofte energimodulens importjobb ser etter en import i kø | `5s` |
| `ENERGY_IMPORT_RETENTION` | Hvor lenge en ferdig eller forlatt målepunktimport og radene dens beholdes | `720h` |
| `ENERGY_SPOT_PRICE_FEED_ENABLED` | Av/på-bryter for energimodulens spotprisjobb, `energy-spot-prices`, som henter døgnmarkedets priser for prisområdene i bruk, fra sju dager tilbake til i morgen, gjennom vakten for utgående adresser — ingen privat adresse, ingen proxy, ingen videresending, høyst 1 MiB; slått av importeres prisene fra en fil ([Spot prices](/en/reference/energy/#spot-prices)) | `0` |
| `ENERGY_SPOT_PRICE_FEED_URL` | Priskilden som en mal: en absolutt `https`-URL med `{year}`, `{month}`, `{day}` og `{area}`, måneden og dagen med innledende null; alt annet stopper oppstarten, også når jobben er slått av | `https://www.hvakosterstrommen.no/api/v1/prices/{year}/{month}-{day}_{area}.json` |
| `ENERGY_SPOT_PRICE_FEED_POLL` | Hvor ofte spotprisjobben kjører en runde på høyst tjue forespørsler, **uansett kilde** — den offentlige priskilden eller spotpristjenesten; mens tjenestens historikk fortsatt kopieres, kommer neste runde etter ett minutt i stedet. En varighet på minst `1m`, og en kortere stopper oppstarten også når jobben er slått av | `15m` |
| `ENERGY_SPOT_PRICE_SERVICE_URL` | Den delte spotpristjenestens basis-URL — `http://vantigo-spotprices:8080` på våre verter. Satt slår den på spotprisjobben med tjenesten som kilde: den kopierer prisene for hvert prisområde i bruk eller som tjenesten følger, fra fjorten dager tilbake til i morgen, og historikken deres. En absolutt `http`- eller `https`-URL uten bruker, sti, spørring eller fragment; en `http`-URL kobles bare til en privat adresse ([Transportsikkerhet](/nb/admin/transport-security/#unntaket-for-private-nettverk)). **Én kilde per installasjon**: satt sammen med `ENERGY_SPOT_PRICE_FEED_ENABLED=1` stopper den oppstarten («set one spot price source») ([Spot prices](/en/reference/energy/#the-sources)) | ikke satt |
| `ENERGY_SPOT_PRICE_SERVICE_KEY` | Installasjonens bærernøkkel (bearer) for spotpristjenesten. Påkrevd med `ENERGY_SPOT_PRICE_SERVICE_URL` og avvist uten den; høyst 200 byte med skrivbare tegn uten mellomrom. En hemmelighet: maskert overalt der konfigurasjonen skrives ut, og aldri logget | ikke satt |
| `ENERGY_SPOT_PRICE_HISTORY_FROM` | Den eldste dagen spotpristjenestens historikk kopieres fra, `YYYY-MM-DD`; alt annet stopper oppstarten. Ikke satt kopieres alt tjenesten har for hvert område | ikke satt |
| `APP_TITLE`, `APP_LOGO_URL`, `APP_SUPPORT_EMAIL`, `APP_SUPPORT_PHONE`, `APP_SUPPORT_URL` | Profilering av SPA-en, importert én gang inn i standardmerkevaren ([Merkevare](/nb/admin/branding/)) | ikke satt |

Peppol-oppslaget behandler NXDOMAIN og NOERROR-uten-NAPTR-poster som det samme
endelige «ikke registrert»-svaret ([Peppol-oppslag](/en/reference/customers/#peppol-lookup)),
siden SML bare publiserer et navn for en registrert deltaker. Det gjør at resolveren
`PEPPOL_DNS_SERVER` peker på betyr noe: en som svarer NODATA i stedet for å
videresende den autoritative NXDOMAIN — eller som stille dropper en ukjent posttype
som NAPTR i stedet for å sende den videre — ville gjort en faktisk registrert deltaker
til en stille falsk negativ, uten noe i svaret som skiller de to. Pek
`PEPPOL_DNS_SERVER` på en vanlig rekursiv resolver, ikke en som syntetiserer eller
filtrerer svar.

### Management-lytter

| Variabel | Formål | Standard |
| --- | --- | --- |
| `MANAGEMENT_PORT` | Port for den private kontrollplan-lytteren (må være en annen enn `PORT`) | ikke satt (slått av) |
| `MANAGEMENT_TOKEN` | Bærertoken for den, ≥ 32 tegn, ingen blanktegn | ikke satt |
| `MANAGEMENT_USAGE_TOKEN` | Bærertoken bare for statusen og forbruket, etter de samme reglene | ikke satt |

Med porten alene betjener lytteren bare helsesjekkene. Se
[management-lytteren](/nb/admin/management-listener/).

Kommunikasjons egne innstillinger (`COMMUNICATIONS_*`) — blant dem
`COMMUNICATIONS_INBOUND_MAX_BYTES`, den største mottatte meldingen
postbokssynkroniseringen leser (25 MiB som standard, 1–150 MiB) — er dokumentert i
[Kommunikasjon](/en/reference/communications/#retention-cleanup-and-staged-objects). OpenTelemetry konfigureres med de
standard `OTEL_EXPORTER_OTLP_*`-variablene, som leses av OTel-SDK-et og ikke av
`config.go`.

## OIDC for arbeidsstyrken

Høyst én OpenID Connect-leverandør for arbeidsstyrken konfigureres. Den er en del av
raden `identity.sso_settings` — leverandøren, autoriteten, klient-ID-en,
klienthemmeligheten forseglet under `APP_SECRET` eller en tokenfil, de tillatte
domenene og visningsnavnet — som en eier setter på kortet **Single sign-on** (`PUT
/api/v1/identity/owner/sso/oidc`, `policy:Owner+OwnerManagement`: en eier, med MFA så
lenge `OWNERS_REQUIRE_MFA` er på) og hver prosess leser gjennom en mellomlagring på 20
sekunder, så en lagring virker innen 20 sekunder uten omstart. Reglene er de samme som
`OIDC_*`-variablene var underlagt, kontrollert ved lagringen; en avvisning er en `400`
med feltfeil. Relying party bygges på nytt når radens versjon flytter seg.

**Klientautentiseringsmodusen utledes, den konfigureres ikke.** Det finnes ingen
`ClientAuthentication`-innstilling: kortets **Klienthemmelighet** betyr autentisering
med klienthemmelighet, dets **Tokenfil** (en absolutt sti i katalogen
`OIDC_WORKLOAD_IDENTITY_TOKEN_DIR` navngir, til en vanlig fil på høyst 16 KiB som
prosessen som lagrer, kan lese; ingenting utenfor katalogen undersøkes) workload
identity. Å lagre begge samtidig
avvises, og det gjør også å lagre ingen av dem, med mindre en klienthemmelighet er
lagret for samme leverandør og klient-ID, som da beholdes; å lagre den ene fjerner den
andre. Workload identity er
bare for Entra; Google er bare klienthemmelighet.

Flyten er autorisasjonskode pluss PKCE med en nonce. Leverandørmetadata, utsteder,
mottaker, signatur, state, nonce og korrelasjon valideres, den validerte identiteten
holdes i en forseglet informasjonskapsel, og leverandørtokener lagres aldri.
Nettleseren starter på `/api/v1/identity/oidc/challenge`, leverandøren vender tilbake
til det faste `/api/v1/identity/oidc/callback`, og lokal fullføring er
`/api/v1/identity/oidc/complete`. Hver feil er en omdirigering til
`/sign-in?error=<code>`; intet omdirigeringsmål kommer noen gang fra forespørselen.

Deretter gjelder leverandørspesifikke kontroller: Entra krever en `tid` som samsvarer
med tenant-GUID-en i den konfigurerte autoriteten og en `oid`-GUID, og krever at
`azp` er lik klient-ID-en når tokenet bærer flere mottakere; Google krever
`email_verified`, en gyldig e-post og en ikke-tom `hd` som samsvarer med
e-postdomenet og finnes blant de tillatte domenene.

Nye identiteter klargjøres akkurat i tide som lokale `User`-kontoer, med den validerte
utstederen og `sub` (skiller mellom store og små bokstaver) som nøkkel. E-post fra
leverandøren er til informasjon: en e-postkollisjon **feiler i stedet for å koble
automatisk**. OIDC-claims gir aldri lokale roller og oppfyller aldri det lokale
MFA-kravet.

`GET /api/v1/identity/providers` er anonymt og rapporterer de konfigurerte
innloggingsleverandørene til SPA-en, lest fra raden, så knappen dukker opp innen 20
sekunder etter en lagring.

### Påkrevd tilbakekalls-URI

Registrer det nøyaktige offentlige HTTPS-tilbakekallet hos leverandøren, inkludert
basisstien når en slik er konfigurert:

```text
https://vantigo.example.com/api/v1/identity/oidc/callback
```

Tilbakekallsstien er fast og er ikke en utrullingsinnstilling; kortet **Single
sign-on** viser hele URL-en som **Tilbakekalls-URL**. Den offentlige opprinnelsen, det
videresendte skjemaet og leverandørregistreringen må stemme overens.

## SCIM

SCIM 2.0 betjenes på `/api/v1/identity/scim/v2` og autentiseres med et bærertoken en
eier utsteder med **Nytt token** på kortet **Single sign-on** (`POST
/api/v1/identity/owner/sso/scim/token`): laget av serveren, svart én gang, og beholdt i
`identity.sso_settings` bare som SHA-256-sammendraget. SCIM er på så lenge et token
finnes, og **Slå av** fjerner det. En rotasjon beholder tokenet den erstatter i en
overlapping på høyst 24 timer, som **Avslutt overlapp** avslutter tidlig; begge
sammendragene sammenlignes, det forrige bare til utløpet. Hver prosess leser raden
gjennom en mellomlagring på 20 sekunder. Prosedyrene står i
[SSO- og SCIM-drift](/nb/admin/sso-scim/#scim).

SCIM lister, kobler eller endrer aldri en bruker av typen `agent`: en opprettelse som navngir
en agents adresse avvises som en dobbel e-postadresse, og databasen nekter en kobling til en.

Ressursen User godtar **virksomhetsutvidelsen**,
`urn:ietf:params:scim:schemas:extension:enterprise:2.0:User` (RFC 7643 §4.3):
`employeeNumber`, `costCenter`, `organization`, `division`, `department` og `manager`
(`value`, `displayName`, og `$ref` svart som denne serverens sti for den ID-en), hver en
streng, trimmet, på høyst 256 tegn, ellers `invalidValue`. Blokken navngis nøyaktig ved
URN-en sin; attributtene leses uansett ASCII-store/små bokstaver, slik kjerneattributtene
gjør. En opprettelse med blokken, en erstatning — som setter den helt, og tømmer den når
den utelates — og en PATCH godtas og beholdes i brukerens SCIM-profil under
`enterprise`. En PATCH kan navngi en av stiene dens (`urn:…:User:department`,
`urn:…:User:manager`, `urn:…:User:manager.value`, …), eller ha ingen sti og et objekt der
medlemmet under URN-en setter hvert attributt det navngir; `manager` tar et objekt med en
streng `value`, eller en ren streng som verdien, slik Microsofts klargjøringstjeneste
sender den. Et attributt utvidelsen ikke har noen sti for, og en sti utenfor de to
skjemaene, er fortsatt `invalidPath`. `GET` svarer med blokken, med URN-en blant
`schemas`, når den har en verdi; `Schemas` og `ResourceTypes` annonserer den
(`schemaExtensions`, ikke påkrevd); og `GET /Users` filtrerer på
`urn:…:User:employeeNumber eq "…"` — URN-en stavet nøyaktig, verdien sammenlignet slik
profilen har den. Ingenting i `identity.users` endres av den: `employeeNumber` er det en
[kunngjort konto](#den-kunngjorte-kontoen) matches på, aldri brukerens ansattnummer.

## Videresendte headere og HTTPS

`TRUSTED_PROXY_HOPS` **teller proxyene foran serveren** i stedet for å liste dem opp:
med `N > 0` har hver av de N klarerte proxyene lagt til én oppføring i
`X-Forwarded-For`, så klienten er den N-te oppføringen fra høyre, og alt til venstre
for den er skrevet av klienten og ikke klarert. Siste oppføring i `X-Forwarded-Proto`
blir skjemaet. `X-Forwarded-Host` respekteres aldri — proxyer må bevare `Host`.

Utenfor utvikling gjør hopp uten `TRUSTED_PROXY_CIDRS` at oppstarten feiler:

```text
TRUSTED_PROXY_HOPS: requires TRUSTED_PROXY_CIDRS outside development:
forwarded headers are honoured only from a peer inside that list
```

Med listen satt respekteres videresendte headere bare når den direkte motparten
faller innenfor ett av prefiksene; enhver annen motpart behandles som selve klienten.
Uten den kunne hver motpart velge klientadressen hastighetsbegrensningene bruker som
nøkkel.

```text
TRUSTED_PROXY_HOPS=1
TRUSTED_PROXY_CIDRS=10.0.0.0/24
```

Terminer TLS på proxyen, videresend det opprinnelige skjemaet, og eksponer SPA-en,
API-et og OIDC-tilbakekallet på den HTTPS-opprinnelsen. Utenfor utvikling er
informasjonskapslene `Secure`, og `APP_URL` må være `https`.

## Databasemigreringer

Én PostgreSQL-database holder ett skjema per modul — `identity`, `customers`,
`products`, `energy`, `communications`, `projects`, `time`, `expenses`, `invoices`,
`staff`, `planning`, `inventory`, `orders`, `calendar` og `entra` — migrert av rene SQL-filer innebygd i binærfilen. Alle skjemaer migreres uansett hvilke moduler `MODULES` slår på,
så det å slå på en modul senere krever ingen migrering. Se
[migreringsveiledningen for bidragsytere](https://github.com/vantigo-io/vantigo/blob/main/CONTRIBUTING.md#database-migrations)
for hvordan migreringer skrives og anvendes.

**Både `migrate`-kommandoen og `api`-kommandoen anvender migreringer.** `api` anvender
ventende migreringer under en rådgivende lås i PostgreSQL og begynner først å betjene
når de har lyktes; `server`-modus migrerer aldri. Migratorer serialiseres på den
låsen, så en gammel og en ny binærfil som starter samtidig venter på hverandre i stedet
for å kappes.

Å kjøre en avsluttende `migrate`-jobb først og vente på den er fortsatt den riktige
utrullingsformen: poenget er å se en migreringsfeil **før** noen betjenende replika
starter, ikke at `api` ellers ville latt skjemaet ligge igjen. Bruk
`MIGRATIONS_DATABASE_URL` for eierrollen der en utrulling skiller den fra
kjøretidsrollen.

Ikke kjør `seed` i produksjon; den er bare for utvikling og avslutter med 2 utenfor det.
