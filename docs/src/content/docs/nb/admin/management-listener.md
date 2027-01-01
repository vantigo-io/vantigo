---
title: "Management-lytter"
description: "Den private lytteren et kontrollplan spør: helsesjekkene i alle kommandoer, den bærerbeskyttede statusen, forbruket et faktureringssystem leser med sitt eget token, hvordan et token byttes, leveringene i hendelsesutboksen som står fast og hvordan de prøves på nytt eller hoppes over, og hvordan den første eieren settes inn ved invitasjon."
sidebar:
  order: 40
sources:
  - apps/server/internal/management
  - apps/server/internal/events
---
Et kontrollplan som kjører mange Vantigo-instanser trenger å spørre hver av dem om
tre ting uten å holde en brukerøkt: hvilken versjon som kjører, om den første
eieren er satt inn, og [hvor mye den brukes](#forbruket). Management-lytteren svarer nøyaktig
på det — og lar operatøren se og rydde leveringene i hendelsesutboksen som står fast
([Hendelsesutboksen](#hendelsesutboksen)) — og ikke noe annet. Den betjener også de
to helsesjekkene, slik at en orkestrator kan sjekke hver pod på én port som ikke noe
vertsfilter vokter ([Helsesjekkene](#helsesjekkene)).

| Variabel | Formål | Standard |
| --- | --- | --- |
| `MANAGEMENT_PORT` | Port for den private lytteren (må være en annen enn `PORT`) | ikke satt (slått av) |
| `MANAGEMENT_TOKEN` | Bærertoken for alle ruter unntatt helsesjekkene, minst 32 tegn, ingen blanktegn; to verdier skilt med komma mens det [byttes](#bytt-et-token) | ikke satt |
| `MANAGEMENT_USAGE_TOKEN` | Bærertoken bare for `GET /management/status` og `GET /management/usage`, etter de samme reglene; må være et annet enn `MANAGEMENT_TOKEN` | ikke satt |

`MANAGEMENT_PORT` er bryteren. Med den alene betjener lytteren helsesjekkene og svarer
`401` på alle andre ruter. Med `MANAGEMENT_TOKEN` i tillegg åpnes rutene nedenfor for
den som har tokenet. `MANAGEMENT_USAGE_TOKEN` er for et faktureringssystem: det leser
statusen og forbruket og når ikke noe annet, så systemet som har det, kan verken se, prøve på
nytt eller hoppe over en levering. Hvert av tokenene kan settes uten det andre. Et token uten
`MANAGEMENT_PORT` er en konfigurasjonsfeil.

Lytteren kjører i alle kommandoer som betjener forespørsler: `api`, `server` og
`worker`. Den åpnes så snart databasen svarer — før klokken synkroniseres mot den, før
`server` og `worker` venter på skjemaet ([Oppgradering](/nb/admin/installation/#oppgradering))
og før noen bakgrunnsjobb starter — så helsesjekkene svarer mens prosessen fortsatt
starter; beredskapssjekken feiler med `startup` eller `schema` så lenge, og statusen kan
svare `503` til prosessen er oppe. Så lenge databasen ikke kan nås i det hele tatt, lytter
ingenting ennå. Den
offentlige lytteren betjener aldri `/management/status` (en sti som ikke treffer noe
der, faller gjennom til SPA-skallet, nøyaktig som enhver annen ukjent sti gjør).

## Helsesjekkene

`GET /health/live` og `GET /health/ready` svarer uten token, på denne lytteren som på
den offentlige: samme handler og samme sjekker
([Helseprober](/nb/admin/installation/#helseprober)). De avslører versjonen og navnene
på sjekkene som feiler, ikke noe annet. Pek en `httpGet`-probe i Kubernetes mot denne
porten: vertsfilteret på den offentlige lytteren avviser en pod-adresse med `400`
([Kubernetes](/nb/admin/kubernetes/)).

## Endepunktet

`GET /management/status` med `Authorization: Bearer <token>`, hvilket som helst av de to:

```json
{
  "version": "1.4.2",
  "bootstrap": "invited",
  "usage": { "users": 12, "activeUsers": 9, "databaseBytes": 734003200 },
  "live": { "listener": "up", "queueUsage": 0.0001, "connections": 14 }
}
```

| Felt | Betydning |
| --- | --- |
| `version` | Byggversjonen, den samme strengen `/health/ready` rapporterer |
| `bootstrap` | `pending`: ingen eier og ingen invitasjon som kan aksepteres. `invited`: en eierinvitasjon venter. `completed`: en eier finnes |
| `usage.users` | Alle kontoer |
| `usage.activeUsers` | Kontoer som kan logge inn: ikke deaktivert og ikke utestengt, og, mens SCIM er slått på, ikke avklargjort oppstrøms — unntatt en eier, som fortsatt telles som nødkontoen (break-glass) selv da. Det sier ingenting om hvor nylig de har vært aktive |
| `usage.databaseBytes` | `pg_database_size` for instansens database |
| `live.listener` | `up` eller `down`: om denne replikaens lytter for sanntidsoppdateringer holder databasetilkoblingen sin. Mens den er `down`, oppdaterer skjermbildene seg omtrent én gang i minuttet |
| `live.queueUsage` | `pg_notification_queue_usage()`, fra `0` til `1`, eller `-1` når den ikke kunne leses. Nær `1` betyr at en lytter står fast |
| `live.connections` | Sanntidsforbindelsene som er åpne på denne replikaen |

`live`-blokken er utelatt i svaret fra en `worker`-prosess og når `LIVE_ENABLED=0`: den
beskriver replikaen du spør ([Sanntidsoppdateringer og proxyen
din](/nb/admin/installation/#sanntidsoppdateringer-og-proxyen-din)).

Det finnes ikke noe `usage.storageBytes`-felt: les hvor mye objektlageret inneholder, hos
leverandøren av det. Det du fakturerer etter, står i [forbruket](#forbruket), ikke her.

Et feil eller manglende token er `401` med `WWW-Authenticate: Bearer`, for
`/management/status` og for alle andre stier på denne lytteren unntatt de to
helsesjekkene: bærerkontrollen pakker inn alt annet, foran rutingen, slik at en
uautentisert kaller ikke kan finne ut hvilke ruter som finnes. Forbrukstokenet er `403` på
alle andre stier enn statusen og forbruket, enten stien finnes eller ikke. En avhengighet som
feiler er `503`; årsaken logges, aldri returneres. Uten noen av tokenene
konfigurert er de beskyttede rutene stengt, ikke åpne: hver forespørsel til dem
avvises da, `401`, uansett hva som presenteres.

## Forbruket

`GET /management/usage` med et av tokenene svarer hva installasjonen bruker, for
operatøren som fakturerer for den:

```json
{
  "tenant": "acme",
  "version": "1.42.0",
  "generatedAt": "2026-11-24T10:00:00Z",
  "gauges": {
    "seats": 38, "activeUsers30d": 30, "agents": 2, "integrations": 3,
    "modules": ["customers", "invoices"], "databaseBytes": 123456789
  },
  "counters": [
    { "metric": "invoices.issued", "day": "2026-11-20", "value": 118, "final": true },
    { "metric": "seats.max", "day": "2026-11-20", "value": 38, "final": true },
    { "metric": "users.active", "day": "2026-11-24", "value": 27, "final": false }
  ]
}
```

| Felt | Betydning |
| --- | --- |
| `tenant` | `VANTIGO_TENANT_ID`, eller `null` når den ikke er satt |
| `gauges.seats` | Personer som kan logge inn nå |
| `gauges.activeUsers30d` | Personer som har brukt Vantigo en av de siste 30 dagene, i dag medregnet |
| `gauges.agents`, `gauges.integrations` | Virtuelle ansatte og integrasjoner som er slått på |
| `gauges.modules` | Modulene som er på (`MODULES`) |
| `gauges.databaseBytes` | `pg_database_size` for installasjonens database |
| `counters` | Én måling på ett UTC-døgn, etter dag og så måling. Hva hver av dem teller, står i [Usage metrics](/en/reference/usage-metrics/) |
| `final` | Om dagen er gjort opp: det er gått 72 timer siden den var slutt, og ingen hendelse fra den venter på å bli talt |

`?from=` og `?to=` tar datoer, begge medregnet: `?from=2026-11-01&to=2026-11-30`. Uten dem er
svaret de siste 31 dagene, i dag medregnet; et tidsrom er høyst 400 dager, som er så lenge
tellerne oppbevares. Et ugyldig eller lengre tidsrom er `400`. Som statusen kan forbruket svare
`503` til prosessen er oppe.

**For å fakturere** spør du om en periode, legger sammen dagene som er `final`, og spør igjen
senere om resten. Alle podene svarer, `server` og `worker` likt, og alle gir samme svar: tellerne
ligger i databasen. En worker må kjøre: den måler antallet brukere som kan logge inn, og teller
hendelsene, og en dag med hendelser som venter, står åpen, `final: false`, til en worker har tatt
igjen etterslepet. En måling med hendelser som venter, er med i svaret også før noe er talt, som
`0` og ikke endelig; enhver annen rad som mangler, er null, foreløpig eller, 72 timer etter dagen,
for godt — unntatt `seats.max`, der en manglende rad betyr at ingen målte den dagen. Dager som ikke blir endelige etter 72 timer, betyr at arbeiderne er nede eller
ligger etter.

**Hva det sier om personer:** hvor mange, aldri hvem. Installasjonen oppbevarer hvilke interne
bruker-id-er som var aktive på hvilken dag i 400 dager, også etter at en person er slettet
([What is kept](/en/reference/usage-metrics/#what-is-kept)).

### Kontroller

```bash
curl -H "Authorization: Bearer $MANAGEMENT_USAGE_TOKEN" http://<pod>:9090/management/usage
```

`gauges.seats` er antallet personer som kan logge inn, og `counters` har en `seats.max` for i dag
så snart en worker har startet. Det samme kallet til `/management/events/deliveries` er `403`.

## Hendelsesutboksen

Modulene forteller hverandre hva som har skjedd gjennom plattformens hendelsesutboks:
en hendelse skrives sammen med endringen som førte til den, og arbeideren
`events.dispatch` leverer den til hver modul som tar imot den — én **levering** per
hendelse og mottaker
([The domain-events outbox](/en/contributing/platform-packages/#the-domain-events-outbox)).
En levering som feiler, prøves på nytt etter 1 minutt, 5 minutter, 30 minutter,
2 timer og 12 timer, og deretter hver 12. time; etter det åttende forsøket som feiler,
er den **død** og prøves aldri igjen av seg selv. En feilet eller død levering holder
også tilbake de senere leveringene til samme mottaker for samme dokument, så de holder
rekkefølgen. Å rydde den er operatørens jobb, med tre kall på denne lytteren, bak
`MANAGEMENT_TOKEN`. Ingen bruker i arbeidsområdet og ingen tillatelse når dem.

Utsenderen kjører der arbeiderne kjører — kommandoen `worker`, eller `api` med
`WORKERS_IN_PROCESS=1` — og har ingen innstilling av sin egen. Kallene nedenfor
virker på lytteren i alle kommandoer: utboksen ligger i databasen, ikke i prosessen.
Den logger det du skal se etter:

| Logglinje | Nivå | Betydning |
| --- | --- | --- |
| `events delivery failed` | warn | Ett forsøk feilet; det prøves igjen etter ventetiden |
| `events delivery is dead` | error | Det åttende forsøket feilet; leveringen venter på et nytt forsøk eller at den hoppes over |
| `events deliveries wait for handlers that are not composed` | warn | Leveringer navngir en mottaker denne versjonen ikke lenger har, som regel etter en nedgradering eller en fjernet modul; hopp over dem |
| `events dispatch failed` | error | En runde i utsenderen feilet, oftest databasen; neste runde prøver igjen |

### List leveringene som står fast

`GET /management/events/deliveries?state=dead` (eller `state=failed`; uten `state`
begge) svarer med høyst 200 leveringer, de sist endrede først, med
`Cache-Control: no-store`. Enhver annen `state` er `400`.

```json
{
  "deliveries": [
    {
      "id": 812,
      "eventId": 5531,
      "event": "orders.sales_order.confirmed",
      "version": 1,
      "module": "orders",
      "aggregate": "orders.sales_order",
      "aggregateId": "1042",
      "handler": "customers.timeline_orders",
      "state": "dead",
      "attempts": 8,
      "lastError": "…",
      "note": null,
      "nextAttemptAt": "2026-11-05T21:14:03Z",
      "occurredAt": "2026-11-02T09:12:44Z",
      "createdAt": "2026-11-02T09:12:47Z",
      "updatedAt": "2026-11-05T09:14:03Z"
    }
  ]
}
```

| Felt | Betydning |
| --- | --- |
| `id` | Leveringens id, som de to kallene under tar |
| `eventId`, `event`, `version`, `module`, `aggregate`, `aggregateId` | Hendelsen: id-en, navnet og versjonen av innholdet, modulen som publiserte den, hva slags ting den gjelder (`orders.sales_order`) og id-en til den |
| `handler` | Mottakeren den leveres til, `<modul>.<hva>` |
| `state` | `failed` (prøves igjen) eller `dead` |
| `attempts` | Forsøk som har feilet så langt |
| `lastError` | Den siste feilen, høyst 2 000 tegn |
| `note` | Operatørens merknad, satt når leveringen hoppes over |
| `nextAttemptAt` | Når en feilet levering prøves neste gang |
| `occurredAt` | Når hendelsen skjedde |
| `createdAt`, `updatedAt` | Når leveringen ble skrevet og sist endret |

Innholdet i en hendelse vises ikke. Det bærer bare id-er, tall, beløp og tilstander,
aldri en persons navn, adresse, e-post eller telefon.

### Prøv én på nytt

`POST /management/events/deliveries/{id}/retry` setter en `failed` eller `dead`
levering tilbake til ventende, forfallen med en gang: `204`. Forsøkene beholdes, så en
død levering som feiler igjen, er død igjen med en gang — rett årsaken først, prøv så
igjen. Ingen slik levering er `404`; én i en annen tilstand (ventende eller ferdig) er
`409`.

### Hopp over én

`POST /management/events/deliveries/{id}/skip` med `{"note": "…"}` markerer en levering
som ikke er ferdig, som ferdig uten å behandle den, beholder merknaden, og slipper
dermed leveringene som venter bak den: `204`. Merknaden er påkrevd, høyst 500 tegn
(ellers `400`). Ingen slik levering er `404`; én som alt er ferdig, er `409`. Å hoppe
over betyr at behandlingen aldri skjer — det mottakeren ville ha skrevet (en
bekreftelse lagt i kø, en linje på en tidslinje), blir ikke skrevet.

### Kontroller

List igjen: leveringen er borte fra `state=dead`. En som er prøvd på nytt, vises som
`failed` om den feiler igjen, eller `dead` med en gang om den var død før; en som lyktes,
listes ikke lenger.

Hendelser der alle leveringene er ferdige, slettes etter 30 dager.

## Hold den privat

Den offentlige lytteren avviser enhver forespørsel der `Host` ikke er `APP_URL`
sin. Management-lytteren har bevisst **ingen vertsfilter**, slik at den kan nås
via et tjenestenavn eller en pod-adresse. Bærertokenene er derfor dens eneste
beskyttelse: publiser aldri porten, rut den aldri fra internett, og begrens den
på nettverkslaget (i Kubernetes, en NetworkPolicy som bare slipper inn
kontrollplanets navnerom, og faktureringssystemets).

## Bytt et token

`MANAGEMENT_TOKEN` og `MANAGEMENT_USAGE_TOKEN` tar hver to verdier skilt med komma, uten
mellomrom, og godtar begge. Slik bytter du et av dem uten avbrudd:

1. Sett variabelen til `<gammelt>,<nytt>` og start alle prosessene på nytt, eller rull podene.
2. Flytt alle som kaller, over til det nye tokenet.
3. Sett variabelen til `<nytt>` og start på nytt igjen. Det gamle tokenet er da `401`.

Hver verdi er på minst 32 tegn. Et token kan derfor ikke selv inneholde komma: et fra en tidligere
versjon som gjør det, leses som to, og prosessen nekter å starte med mindre hver del er lang nok.
Velg et nytt.

Hvis management-lytteren selv feiler etter oppstart — porten den bandt slutter
for eksempel å ta imot — logges feilen, og instansen fortsetter å betjene den
offentlige lytteren uansett: et kontrollplan ser «connection refused» mot en
ellers frisk pod, ikke et krasj.

## Sette inn den første eieren uten `/setup`

Kombiner lytteren med `BOOTSTRAP_OWNER_EMAIL`. Den anonyme `/setup`-flyten er da
stengt, og `bootstrap` går `pending` → `invited` → `completed` etter hvert som en
invitasjon sendes til den adressen og aksepteres.

Invitasjonen følger den konfigurerte adressen, ikke en fast: ved hver oppstart,
så lenge ingen eier finnes, trekker prosessen tilbake enhver ventende
eierinvitasjon adressert til en *annen* e-post enn den som er konfigurert nå, og
inviterer den nåværende adressen i stedet. Det er dette som lar en operatør som
skrev adressen feil rette den — start på nytt med rettelsen, og tokenet til den
feilskrevne mottakeren slutter å virke; neste oppstart sender til den rettede
adressen.

En ventende invitasjon til den nåværende adressen sendes ikke på nytt så lenge
den fortsatt er gyldig — en omstart sender den ikke igjen. Utløper den før noen
bruker den, utsteder neste oppstart en fersk en (et nytt token; det gamle godtas
ikke lenger). Hvis `BOOTSTRAP_OWNER_EMAIL` peker på en adresse en konto allerede
holder, utstedes aldri noen invitasjon: `/setup` forblir stengt og `bootstrap`
forblir `pending`, advarselen logges ved hver oppstart, ikke bare den første, og
den eneste utveien er å peke variabelen på en annen adresse. Hvis selve
e-postsendingen feiler, trekkes invitasjonen tilbake og feilen logges uten at
oppstarten stopper; neste oppstart prøver på nytt. En ventende invitasjon kan
ikke tvinges til å sendes på nytt før den utløper på annen måte enn ved å rette
adressen, siden både `/setup` og endepunktene for administrasjon av
eierinvitasjoner er stengt mens `BOOTSTRAP_OWNER_EMAIL` er satt og ingen eier
finnes. For å få en fersk invitasjon før den utløper — e-post som gikk tapt
underveis, eller en prosess som ble drept mellom utstedelse og sending — setter
du `BOOTSTRAP_OWNER_EMAIL` til en annen adresse du kontrollerer, starter på nytt
(det trekker den ventende invitasjonen tilbake), setter den tilbake til den
tiltenkte adressen og starter på nytt igjen; en vanlig omstart sender ikke på
nytt.

Så lenge ingen eier finnes, forsøker hver oppstart å sende invitasjonsmeldingen
før prosessen begynner å svare på forespørsler: med et SMTP-relé som ikke kan nås,
viser det seg som en treg oppstart, ikke som en e-postfeil noe sted i
svarveien.

Uansett hvilken vei som setter den inn — `/setup` eller en akseptert invitasjon
— får installasjonens første eier alltid både `Owner` og `SystemAdmin` og
skriver den samme bootstrap-markøren, slik at en installasjon der den første
eieren ble satt inn ved invitasjon er bootstrappet nøyaktig som en som ble satt
opp gjennom `/setup`.
