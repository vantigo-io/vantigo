---
title: Fakturaer
description: Fakturering av arbeid, forbruk og ordre, fakturakjøringer, utkast, utstedelse og sending av fakturaer, kreditnotaer, betalinger, avskrivninger, journalen og eksporten.
sidebar:
  order: 50
sources:
  - apps/invoices/frontend
  - apps/host/frontend/src/routes/customers/-customer-invoices-tab.tsx
  - apps/host/frontend/src/lib/invoice-access.ts
  - apps/host/frontend/src/routes/invoices
  - apps/host/frontend/src/routes/pay.tsx
  - apps/host/frontend/src/lib/public-paths.ts
  - apps/host/frontend/src/lib/dashboard-helpers.ts
  - apps/host/frontend/src/catalogs/dashboard.ts
---

Fakturaer-appen utsteder salgsdokumentene i bokføringen din: et utkast blir en
nummerert faktura eller kreditnota i det øyeblikket det utstedes, får en PDF, og endres
aldri etter det. Appen har sju områder i sidemenyen: **Fakturaer**, **Hurtigfaktura**
(vist bare for den som har både `invoices:create` og `invoices:issue`), **Fakturajournal**,
**Forfalt** (de forfalte fakturaene og purringene deres), **Fakturakjøringer** (vist
med `invoices:create`), **Innbetalinger** (bankens
filer og avvikskøen, og dagens Vipps-betalinger, vist bare med `invoices:payments`) og **Fakturainnstillinger**. Beløpene er i NOK med mindre innstillingene slår på en annen valuta ([Valutaer og kurser](#valutaer-og-kurser)). En faktura leveres som
PDF — ved nedlasting eller på e-post — eller som EHF-faktura i Peppol-nettverket, når
installasjonen er satt opp for det
([det loven krever](/en/reference/invoices/#the-law-in-one-page)).

Å åpne appen i det hele tatt krever `invoices:access`; de andre rettighetene nevnes der
de gjelder og er samlet under [Rettigheter](#rettigheter).

Når Fakturaer avviser noe, sier den hvorfor med ord, på ditt språk. Det gjelder også
avvisningene for Vipps-betalinger, betalingslenker og hurtigfakturaen, som Fakturaer
allerede setter ord på før disse funksjonene kommer.

## Før den første fakturaen

Ingenting kan utstedes før selskapet selv er beskrevet. Inntil da viser listen
**Selgeropplysningene er ikke fullstendige** til alle som kan utstede.

### Selgeropplysningene og nummerserien

Åpne **Fakturainnstillinger** i sidemenyen (vises bare med `invoices:manage`; uten den
sier siden *Å endre fakturainnstillingene krever invoices:manage*). Under **Selgeren**
krysser listen **Det som trengs for å utstede** av det som er fylt ut: **Juridisk
navn**, **Organisasjonsnummer**, **Adresse**, **Postnummer**, **Poststed** og
**Kontonummer**. En siste, informativ linje sier om utsending er satt opp — *Utsending er
satt opp: dokumenter sendes fra kanalen som er valgt under Utsending* eller *Utsending er
avslått, eller den valgte kanalen kan ikke sende, så dokumenter kan ikke sendes på e-post.
Utstedelse trenger det ikke.* Hvor dokumentene sendes fra, velges på kortet **Utsending**,
[lenger ned](#velge-hvor-dokumentene-sendes-fra).

Fyll ut feltene og klikk **Lagre**:

- **Juridisk navn**, **Organisasjonsnummer** (ni sifre med gyldig kontrollsiffer),
  **Adresse**, **Adresselinje 2**, **Postnummer**, **Poststed**, **Land** (en kode på to
  bokstaver, som NO) og **E-post** — adressen svar på sendte fakturaer går til.
- **Telefon**, valgfritt: skrives i selgerblokken etter e-posten. Høyst 30 tegn —
  sifre, mellomrom og + - ( ) . — med minst ett siffer.
- **Kontonummer** (elleve sifre med gyldig kontrollsiffer), og **IBAN** og **BIC** for
  kjøpere i utlandet.
- **Standard betalingsfrist (dager)**, 0 til 365: fristen et nytt utkast starter med
  når kundens faktureringsprofil ikke oppgir noen.
- **Avrundingsgrense**, 0 til 100 kroner: *Beløp som står så lite igjen etter en
  betaling, avrundes som en liten differanse. 0 slår det av.* Se [små
  differanser](#små-differanser-avrundet). Den starter på 0.
- **Registrert i Merverdiavgiftsregisteret (skriver MVA etter nummeret)** og
  **Registrert i Foretaksregisteret** — begge skrives på dokumentet slik forskriften
  krever.
- **Logo**, valgfritt, beskrevet [nedenfor](#logoen).
- **Bunntekst**, som skrives nederst på hvert dokument.
- **Nummerserien starter på** — nummeret det første dokumentet får. Det låses i det noe
  utstedes, og feltet sier da *Låst: det er utstedt dokumenter fra denne serien*.

Under **Selgeren** har siden to kort til, **E-faktura** og **KID**, som beskrives
nedenfor. Knappen **Lagre** nederst på siden lagrer selgeren, Peppol-ID-en og
KID-avtalen samtidig; aksesspunktet har sin egen lagreknapp.

Lagret en kollega innstillingene mens du redigerte, sier skjemaet **Innstillingene er
endret** og tilbyr **Last inn på nytt**; de ulagrede endringene dine forkastes, de
flettes aldri.

#### Logoen

Over **Bunntekst** viser blokken **Logo** logoen dokumentene skriver ut, eller *Ingen
logo er lastet opp.* Klikk **Last opp logo** og velg en PNG- eller JPEG-fil på høyst
512 kB, høyst 2 000 piksler på den lengste siden og minst 16 på den korteste. Den lagres
med en gang, uten **Lagre**; *Logoen er lastet opp* bekrefter det. **Fjern logo** tar
den bort igjen. Begge krever `invoices:manage`. En fil som bryter en regel, avvises med
ord — *En logo er en PNG- eller JPEG-fil*, *En logo er på høyst 512 kB* og så videre —
og ingenting lagres.

Logoen skrives øverst til venstre på fakturaen og kreditnotaen, tilpasset innenfor
45 × 20 mm med proporsjonene bevart, med tittelen ved siden av; e-posten et dokument
sendes med, viser den øverst. Den tas med, som resten av selgeropplysningene, når et
dokument utstedes: fakturaer og kreditnotaer som utstedes fra nå av, har logoen, og det
har også purrebrevene for dem og e-postene deres. Dokumenter som allerede er utstedt, og
purrebrevene deres, beholder logoen de ble utstedt med — eller ingen, når de ble utstedt
uten. Å fjerne eller bytte logoen endrer ingenting som er utstedt. Forhåndsvisningen av
et utkast viser logoen slik den er nå. EHF-fakturaen har ingen logo.

Å laste opp eller fjerne logoen lar resten av skjemaet være i fred: endringer du ikke har
lagret ennå, blir stående, og **Lagre** lagrer dem fortsatt.

Har logofilen forsvunnet fra dokumentlageret, sier blokken det — *Logofilen finnes ikke
lenger i dokumentlageret, så nye dokumenter utstedes uten den. Last opp logoen på nytt.*
— og dokumenter utstedes uten logo til du gjør det. Å laste opp den samme filen igjen
gjenoppretter den, også for dokumentene som ble utstedt med den.

### Sett opp e-faktura

EHF er den norske e-fakturaen: dokumentet som data kundens system leser, med PDF-en
inni, levert gjennom Peppol-nettverket. Vantigo overleverer den til et **aksesspunkt**,
en leverandør som bringer den ut på nettverket; Storecove er den Vantigo støtter. Å
skaffe en Storecove-konto og nøkkelen til den er administratorens jobb
([administrasjon av e-faktura](/nb/admin/e-invoicing/)); å legge dem inn her krever
`invoices:manage`, som resten av siden.

Kortet **E-faktura** — *Send dokumenter som EHF i Peppol-nettverket, gjennom et
aksesspunkt* — starter med **Hva e-faktura trenger**:

- **Peppol-ID 0192:974760673** med en hake når selgerens Peppol-ID er satt, eller
  *Selgerens Peppol-ID mangler: fyll den inn, eller organisasjonsnummeret den utledes
  av.* Linjen gjelder bare e-faktura: utstedelse venter aldri på den.
- En informativ linje: *Sending som EHF er tilgjengelig*, eller *Sending som EHF er ikke
  tilgjengelig. Det krever at driftsansvarlig har slått på e-faktura og Peppol-oppslag,
  og at aksesspunktets påloggingsdata og selgerens Peppol-ID er lagt inn.* De to første
  er driftsinnstillinger, ikke noe denne siden styrer.

**Peppol-ID** er adressen din i Peppol-nettverket, den EHF-fakturaene sendes fra. Står
den tom, er den `0192:` og organisasjonsnummeret — feltet viser det som plassholder, og
lagringen fyller det inn. En norsk virksomhet trenger ikke noe mer her; en `0192`-ID må
være ditt eget organisasjonsnummer. Den lagres med sidens **Lagre**, og en endring
gjelder alt som sendes som EHF fra da av, også dokumenter utstedt tidligere.

Under **Aksesspunkt** viser kortet det som er lagret:

- **Leverandør** er **Storecove**, den eneste så langt.
- **ID for juridisk enhet** er den juridiske enheten i Storecove som dokumentene sendes
  som, et heltall administratoren får fra Storecove; når den er lagret, viser feltet den.
- **API-nøkkel** er nøkkelen fra Storecove. Den lagres kryptert og vises aldri igjen: når
  en er lagret, viser kortet **Nøkkel lagret**, feltet står tomt, og en ny nøkkel du
  skriver inn, erstatter den. La feltet stå tomt for å beholde den lagrede.

Klikk **Lagre aksesspunkt**; meldingen sier *Aksesspunktet er lagret*. **Kontroller** og
**Fjern påloggingsdataene** er grået ut til en nøkkel er lagret. Klikk **Kontroller**:
Vantigo spør Storecove med den lagrede nøkkelen og svarer på én av tre måter —

- *Aksesspunktet godtok nøkkelen.* Da er du ferdig.
- *Aksesspunktet avviste nøkkelen. Kontroller den og lagre den på nytt.*
- *Aksesspunktet kunne ikke nås, eller nøkkelen gir ikke tilgang til denne juridiske
  enheten. Kontroller ID-en for den juridiske enheten, eller prøv igjen senere.*

Kan ikke Vantigo lese den lagrede nøkkelen i det hele tatt — installasjonens hemmelighet
er byttet — sier Kontroller i stedet *Ingen nøkkel er lagret, eller den lagrede nøkkelen
kan ikke lenger leses her. Skriv inn nøkkelen på nytt.*: legg inn nøkkelen på nytt og
lagre den.

**Fjern påloggingsdataene** spør først — **Fjerne aksesspunktets påloggingsdata?** — fordi
den lagrede nøkkelen slettes og ikke kan vises igjen, og ingenting kan sendes som EHF før
en nøkkel er lagret på nytt; bekreft med **Fjern påloggingsdataene**. Fjerningen avvises
mens et dokument fortsatt er underveis — *Et dokument er fortsatt underveis gjennom
dette aksesspunktet. Vent til det er levert eller feilet før du fjerner eller bytter
påloggingsdataene.* Å bytte til en ny nøkkel avvises aldri.

Avviser Storecove den lagrede nøkkelen mens dokumenter sendes, viser
**Aksesspunkt**-delen av kortet et rødt **Aksesspunktet avviste nøkkelen**, med datoen
det skjedde når den er kjent: *Leverandøren avviste den lagrede API-nøkkelen.
Dokumentene venter i køen til en gyldig nøkkel er lagret.* Lagre riktig nøkkel snart —
varselet forsvinner straks du gjør det, og hvert dokument som venter, går ut neste gang
det står for tur, innen en time — for et dokument som fortsatt står i kø 48 timer etter
at det ble sendt, tas ut av køen som **Feilet** (eller **Ubekreftet**, når Storecove kan
ha det) og må følges opp av en person
([tilstandene](#følg-sendingen-på-kortet-e-faktura-ehf)).

**eFaktura og AvtaleGiro**, for privatkunder, settes opp på et eget kort
([Sett opp eFaktura og AvtaleGiro](#sett-opp-efaktura-og-avtalegiro)).

### Avtal KID med banken

En KID er betalingsreferansen banken kobler en innbetaling til. For å bruke den ber du
banken om en KID-avtale (OCR giro) på kontoen i innstillingene: banken registrerer en
**lengde** og en metode for **kontrollsifferet**. Legg inn nøyaktig det banken
registrerte på kortet **KID** — *Kundeidentifikasjonen banken har avtalt for
innbetalinger* — og klikk sidens **Lagre**:

- **KID-lengde**: 4 til 25 tegn, kontrollsifferet medregnet.
- **Kontrollsiffer**: **MOD10 (anbefalt)** eller **MOD11**. Med MOD11 får et nummer der
  kontrollen ville blitt 10, en `-` som kontrollsiffer, noe som forvirrer enkelte
  betalere; derfor er MOD10 det vanlige valget.

Oppgi begge eller ingen (*Velg både lengde og kontrollsiffer, eller ingen av dem.*). Uten
avtale sier kortet *Ingen KID-avtale: fakturaene har nummeret sitt som
betalingsreferanse.*

Med en avtale viser kortet den neste, ut fra neste fakturanummer serveren oppgir, for
eksempel *Neste KID: 0010017 (faktura 1001)*: fakturanummeret fylt ut med nuller foran
til lengden minus én, så kontrollsifferet. To
advarsler kan dukke opp:

- I rødt: *Faktura 1042, den neste som utstedes, får ikke plass i 4 tegn med
  kontrollsifferet. Velg en lengre KID.* — lagringen avvises til den får plass.
- I gult, så lenge den lagrede avtalen gir for lite rom: *Neste fakturanummer gir mindre
  enn to sifre å gå på i KID-lengden. Be banken om en lengre KID før numrene vokser
  forbi den.*

Hva som endres: hver faktura som utstedes fra da av, får en KID. Den skrives som **KID**
i PDF-ens betalingsfelt, e-posten ber kjøperen merke betalingen med den i stedet for
fakturanummeret, og en EHF har den som betalingsreferanse. En kreditnota får aldri en, og
en faktura utstedt før avtalen får ingen i ettertid — en EHF uten KID har ingen
betalingsreferanse i det hele tatt, så kjøperens system aldri tar fakturanummeret for en
KID.

Avtalen kan endres eller fjernes senere. Når det er utstedt dokumenter, minner kortet
deg på: *Utstedte fakturaer beholder KID-ene som ble beregnet under avtalen de ble
utstedt med. Be banken holde den gamle lengden gyldig til de er betalt.* En lengde neste
nummer ikke får plass i, lagres aldri (den røde advarselen over). Utstedelsen stopper
bare når fakturanumrene vokser forbi en lengde som passet da den ble lagret — *Neste
fakturanummer passer ikke lenger i KID-avtalens lengde. Endre KID-avtalen i
innstillingene.* Den gule advarselen om reserve er der for at det aldri skal komme
overraskende.

### Valutaer og kurser

En faktura er i NOK med mindre du slår på en annen valuta. NOK er fortsatt valutaen i
regnskapet: en faktura i euro bokføres i NOK etter kursen den ble utstedt med.

På kortet **Valutaer** — *Fakturaer i en annen valuta trenger IBAN og BIC. Kursene hentes
fra Norges Bank hver virkedag etter kl. 16.30; en kurs du legger inn, blir aldri
overskrevet.* — velger du valutaene under **Valutaer i tillegg til NOK**. Listen er
valutaene Norges Bank publiserer en daglig kurs for. Når du slår på en, lagres det med en
gang:

- Vantigo henter først valutaens kurser for de siste 30 dagene fra Norges Bank.
- Det avvises når selgeropplysningene mangler **IBAN** eller **BIC** — en kunde i
  utlandet betaler dit — og når ingen kurs innen 7 dager fra i dag ble funnet. Legg inn en
  kurs selv (nedenfor) og slå valutaen på igjen.

For hver valuta viser kortet når kursene sist ble hentet, eller hvorfor siste henting
feilet, og de sju siste kursene med hvor hver kom fra (**Norges Bank** eller **Lagt
inn**). **Hent nå** henter med en gang. For å bruke en egen kurs for en dag — Norges Bank
publiserte ingen, eller dere avtalte en annen — fyller du ut **Dag** og **Kurs (NOK per
enhet)** og klikker **Legg inn kurs**. En kurs du legger inn, erstatter Norges Banks for
den dagen og blir aldri overskrevet av en henting; fjern den med søppelbøtten for å gå
tilbake til Norges Banks, som Vantigo henter for den dagen med en gang. En faktura utstedt
med en kurs du har lagt inn, skriver den ut som avtalt kurs.

Når du slår av en valuta, beholder alle dokumenter som alt er i den, valutaen sin: åpne
utkast kan fortsatt utstedes.

### AvtaleGiro og KID

AvtaleGiro kjenner igjen betaleren på en KID som står fast i avtalen, så hver kunde har
en egen — **kunde-KID-en**: sifferet 9, kundenummeret fylt ut til lengden minus to, og så
kontrollsifferet. For at ingen fakturas KID noen gang skal bli lik en kundes, reserverer
AvtaleGiro det første sifferet i KID-en når den slås på: fra da av kan et fakturanummer
bruke lengden minus to sifre, og hver faktura-KID begynner med 0. Bryteren nektes —
*KID-en har ikke plass til kunde-KID-ene for AvtaleGiro. Avtal en lengre KID med
banken.* — når neste fakturanummer ikke ville passe, eller en utstedt fakturas KID
allerede begynner med 9; be banken om en lengre KID først. Den gule advarselen om plassen
i KID-en regner med det reserverte sifferet mens AvtaleGiro er på
([Sende som eFaktura](#sende-som-efaktura)).

### Mva-koder

Lenger ned på samme side lister **Mva-koder** hver kode med **Kode**, **Navn**,
**Kategori**, **SAF-T-kode** og **Sats i dag**. Vantigo legger inn de norske kodene fra
start (3 med 25 %, 31 med 15 %, 32 med 11,11 %, 33 med 12 %, og 0 %-kodene 5, 51, 52, 6
og 7), så de fleste bedrifter trenger ikke endre noe her.

- **Legg til en mva-kode** spør etter kode, navn, SAF-T-kode, kategori og en
  fritaksgrunn, og etter den første **Sats %** og dagen den **Gjelder fra**.
- Blyanten (**Rediger mva-kode …**) redigerer koden, navnet, fritaksgrunnen og — til
  linjer bruker den — kategorien og SAF-T-koden; boksen **Tilbys på nye linjer** tar en
  kode ut av redigeringens liste uten å røre linjene som alt bruker den. Bruker linjer
  en kode, *ligger kategorien og SAF-T-koden fast*: deaktiver den og opprett en ny.
- **Satsperioder** viser en kodes satser som daterte perioder. Oppgi **Ny sats %** og
  dagen den **Gjelder fra**, og klikk **Endre satsen fra denne datoen**; den forrige
  perioden avsluttes dagen før. Bare den siste perioden kan fjernes, og bare mens den
  ligger i framtiden. En sats kan ikke endres fra en dag på eller før et utstedt
  dokuments dato ([reglene](/en/reference/invoices/#endpoints)).

### Avgiftskategoriene i Produkter

Kortet **Avgiftskategoriene i Produkter**, under **Mva-koder**, sier hvilken mva-kode
hver avgiftskategori i Produkter faktureres med. Det lister hver kategori med en liste
**Mva-kode** ved siden av.

- Velg en kode i listen til en kategori, så lagres den med en gang; det er ingen
  **Lagre** å klikke på. Listen tilbyr kodene som tilbys på nye linjer, og kategoriens
  egen kode når den siden er tatt ut av listen, merket *(tilbys ikke lenger)*.
- Tøm listen (**Fjern mva-koden for …**), så har kategorien ingen mva-kode igjen.
- En kategori uten mva-kode har ingen: *det finnes ingen standard*. Ordre bekrefter ikke
  en ordrelinje i en slik kategori før den har fått en.
- Å ta en kode ut av listen (boksen **Tilbys på nye linjer** over) avvises ikke selv om
  en kategori bruker den, men kategorien regnes da som uten mva-kode til du velger en
  annen.

Navnene kommer fra Produkter. De krever at Produkter-modulen er på og tillatelsen
`products:tax-categories-view`; uten dem sier kortet fra, og lister kategoriene som
allerede har en mva-kode, med id-en sin, som **Avgiftskategori 4**. En kategori som
ikke lenger finnes i Produkter, blir stående, merket *(finnes ikke lenger i Produkter)*,
så du kan fjerne mva-koden dens ([koblingen](/en/reference/invoices/#tax-categories-and-vat-codes)).

### Arbeid til fakturering

Kortet **Arbeid til fakturering** på samme side — *Mva-koden hver type arbeid faktureres
med, og om nye fakturaer får timeliste* — holder det et utkast laget av arbeid starter
med ([Fakturere arbeid](#fakturere-arbeid)). Det lagres med sidens **Lagre**.

- **Mva-kode for timer**, **Mva-kode for utlegg** og **Mva-kode for milepæler**: koden
  linjene for hver type arbeid får. Alle tre er kode 3 (25 %) til du endrer dem. Listene
  tilbyr kodene som tilbys for nye linjer, og den lagrede når den siden er tatt ut av
  listen, merket *(tilbys ikke lenger)*; velg en annen før du fakturerer arbeid av den
  typen. Så lenge selgeren ikke er registrert i Merverdiavgiftsregisteret, faktureres all
  slags arbeid med kode 7 i stedet, uansett hva kortet sier.
- **Legg ved timeliste på nye fakturaer**: om et nytt fakturautkast får en timeliste i
  PDF-en med mindre du velger noe annet. Av til du slår det på.
- **Hvordan timelisten navngir hver person**: **Initialer (KN)** — standard; en ny «KN»
  blir «KN2» — **Person 1, Person 2**, nummerert i den rekkefølgen de står på timelisten,
  eller **Fullt navn**. *En timeliste viser kunden de ansattes arbeid. Initialer sier
  minst; som arbeidsgiver må du informere de ansatte.* Merket brukes når timelistens
  rader skrives, og en utstedt fakturas timeliste endres aldri
  ([timelisten](/en/reference/invoices/#the-timesheet)).

### Forbruk til fakturering

Kortet **Forbruk til fakturering** på samme side — *Mva-koden en strømlinje faktureres
med: den vanlige satsen, og fritaket for husholdninger i Nord-Norge* — holder de to
kodene et utkast laget av forbruk starter med ([Fakturere forbruk](#fakturere-forbruk)).
Det lagres med sidens **Lagre**.

- **Mva-kode for strøm**: koden for hver linje på et vanlig målepunkt — kraften,
  nettleien, avgiftene. Kode 3 (25 %) til du endrer den.
- **Mva-kode for avgiftsfri strøm (Nord-Norge)**: koden for hver linje til en husholdning
  i Nordland, Troms eller Finnmark, som ikke betaler merverdiavgift på strøm (mval.
  § 6-6). Vantigo legger inn kode **5N** for dette — *Fritatt – kraft til husholdninger i
  Nord-Norge 0 %*, med lovgrunnlaget skrevet på PDF-en — og den er standard (kode 5 der
  5N ikke kunne legges inn).

Energi avgjør hvilken av de to et målepunkt får, ut fra husholdningsbruk og postnummer,
og viser det på målepunktets side. Så lenge selgeren ikke er registrert i
Merverdiavgiftsregisteret, faktureres hver strømlinje med kode 7 i stedet, uansett hva
kortet sier ([mva-koder for energi](/en/reference/invoices/#vat-codes-for-energy)).

## Finne et dokument

**Fakturaer** i sidemenyen lister hvert utkast og hvert utstedte dokument: utkast først,
så etter nummer, nyeste først. Hver rad viser **Nummer** (eller *Utkast*), **Type**,
**Tilstand**, **Kunde**, **Fakturadato**, **Forfallsdato**, **Sum**, det som er
**Utestående** på en utstedt faktura, under **EHF** hvor et utstedt dokument står som
e-faktura: *Ikke sendt*, *I kø*, *Overlevert*, *Levert*, *Feilet*, *Ubekreftet* eller
*Avbrutt* ([hva hver betyr](#følg-sendingen-på-kortet-e-faktura-ehf)) — for et utkast er
den tom — og under **Prosjekt** koden til prosjektet dokumentets arbeid hører til, når
alt hører til ett. Klikk nummeret i en rad for å åpne dokumentet, eller et prosjekts kode
for å vise bare det prosjektets dokumenter: listen sier da *Prosjekt P-41*, og krysset ved
siden av (*Fjern prosjektfilteret*) viser alle igjen.

Snevre inn listen med knappene og feltene over den:

- **Status**: *Alle statuser*, *Utkast* eller *Utstedt*.
- **Type**: *Alle typer*, *Faktura* eller *Kreditnota*.
- **Tilstand**: *Alle tilstander*, *Åpen*, *Delvis betalt*, *Forfalt*, *Betalt* eller
  *Kreditert*. Bare en utstedt faktura har en av disse tilstandene; utkast og
  kreditnotaer treffer aldri filteret. På en telefon blir knappene en nedtrekksliste.
- **Kunde** — et søk blant kundene, arkiverte inkludert, siden dokumentene deres
  oppbevares. Feltet vises når du også har `customers:view`.
- **Søk** etter *Nummer eller kjøper*, og **Utstedt fra** / **Utstedt til** for et
  intervall av fakturadatoer.

Tilstandene bedømmes den dagen du ser, de lagres ikke: *Åpen* fram til forfallsdatoen,
*Forfalt* fra dagen etter, *Delvis betalt* når noe er registrert, *Betalt* når ingenting
er utestående, *Kreditert* når kreditnotaer dekker hele fakturaen
([hvordan tilstanden utledes](/en/reference/invoices/#payments-and-the-state-of-an-invoice)).

## Lage et utkast

Klikk **Ny faktura** øverst i listen. Knappen krever `invoices:create` og
`customers:view`, fordi kjøperen velges fra Kunder-appen. Velg **Kunde** — bare aktive
kunder tilbys — og klikk **Lag utkastet**. Utkastet åpnes i redigeringen med en gang.

Utkastet starter med det kundens faktureringsprofil i Kunder sier
([brukerveiledningen for Kunder](/nb/user/customers/)): **Deres referanse** er profilens
kjøperreferanse, og betalingsfristen er profilens, eller innstillingenes standard når
profilen ikke har noen. **Vår referanse** er ditt navn, og leveringen er i dag til du endrer den.

Utkastet kan avvises når kunden er slått sammen med en annen (*fakturer den i stedet*),
er arkivert, er sperret for fakturering eller ikke finnes lenger — de samme kontrollene
kjøres igjen ved hver lagring og ved utstedelse
([kundekontrollene](/en/reference/invoices/#drafts)).

Skal du fakturere timer, utlegg eller milepæler, start heller fra arbeidet: utkastet lages
med linjene sine ([Fakturere arbeid](#fakturere-arbeid)). Skal du fakturere en ordre, start
fra ordren ([Fakturere ordre](#fakturere-ordre)).

### Et utkast i en annen valuta

Når en valuta er slått på ([Valutaer og kurser](#valutaer-og-kurser)), viser utkastet
**Valuta**. Et nytt utkast får valutaen i kundens fakturaprofil når den valutaen er slått
på, ellers NOK; et utkast der kundens profil er i en annen valuta, sier fra om det. Ved
siden av viser utkastet kursen det summeres med, for eksempel *EUR/NOK 11,7234 · Norges
Bank 16.11.2026*: Norges Banks kurs for fakturadatoen, eller for siste virkedag før den,
hentet på nytt når du utsteder. **Bruk en annen kurs** tar en kurs du har avtalt med
kunden, med **Kursens dag**; la den stå tom for å gå tilbake til Norges Banks. Summene får
i tillegg **MVA i NOK** og **Sum i NOK**. Et utkast med ordrelinjer, arbeid eller
a konto-fradrag beholder valutaen det ble laget i. Arbeid, forbruk og hurtigfakturaen er
alltid i NOK.

### Merkevaren til et dokument

Hver faktura skrives ut i en merkevare ([Merkevare](/nb/admin/branding/#hvor-ellers-en-merkevare-gjelder)):
logoen, og merkevarens navn som ligger på dokumentets post. Et nytt utkast starter i kundens
**standardmerkevare**; en kunde uten egen merkevare får gruppens, og en kunde med ingen av delene
arbeidsområdets standardmerkevare ([Kunder: Merkevare](/nb/user/customers/#merkevare)). Fakturaen
som en faktureringskjøring, hurtigfakturaen eller en veiviser lager, starter på samme måte.

En faktura som lages fra ordrer starter i ordrenes merkevare
([Ordre: merkevaren til et tilbud eller en ordre](/nb/user/orders/#merkevaren-til-et-tilbud-eller-en-ordre)),
når alle ordrene på den ble bekreftet i den samme og merkevaren fortsatt er publisert; ordrer med
ulike merkevarer, eller en ordre hvis merkevare er arkivert i mellomtiden, overlater valget til
kundens vanlige rekkefølge, og det arkiverte tilfellet sier fra i varselet under.

Vil du skrive ut ett dokument i en annen merkevare, velg den i **Merkevare** i editoren. Feltet
tilbyr de publiserte merkevarene, standard først, og valget gjelder bare dette dokumentet; det
endrer ikke kunden. Å lagre uten å røre feltet lar merkevaren stå, og å bytte kunde flytter en
merkevare du ikke selv valgte til den nye kundens standard. Under feltet står det at selgerens
juridiske navn, organisasjonsnummer og bankkonto er de samme i alle merkevarer: en merkevare
endrer dokumentets utseende, aldri hvem som sender det.

Er merkevaren utkastet ville brukt arkivert i mellomtiden, sier et gult varsel fra — *Merkevaren
som er valgt for denne kunden er arkivert eller ikke lenger publisert* — og fakturaen utstedes i
neste merkevare i rekkefølgen, med mindre du velger en annen her. Forhåndsvisningen av et utkast
viser merkevarens logo slik den er nå.

Når du utsteder fakturaen, kopieres merkevarens navn og logo over på den. PDF-en,
påminnelsesbrevene og e-postene skriver deretter ut den kopien for godt: å gi merkevaren nytt
navn, arkivere den, bytte logo eller kjøre en kampanje i den endrer ikke noe som allerede er
utstedt, og en kampanjes utseende vises aldri på et dokument. En kreditnota beholder fakturaens
merkevare. Åpner du en utstedt faktura, står det *Merkevare: …* i detaljene.

Logoen er merkevarens **ordmerke** når den har et, ellers merket for lyse bakgrunner. En merkevare
uten noen av dem skriver ut selgerens logo fra fakturainnstillingene ([logoen](#logoen)); det
gjør også en faktura som ble utstedt da merkevarens logo ikke kunne leses.

## Fakturere arbeid

Timene som er godkjent i Timer, utleggene som er klare til fakturering i Utlegg og
faktureringsmilepælene som er klare til fakturering i Prosjekter, blir fakturalinjer her
uten at noe tastes inn på nytt: du velger arbeidet, Vantigo skriver linjene, og
utstedelsen merker arbeidet som fakturert i appen det kom fra
([slik virker det](/en/reference/invoices/#invoicing-work)).

### Hvor det ufakturerte arbeidet står

- På en kundes side starter fanen **Fakturaer** med kortet **Ufakturert arbeid** —
  *Godkjente timer, fakturerbare utlegg og milepæler klare til fakturering som ennå ikke
  står på en faktura. Velg hva som skal faktureres.* — som viser arbeidet på alle
  prosjektene som faktureres den kunden, over kundens dokumenter.
- På et prosjekts side viser fanen **Fakturagrunnlag** — den siste, etter **Timer** og
  **Utlegg** — det samme kortet for det ene prosjektet. Et prosjekt som ikke fakturerer
  noen kunde, sier *Dette prosjektet fakturerer ingen kunde, så arbeidet kan ikke
  faktureres herfra.* På fanen **Økonomi** lenker faktureringsplanen dit: **Fakturer
  arbeidet**.

Begge krever `invoices:access` og `invoices:create`, med Fakturaer-modulen slått på. Er
ingen modul som registrerer arbeid — Timer, Utlegg eller Prosjekter — slått på, vises
ikke kortet på kunden i det hele tatt, og prosjektets fane sier *Ingen modul som
registrerer fakturerbart arbeid — Timer, Utlegg eller Prosjekter — er slått på.* Venter
ingenting, sier kortet *Ingenting å fakturere*.

### Lese kortet

Arbeidet grupperes per prosjekt — en overskrift som *P-41 · Apollo*, med merket
**Fastpris** eller **Ikke fakturerbart** når prosjektet er det — og innenfor et prosjekt i
opptil tre tabeller:

- **Timer**: **Dato**, **Person**, **Arbeidstype**, **Timer** med satsen de faktureres
  med (*4 t à NOK 1 200,00*) og **Beløp**. En arbeidstype med påslag faktureres med sin
  egen sats.
- **Utlegg**: **Dato**, **Type** — **Utlegg**, **Kjøregodtgjørelse** eller
  **Leverandørfaktura** — **Beskrivelse** (en leverandørfakturas starter med leverandøren
  og fakturanummeret), **Avstand** for kjøregodtgjørelse, og **Beløp**, prisen for kunden
  med eventuelt påslag.
- **Milepæler**: **Dato**, dagen den ble klar til fakturering, **Milepæl**,
  **Beskrivelse** og **Beløp**.

En rad som ikke kan velges, er nedtonet, og **Hvorfor ikke** sier hvorfor:

| Hvorfor ikke | Hva det betyr |
| --- | --- |
| *Fastprisprosjekt: timene vises, men faktureres ikke* | Et fastprisprosjekt fakturerer milepælene sine; timene står der for å sammenlignes med planen. |
| *Prosjektet er ikke fakturerbart* | Prosjektet fakturerer ingen — det kan ha endret seg etter at arbeidet ble godkjent. |
| *Ikke i NOK* | Vantigo fakturerer bare i NOK. |
| *Prosjektet fakturerer ingen kunde* | På et prosjekts fane: prosjektet har ingen kunde å fakturere. |
| **På utkast 12** eller **På faktura 1042** | Et utkast holder det allerede, eller en faktura har fakturert det. Lenken åpner dokumentet. |

Under tabellene er *Klart til fakturering: NOK 48 500,00* det som kan velges, per valuta.
Kortet advarer også, uten å stoppe noe:

- på et prosjekt: *Noe av arbeidet på dette prosjektet ble levert for mer enn en måned
  siden; loven krever faktura senest en måned etter levering*;
- på en leverandørfaktura: *En leverandørfaktura med denne leverandøren og dette nummeret
  er allerede fakturert, eller står her to ganger. Sjekk at den ikke faktureres dobbelt*;
- øverst: *Ikke alt arbeidet vises: det er mer enn én lesing kan vise. Fakturer noe av
  det, eller vis til en tidligere dato, for å se resten.*

### Lag et utkast av det

Kryss av radene som skal faktureres, eller boksen øverst i en tabell for å velge alle
radene i den. Linjen ved siden av knappen teller det du har valgt — *3 valgt: NOK
14 500,00*. Klikk **Fakturer det valgte arbeidet**. På en kundes fane tilbys knappen
bare for en aktiv kunde, slik **Ny faktura** gjør: aldri for en som er arkivert, sperret
for fakturering, slått sammen eller anonymisert.

Dialogen **Fakturer arbeidet** gjentar det som er valgt, og spør om:

- **Linjer** — hvordan arbeidet grupperes i linjer, hvert valg med antallet linjer det
  ville gitt (*— 3 linjer*): **Én linje per prosjekt** (standard), **Per arbeidstype**,
  **Per person**, **Per dag** eller **Spesifisert**, én linje per føring. *Timer med ulike
  satser blir alltid egne linjer, og hver milepæl blir en egen linje*; utlegg blir én
  linje per type utlegg, unntatt spesifisert. Linjene skrives på kundens språk —
  «Konsulenttimer, Apollo, september 2026» eller «Consulting hours, Apollo, September
  2026» — og kan redigeres etterpå som alle andre linjer
  ([linjetekstene](/en/reference/invoices/#from-work-to-a-draft)).
- **Legg ved timeliste i PDF-en** — vises når timer er valgt: *Én rad per timeføring:
  dato, person, arbeidstype og timer — aldri notatet på føringen.* Den starter slik
  innstillingene sier for et nytt utkast, og slik utkastet har den når du legger til i et
  ([timelisten](#timelisten)).
- **Mva-kode for timer**, **Mva-kode for utlegg**, **Mva-kode for milepæler** — én for
  hver type som er valgt, med kodene på kortet **Arbeid til fakturering** i
  innstillingene som utgangspunkt, eller kode 7 for alle typer så lenge selgeren ikke er
  mva-registrert. Et viderefakturert utlegg får koden som velges her, aldri mvaen på
  kvitteringen. Vantigo har ikke «utlegg» i merverdiavgiftslovens forstand: en kostnad
  som sendes videre til kunden, er et salg som alle andre.
- **Levert fra** og **Levert til** — *Står den tom, går leveransen fra første til siste
  dag med arbeid.*
- **Merknad** — skrives på fakturaen. Står den tom, og noe av arbeidet er gitt tilbake av
  en kreditnota før, får utkastet en merknad om hva det erstatter — *Erstatter faktura
  1001, kreditert med kreditnota 1002* eller *Replaces invoice 1001, credited by credit
  note 1002*, på kundens språk — som du kan endre på utkastet.
- **Legg arbeidet på** — **Et nytt utkast**, eller et av kundens fakturautkast, vist som
  *Utkast 12 — NOK 9 000,00*. Har kunden mer enn 100 utkast, sier feltet *Bare 100 av
  kundens utkast vises; de andre tilbys ikke her.*

Klikk **Opprett utkast**, eller **Legg til i utkast 12**. Utkastet åpnes. Et nytt utkast
får kundens referanse og betalingsfrist slik **Ny faktura** gir dem. Legges arbeidet til
et utkast, kommer det etter linjene utkastet alt har; utkastet beholder sitt eget
toppfelt og sin merknad, leveringsperioden utvides til å dekke det nye arbeidet med
mindre du oppga en, og timelisten blir slik boksen sa.

### Når veiviseren avviser

Ingenting lages, og dialogen sier *Kunne ikke fakturere arbeidet* og hvorfor:

- *Noe av dette arbeidet ligger allerede på et annet utkast eller en utstedt faktura*,
  med en lenke til dokumentet — noen tok det i mellomtiden.
- *Noe av det valgte arbeidet er endret siden det ble vist. Les arbeidet på nytt og
  velg.*
- *Noe av det valgte arbeidet kan ikke lenger faktureres: godkjenningen er trukket, det er
  fakturert et annet sted, eller modulen er slått av. Les arbeidet på nytt.*
- *Noe av det valgte arbeidet ligger på et fastpris- eller ikke-fakturerbart prosjekt, så
  det kan ikke faktureres.*
- *Noe av det valgte arbeidet hører til et prosjekt som ikke fakturerer denne kunden.*
- *Det valgte arbeidet er i mer enn én valuta, og én faktura er i én valuta*, eller *Det
  valgte arbeidet er ikke i NOK, den eneste valutaen denne modulen fakturerer i.*
- *Arbeid faktureres per prosjekt, og Prosjekter-modulen er slått av.*
- *Ett dokument kan holde høyst 5 000 arbeidsposter. Velg færre, eller lag et nytt
  utkast.*
- *Gruppert slik blir arbeidet mer enn 500 linjer. Velg en grovere gruppering* — og
  dialogen bytter til den fineste grupperingen som får plass, og sier for eksempel
  *«Per dag» får plass innenfor 500 linjer, så linjene grupperes nå slik.*
- Kunden er slått sammen, arkivert, sperret for fakturering eller borte, som for **Ny
  faktura**; eller utkastet du la til i, ble lagret av noen andre i mellomtiden.

Gjelder avvisningen arbeidet, nevner varselet det — *Arbeidet som ble avvist: …* — og
listen leses på nytt, så arbeid som ikke lenger kan faktureres, faller ut av det du
valgte. Sjekk valget og klikk knappen igjen.

## Fakturere forbruk

Når Energi-modulen er slått på, blir strømmen en kunde har brukt, fakturalinjer her:
Energi priser forbruket på hvert målepunkt per faktureringsperiode — en *avregning*,
etter spotprisene og tariffene — og Vantigo skriver én linje for hvert priselement i den,
på kundens språk, og merker avregningen som fakturert når fakturaen utstedes
([slik virker det](/en/reference/invoices/#invoicing-consumption)). Som fakturering av
arbeid krever det `invoices:access` og `invoices:create`.

### Hvor forbruket som skal faktureres, står

På en kundes side viser fanen **Fakturaer** kortet **Forbruk** — *Målepunkter med
faktureringsperioder som er avsluttet og ikke fakturert ennå.* — under **Ufakturert
arbeid**. Er Energi-modulen slått av, vises ikke kortet. Én rad per leveranse:

- **Målepunkt** (målepunkt-ID-en) og **Adresse**;
- **Fakturering** — **Månedlig**, **Kvartalsvis** eller **Årlig**, slik
  leveranseperioden er satt opp i Energi;
- **Fakturert til og med** — den siste dagen som alt er fakturert, eller *Aldri
  fakturert*;
- **Forfalte perioder** — hvor mange avsluttede faktureringsperioder som ikke er
  fakturert;
- **Status** — *Klar til fakturering*, eller hvorfor den første forfalte perioden ikke
  kan faktureres ennå: *Faktureringsperioden er fortsatt åpen*, *Ingen tariff gjelder*,
  *Ikke noe forbruk i perioden*, *Avlesninger mangler*, *Spotpriser mangler* eller
  *Spotprisene er fortsatt foreløpige*. Rett det i Energi — gi leveransen en tariff,
  importer avlesningene eller prisene — så viser kortet den klar neste gang; her trenger
  du ikke gjøre noe.

Venter ingenting, sier kortet *Ikke noe forbruk å fakturere*. Kortet bare leser: ingenting
avregnes før du åpner veiviseren.

### Lag et utkast av det

Klikk **Fra forbruk** (vises bare for en aktiv kunde). Dialogen **Fakturer forbruk** spør om:

- **Faktureringsperioder som slutter senest** — i dag med mindre du endrer det. *Hver
  faktureringsperiode som er avsluttet innen denne dagen og ikke fakturert, avregnes og
  vises.* Endrer du dagen, avregnes det på nytt.
- **Avregningene**, per målepunkt, med ID og adresse som overskrift (*707057500012345678 · Storgata 1, 9008 Tromsø*): hver
  faktureringsperiode med kWh, beløp og linjer — kraften, nettleiens dag og natt,
  kapasitetsleddet per måned, fastbeløpene og avgiftene — og *Korreksjon* på en som
  korrigerer en periode som er fakturert før. *Forbruket er delvis stipulert* når noen
  avlesninger er stipulert. Hver avregning som kan faktureres, er krysset av; fjern
  krysset på dem som skal vente. En som ikke kan velges, sier hvorfor: hva som stopper
  den, dokumentet som alt holder den (**På utkast 12**, **På faktura 1042**), eller
  *Årlig fakturering av en person, som skal faktureres minst kvartalsvis* — en forbruker
  skal faktureres minst hvert kvartal, så endre leveransens fakturering i Energi.
- **Mva-kode for strøm** og **Mva-kode for avgiftsfri strøm (Nord-Norge)** — med kodene
  på kortet **Forbruk til fakturering** i innstillingene som utgangspunkt, eller kode 7
  for begge så lenge selgeren ikke er mva-registrert. Hver linje får en av de to etter
  målepunktet sitt. Hver vises bare når en avkrysset avregning har en linje den gjelder for.
- **Merknad** — *Skrives på fakturaen. Står den tom, foreslås en merknad om fakturaen den
  erstatter når forbruket er kreditert før.*
- **Legg forbruket på** — **Et nytt utkast**, eller et av kundens fakturautkast.

Klikk **Opprett utkast**, eller **Legg til i utkast 12**. Utkastet åpnes; legges forbruket
til et utkast, sier meldingen *Forbruket er lagt til i utkastet*.

### Slik ser utkastet ut

- **Én linje per priselement**, på kundens språk — «Strøm (dag), 707057500012345678
  Storgata 1, 9008 Tromsø, oktober 2026» eller «… October 2026»: elementets eget navn,
  dag- eller nattleddet eller måneden der det gjelder, målepunktet, adressen og
  perioden. Antallet er kWh, månedene eller årene, og enhetsprisen kan ha opptil åtte
  desimaler, slik at hver linjes beløp er nøyaktig beløpet Energi avregnet.
- **En korreksjon** — en periode som er fakturert før, der avlesninger eller priser er
  endret siden — faktureres som differansen: én linje per element som er endret, *1 stk*
  til differansen (eller *-1 stk* når det er penger tilbake), med en tekst som begynner
  med «Korreksjon» / «Correction» og gir differansen i kWh og fakturaen som fakturerte
  perioden, *tidligere fakturert 1042* / *previously invoiced 1042*. Fakturaen som helhet
  må fortsatt bli mer enn null.
- **Leveringsperioden** går fra første til siste avregnede dag.
- **PDF-en** skriver, over hvert målepunkts linjer, en blokk med **Målepunkt-ID**,
  **Adresse**, **Prisområde**, **Avtale**, **Periode** og **Forbruk** i kWh — med
  korreksjonens differanse ved siden av — og *Forbruket er delvis stipulert* der det er
  det. En faktura til en privatperson slutter med *Prisene på strøm kan sammenlignes på
  strømpris.no. Klager kan rettes til Elklagenemnda, elklagenemnda.no* (på engelsk for en
  engelskspråklig kunde). Som EHF bærer hver linje målepunkt-ID-en.

Under hver linje viser redigeringen avregningen den fakturerer — målepunktet, perioden,
kWh og beløpet.

### Redigere et utkast av forbruk

Rediger linjene som på ethvert utkast ([Arbeidet på et utkast](#arbeidet-på-et-utkast)),
med to ting i tankene:

- **En avregnings linjer holdes sammen.** Du kan endre tekst, antall eller pris, fjerne
  noen av dem eller flytte dem samlet, men ikke sette andre linjer mellom dem: **Lagre**
  avviser det. Fjerner du alle linjene til en avregning, gis den tilbake — ufakturert
  igjen etter **Lagre**, slik arbeid blir. En korreksjonslinje kan ikke ha rabatt.
- **Oppdater arbeidet** avregner utkastets forbruk på nytt og skriver linjene på nytt fra
  Energis tall nå, i stedet for linjene du har redigert; en avregning som ikke lenger kan
  faktureres, faller bort og nevnes som frigitt. Er avlesninger eller priser endret etter
  at utkastet ble laget, sier linjene og **Verdt å se på** at arbeidet er endret: oppdater,
  ellers avviser utstedelsen det.

### Utstede og kreditere det

**Utsted** som enhver faktura. Utstedelsen merker hver avregning som fakturert i Energi,
der målepunktets kort **Oppgjør** så viser fakturanummeret. Den avvises, med linjen
nevnt, når en avregning er endret siden utkastet ble laget, ikke lenger kan faktureres
eller nå hører til en annen kunde: oppdater og utsted igjen. Prosjekter-modulen trenger
ikke være slått på for et utkast med bare forbruk.

**Krediter** en forbruksfaktura som enhver annen. En avregning gis tilbake — ufakturert
igjen, avregnet på nytt neste gang — først når hver eneste av linjene dens er returnert i sin helhet — av denne kreditnotaen eller de før den; en linje på 0,00 trenger ikke å returneres. Returneres bare noen av dem, forblir avregningen fakturert til resten er det.
Avlesninger eller priser som endres etter at en periode er fakturert, trenger ingen
kreditnota: Energi lager selv en korreksjon av differansen, og den dukker opp i
veiviseren.

### Når veiviseren avviser

Ingenting lages, og dialogen sier *Kunne ikke fakturere forbruket* og hvorfor:
Energi-modulen er slått av; *En valgt avregning kan ikke faktureres ennå*; *En valgt
avregning gjelder årlig levering til en person, og en forbruker skal faktureres minst
kvartalsvis*; *Ingenting er igjen å fakturere til og med denne dagen*; en valgt
avregning ligger allerede på et annet dokument, tilhører en annen kunde, kan ikke lenger
faktureres eller er ikke i NOK; avregningene gir mer enn 500 linjer sammen med utkastets
egne (velg færre, eller lag et nytt utkast); eller kunden kan ikke faktureres, som for
**Ny faktura**. Gjelder avvisningen én avregning, nevner varselet den — *Avregningen som
ble avvist: …*.

### Kjør fakturering for alle kunder

En **fakturakjøring** fakturerer forbruket til alle kunder som har noe som skal
faktureres — eller til kundene du nevner — i én omgang: Vantigo lager én faktura per
kunde, akkurat slik **Fra forbruk** ville gjort, og utsteder den hvis du ber om det
([slik virker det](/en/reference/invoices/#billing-runs)). Det krever `invoices:create`,
og `invoices:issue` for å utstede fakturaene. Bare én kjøring går om gangen.

1. Åpne **Fakturakjøringer** i sidemenyen og klikk **Ny fakturakjøring**.
   Med Ordre-modulen slått på velger du under **Hva som faktureres**: **Forbruk**, slik det
   er beskrevet her, eller **Ordre**, som også tar abonnement
   ([En fakturakjøring av ordre](#en-fakturakjøring-av-ordre)).
2. **Avregningsperioder som slutter på eller før** — i dag med mindre du endrer det.
3. Kryss av for **Utsted fakturaene** for å få hver faktura utstedt så snart den er
   laget, eller la være for å få bare utkast, som du ser over og utsteder selv. Valget
   vises bare hvis du kan utstede.
4. **Kunde-ID-er** — la feltet stå tomt for å fakturere alle kunder med forbruk som
   skal faktureres til og med dagen, eller skriv ID-ene til kundene for å fakturere bare
   dem.
5. Klikk **Start kjøringen**. Den åpnes på sin egen side og går gjennom kundene i bakgrunnen;
   siden følger den underveis, og det gjør listen over **Fakturakjøringer** også, av seg
   selv og uten at du laster siden på nytt. Er den levende forbindelsen ikke tilgjengelig,
   oppdateres de i stedet hvert par sekund.

Kjøringen avvises, og ingenting lages, når Energi-modulen er slått av, når en annen
kjøring ikke er ferdig, når ingenting skal faktureres til og med dagen, eller når mer
enn 5 000 leveranser skal faktureres — nevn da kundene, i flere kjøringer.

**Kjøringens side** viser hva den fakturerer, dagen, om den utsteder, statusen — **I kø**, **Kjører**,
**Ferdig** eller **Avbrutt** — og hvor mange kunder som endte på hver måte, og så én rad per kunde,
som du kan filtrere på utfall:

- **Utkast laget** eller **Utstedt** — fakturaen den laget, som lenke. En kunde med for
  mange linjer til én faktura får flere, delt etter målepunkt.
- **Hoppet over** — kunden kunne ikke faktureres, og raden sier hvorfor med ord, slik
  veiviseren ville gjort: ingenting skulle faktureres; eller *Det som er igjen å fakturere
  til og med kjøringens dag, ligger allerede på fakturautkast. Utsted eller slett de
  utkastene.* — en tidligere kjøring eller noen andre laget utkast som ingen har utstedt, og
  ingen kjøring tar det forbruket før de er utstedt eller slettet; eller et målepunkt er ikke klart
  ennå — raden nevner målepunktet, for eksempel når faktureringsperioden fortsatt er
  åpen, avlesninger eller spotpriser mangler, eller det er årlig fakturering av en
  person — eller ett målepunkt alene blir mer enn 500 linjer, eller det er mer enn 5 000
  avregninger å fakturere. Rett det i Energi og fakturer kunden senere, fra kortet eller i en ny kjøring.
- **Feilet** — fakturaen ble laget, men kunne ikke utstedes (grunnen står der);
  utkastet blir liggende og er lenket, så du kan rette det og utstede for hånd. En kunde
  som gang på gang støtte på en feil, feiler også, etter tre forsøk.

En faktura kjøringen laget, er en vanlig faktura: et utkast kan redigeres eller
slettes — et slettet utkast vises ikke lenger på kjøringen — og en utstedt faktura
krediteres som enhver annen.

**Avbryt kjøringen** stopper en kjøring som ikke er ferdig: kundene den ikke har nådd
ennå, blir **Avbrutt**, og den som faktureres akkurat da, gjøres ferdig. Det som er laget,
blir stående.

**Sending er ikke en del av kjøringen.** Når kjøringen er ferdig, sender **Send alle** på
siden hvert dokument den utstedte, hvert slik kunden får fakturaer
([Sende mange dokumenter på en gang](#sende-mange-dokumenter-på-en-gang)). Du kan også sende
hvert fra dokumentet, på e-post, som EHF eller som eFaktura.

## Fakturere ordre

Når Ordre-modulen er slått på, blir en bekreftet ordre fakturalinjer her: du velger
ordrene, hvor mye av hver linje som skal faktureres, og om en kundes ordre skal samles på
én faktura. Utkastet **holder** antallene det fakturerer, så de ikke tilbys to ganger;
utstedelsen merker dem som fakturert på ordren, og en kreditnota gir dem tilbake
([slik virker det](/en/reference/invoices/#invoicing-orders)). Det krever
`invoices:access` og `invoices:create`; rettighetene i Ordre kreves ikke.

### Fakturer fra ordre

Åpne veiviseren fra ordren — **Fakturer** på en bekreftet ordre i Ordre
([Fakturer en ordre](/nb/user/orders/#fakturer-en-ordre)) — eller med **Fra ordre** ved
siden av **Ny faktura** øverst i fakturalisten, som vises når Ordre-modulen er slått på.
**Fakturer fra ordre** har tre steg:

1. **Ordre.** Fra en ordre er den allerede valgt. Ellers velger du **Legg til en kunde** —
   én eller flere — og hver ordre deres med linjer som gjenstår å fakturere, vises med
   nummer, **Deres ref.** og **Levering**-dato, avkrysset. Fjern krysset for dem som skal
   vente. En ordre som ikke kan faktureres nå, er grået ut og sier hvorfor: *Ordren er et
   utkast: bekreft den før den faktureres.*, *Ordren er satt på vent.* eller — for en ordre
   i en valuta som verken er NOK eller slått på i fakturainnstillingene — *Ordren er i en
   valuta som ikke er slått på i innstillingene.*
2. **Linjer.** Linjene til hver valgte ordre, med **Gjenstår å fakturere**, **Faktureres
   nå**, **Gjenstår etter**, enhetsprisen og **Beløp**. **Faktureres nå** starter med alt
   som gjenstår. Sett det ned for å fakturere deler av en linje — **delfakturering**: det
   som gjenstår, blir stående på ordren til senere. Sett det til 0 for å la linjen være.
   Nederst summeres linjene som er valgt.
3. **Fakturaer.** **Én faktura per ordre** eller **Samlefaktura per kunde**: en kundes
   ordre samles på én faktura når de har samme valuta, deres referanse, prosjekt,
   betalingsbetingelser og leveringsadresse — en faktura oppgir ett leveringssted, og en
   adresse skrevet med andre mellomrom eller store bokstaver er det samme stedet. Steget
   viser fakturaene som lages, og sier hva som holdt to av en kundes ordre atskilt —
   *Holdes atskilt fra kundens andre faktura på grunn av leveringsadresse.*

En kundes **abonnement** vises ved siden av ordrene, med periodene som skal faktureres i
dag — *Abonnement 3001 – januar 2027, februar 2027*
([Abonnement](/nb/user/orders/#abonnement)). Et abonnements perioder faktureres hele: i
steget **Linjer** er hver periode en egen linje, *Support – januar 2027*, uten antall å
sette ned; fjern krysset for abonnementet for å vente med det. Med **Samlefaktura per
kunde** samles en kundes ordre og abonnement på én faktura der de stemmer overens, som
ordre gjør.

Velg **Lag utkastene**. Ett utkast åpnes med en gang; flere listes opp — *Utkast 1042:
ordre 2210* — så du kan åpne og sjekke dem ett for ett. Ingenting er utstedt ennå.

### Slik ser utkastet ut

- **Én linje per ordrelinje** du valgte, med ordrelinjens tekst, antallet du fakturerte,
  enheten, prisen — med opptil åtte desimaler, nøyaktig ordrens — rabatten og mva-koden.
  Under linjen viser redigeringen hvilken ordrelinje den fakturerer. En ordre som
  faktureres fullt ut på én faktura, får samme sum som ordren, på øret.
- **På en samlefaktura** innledes linjene til hver ordre med en tekstlinje, *Ordre 2210,
  Deres ref. PO-1* — *Order 2210, your ref. PO-1* for en kunde som faktureres på engelsk —
  1 × 0,00.
- **Hodet** får ordrenes **Deres referanse** (ellers kundens kjøperreferanse),
  betalingsbetingelsene deres, ordrenummeret som **Ordrereferanse** når fakturaen har én
  ordre, den seneste leveringsdatoen blant ordrene (i dag når ingen har en),
  leveringsadressen når alle ordrene har den samme fullstendige, og ordrenes prosjekt.
- **Et abonnements periode** er en linje med abonnementslinjens tekst og perioden —
  *Support, januar 2027* — og leveringen i hodet er en **Leveringsperiode** fra første
  periodes første dag til siste periodes siste. En forholdsmessig første periode — og en
  siste periode fordelt forholdsmessig til abonnementets sluttdato, som går til
  sluttdatoen (*Support, 1.–15. aug. 2026*) — fakturerer sin andel med en enhetspris på
  opptil åtte desimaler, uten rabatt. På en
  samlefaktura innledes et abonnements linjer med *Abonnement 3001* (*Subscription 3001*
  på engelsk).

### Redigere, slette, utstede og kreditere det

- **Rediger det** som et hvilket som helst utkast, med én regel: en linje som fakturerer en
  ordre, beholder ordrelinjens antall, enhetspris, rabatt og mva-kode — de feltene er
  låst, og bare beskrivelsen kan endres. For å fakturere et annet antall fjerner du
  linjen og fakturerer ordren på nytt. Fjerner du en linje, gis antallet tilbake til
  ordren ved **Lagre**, og ordren tilbyr det til fakturering igjen.
- **Slett utkastet**, så går alle antallene det holdt, tilbake til ordrene med en gang.
  Svarer ikke Ordre akkurat da, gir Vantigo dem tilbake av seg selv i løpet av den neste
  timen eller så. Et utkast du beholder, holder antallene sine så lenge det finnes.
- **Utsted det** som en hvilken som helst faktura. Utstedelsen merker linjene som
  fakturert på ordrene: kortet **Fakturaer** på hver ordre viser fakturaen. Den avvises,
  med linjen nevnt, når ordrelinjen er endret siden utkastet ble laget — noen har frigjort
  det fakturautkastet holder i Ordre, for eksempel, eller ordren er satt på vent — eller
  når linjen ikke lenger fakturerer det ordren satte av. Slett utkastet og fakturer ordren
  på nytt.
- **Krediter det** som en hvilken som helst faktura. Hver linje en kreditnota returnerer
  fullt ut — alene eller sammen med kreditnotaene før den — gir antallet tilbake til
  ordren, så det kan faktureres igjen.

Prosjekter-modulen trenger ikke være slått på for en faktura av ordre, selv når ordren har
et prosjekt.

### En fakturakjøring av ordre

En fakturakjøring kan fakturere **ordre og abonnement** i stedet for forbruk: hver
ordrelinje som gjenstår å fakturere, og hver abonnementsperiode til fakturering, for alle
kunder — eller kundene du nevner — i én omgang. Den kan også ta bare det ene eller det
andre: for eksempel abonnement den første i måneden og ordre hver fredag.

1. **Fakturakjøringer** → **Ny fakturakjøring**, og velg **Ordre** under **Hva som
   faktureres**.
2. **Ordre, abonnement eller begge deler** — **Ordre og abonnement** med mindre du velger
   **Bare ordre** eller **Bare abonnement**. Det kjøringen ikke tar, blir stående som det
   er: det tilbys fortsatt i **Fakturer fra ordre**, og en senere kjøring kan ta det. En
   ordre uten leveringsdato er alltid til fakturering, så velg **Bare abonnement** når åpne
   ordre skal vente.
3. **Ordre levert og perioder til fakturering på eller før** — i dag med mindre du endrer
   det. Hver ordrelinje som gjenstår å fakturere på en ordre levert innen denne dagen, eller
   uten leveringsdato, og hver abonnementsperiode som skal faktureres innen denne dagen,
   faktureres i sin helhet. Feltet heter det du valgte.
4. **Samle kundens ordre og abonnement (samlefaktura)** — med kryss samles de på én faktura
   der de har samme valuta, deres referanse, prosjekt, betalingsbetingelser og
   leveringsadresse; uten kryss får hver ordre og hvert abonnement sin egen.
5. **Utsted fakturaene** og **Kunde-ID-er** som for forbruk, og så **Start kjøringen**.

Et abonnement faktureres for hver periode som skal faktureres
til og med kjøringens dag — første dag på eller før den ved forskuddsfakturering, siste
dag ved etterskuddsfakturering — og ingen som starter mer enn tolv måneder fram. Listen
over **Fakturakjøringer** og kjøringens side sier hva hver kjøring fakturerer.

En ordre på vent eller som fortsatt er et utkast, tas ikke med. Det gjør heller ikke en
ordre i en valuta som verken er NOK eller slått på i fakturainnstillingene: kundens rad nevner den —
*Orders 2212 (EUR) are in a currency not turned on in the settings …* — og blir **Hoppet
over** med *Valutaen er ikke slått på i innstillingene.* når ingenting annet skulle
faktureres. En ordre i en valuta som er slått på, faktureres i den, på en egen faktura.
Kjøringen avvises når Ordre-modulen er slått av, eller når ingenting av det du valgte, skal
faktureres — *Ingen kunde har abonnementsperioder som gjenstår å fakturere til og med den
dagen.* En kundes rad blir
**Hoppet over**, med grunnen i ord, når ingenting gjenstår for kunden — *Det kunden
har igjen å fakturere, ligger allerede på fakturautkast. Utsted eller slett de
utkastene.* når utkast holder det — eller en ordre eller en linje ikke kan faktureres. En
kunde som kjøringen prøver på nytt etter et avbrudd, faktureres fullt ut: det det
avbrutte forsøket hadde tatt, gis tilbake først.

Når kjøringen er ferdig, sender **Send alle** på siden fakturaene den utstedte
([Sende mange dokumenter på en gang](#sende-mange-dokumenter-på-en-gang)).

### Når veiviseren for ordre avviser

Ingenting lages, og siden sier *Kunne ikke fakturere ordrene* og hvorfor, med ordren og
linjen når det gjelder én — *Ordre 2210, linje 3: …*:

- *Ordre-modulen er slått av, så ingen ordre kan faktureres.*
- *Ordren er et utkast eller satt på vent, og kan ikke faktureres nå.*
- *Det er mer enn det som gjenstår å fakturere på linjen. Sett ned antallet.* — noen har
  fakturert deler av den i mellomtiden.
- *Linjen kan ikke lenger faktureres: den er allerede fakturert, eller ordren er endret.*
- en ordre er i en valuta som ikke er slått på i innstillingene (velg bare ordrene veiviseren tilbyr), mva-koden på linjen tilbys ikke lenger, en faktura ville fått mer
  enn 500 linjer (velg færre linjer, eller én faktura per ordre), eller kunden kan ikke
  faktureres, som for **Ny faktura**.

## Redigere og slette et utkast

Redigeringen viser utkastet under overskriften **Faktura — Utkast** med kjøperen,
leveringen, referansene, linjene og merknadene. Endringer holdes i nettleseren til du
klikker **Lagre**; mens det finnes ulagrede endringer, sier en linje *Lagre endringene
før du forhåndsviser eller utsteder*.

- **Kunde** kan byttes til en annen aktiv kunde, aldri tømmes.
- **Levering** er **En dag** med en **Leveringsdato**, eller en **Leveringsperiode** med
  **Levert fra** og **Levert til** — begge ender, ellers venter Lagre. Uten levering kan
  utkastet lagres, men ikke utstedes (*Leveringsdato eller -periode må fylles ut før
  dokumentet kan utstedes*). Kryss av **Levert et annet sted enn kjøperens adresse** for
  å oppgi et leveringssted, som bare da skrives på dokumentet.
- **Deres referanse** (kjøperens; mens det er tomt, sier feltet at en EHF-faktura vil
  trenge det), **Vår referanse**, **Ordrereferanse** og **Betalingsfrist (dager)**, 0 til
  365. Forfallsdatoen er fakturadatoen pluss fristen, fastsatt ved utstedelse. Faktureres
  kunden med EHF — faktureringsprofilen foretrekker det, eller kunden har en Peppol-ID —
  og både **Deres referanse** og **Ordrereferanse** er tomme, sier en gul advarsel ved
  referansene *Denne kunden faktureres med EHF, som krever kundens referanse eller en
  ordrereferanse. Legg inn en før du utsteder: ingen av dem kan endres etterpå.* Ta den
  på alvor: et utstedt dokument uten noen av dem kan aldri sendes som EHF, bare
  krediteres og utstedes på nytt.
- **Linjer**: **Legg til en linje**, deretter **Beskrivelse**, **Antall** (inntil tre
  desimaler), **Enhet**, **Enhetspris** (inntil fire desimaler, åtte på en linje som fakturerer strømforbruk eller en ordre), **Rabatt %** og
  **Mva-kode** fra kodene som tilbys på nye linjer; **Beløp** er linjens nettobeløp.
  Pilene flytter en linje, søppelbøtta fjerner den. En linje med en kode som siden er
  tatt ut av listen, viser den fortsatt, merket *(tilbys ikke lenger)*.
- Under linjene står summene per mva-sats, **Sum eks. mva**, **Mva** og **Sum**. Mens du
  redigerer, er de *et anslag*; det lagrede utkastets summer er serverens, beregnet med
  satsene som gjelder i dag.
- **Merknad** skrives ut på dokumentet; **Intern merknad** skrives aldri ut.

En boks med navnet **Verdt å se på** lister utkastets advarsler: kunden faktureres i en
annen valuta, leveringen ble avsluttet for mer enn en måned siden, en linjes mva-kode
har ingen sats i dag. En advarsel stopper aldri en lagring, men den siste ville stoppet
utstedelsen ([advarslene](/en/reference/invoices/#drafts)).

**Forhåndsvis** åpner utkastet som PDF i en ny fane, med vannmerket *UTKAST — ikke et
salgsdokument* og uten nummer; knappen holdes tilbake mens det finnes ulagrede
endringer. **Slett** spør *Slette utkastet?* og minner om at ingenting er utstedt, så
ingen nummer går tapt. Begge krever `invoices:create`; uten den er redigeringen
skrivebeskyttet.

Lagret noen andre utkastet i mellomtiden, sier redigeringen **Utkastet er endret** og
tilbyr **Last inn på nytt**, som forkaster dine ulagrede endringer for den nyeste versjonen.

### Arbeidet på et utkast

Et utkast laget av arbeid holder arbeidet på linjene sine: under hver linje viser
redigeringen hva den fakturerer — *Timeføring 4211 · 3. sep. 2026 · 7,5 · NOK 9 000,00*,
*Utlegg …* eller *Milepæl …* — og på en utstedt faktura om hvert er *Fakturert* eller
*Frigitt*. Så lenge utkastet holder arbeidet, kan ikke noe annet utkast ta det. Når alt
arbeidet hører til ett prosjekt, står det *Prosjekt: P-41* under kunden: koden skrives på
PDF-en som *Prosjekt* / *Project*, er med i EHF-en, beholdes av den utstedte fakturaen og
kreditnotaene til den, vises i listens kolonne **Prosjekt**, og er den siste kolonnen i
eksporten til regnskapsføreren ([prosjektet](/en/reference/invoices/#the-project)).

- **Rediger en linjes tekst, antall eller pris** som på ethvert utkast: arbeidet blir
  værende på linjen. En linje der beløpet ikke lenger stemmer med arbeidet, sier fra i
  oransje under linjen og under **Verdt å se på** — *Beløpet på en linje avviker fra
  arbeidet den fakturerer* — og det er lov: en nedskrivning, en avrunding.
- **Fjern en linje** for å gi arbeidet tilbake: etter **Lagre** er arbeidet ufakturert
  igjen, og **Verdt å se på** sier *Lagringen frigjorde arbeid fra dette utkastet* og
  *Frigitt:* med arbeidet nevnt. Sletter du utkastet, gis alt arbeidet tilbake.
- **Bytt kunde** bare vel vitende om at det gir alt arbeidet tilbake: redigeringen sier
  *Bytter du kunde, frigis arbeidet dette utkastet holder: det blir ufakturert igjen når
  du lagrer.*
- **Oppdater arbeidet**, over linjene, leser arbeidet på nytt fra Timer, Utlegg og
  Prosjekter: nye tall tas inn, og arbeid som ikke lenger kan faktureres, fjernes og
  nevnes som frigitt. Knappen er nedtonet mens du har ulagrede endringer (*Lagre
  endringene før du oppdaterer arbeidet*); når den er ferdig, *Arbeidet er oppdatert*.
  Lagret noen andre utkastet i mellomtiden, avvises oppdateringen (*Fakturaen er endret;
  prøv igjen*): prøv igjen.
- Er arbeidet endret siden det ble lagt til, eller kan det ikke lenger faktureres — en
  føring som ikke lenger er godkjent, en milepæl som er flyttet tilbake — sier linjen og
  **Verdt å se på** fra: *Arbeid på dette utkastet er endret siden det ble lagt til;
  oppdater arbeidet, ellers avviser utstedelsen det*, eller *Arbeid på dette utkastet kan
  ikke lenger faktureres; oppdater arbeidet for å fjerne det, ellers avviser utstedelsen
  det.*

Arbeid kommer bare inn på et utkast fra kortet **Ufakturert arbeid**, aldri ved å
redigere en linje.

### Timelisten

Hvert fakturautkast har kortet **Timeliste**, med boksen **Legg ved timeliste i PDF-en**.
Er den krysset av, får fakturaens PDF, etter selve fakturaen og på egne sider, hver
timeføring utkastet fakturerer — **Dato**, **Person**, **Arbeidstype**, **Beskrivelse**
(oppgaven, ellers prosjektets navn, ellers arbeidstypen) og **Timer** — med en sum per
person og en sum for alt. Den viser aldri notatet en person skrev på en føring. Radene
skrives når utkastet lagres, og kortet viser dem da; før du lagrer, sier det
*Timelistens rader skrives når utkastet lagres*, og på et utkast uten timer *Utkastet
holder ingen timer til timelisten*. Hver lagring holder timelisten til timene utkastet
fortsatt fakturerer, **Oppdater arbeidet** skriver den på nytt, og fjerner du krysset,
fjernes den. **Forhåndsvis** viser den; når fakturaen er utstedt, er timelisten en del av
den og endres aldri, uansett hva som senere skjer med en bruker. En kreditnota har ingen
timeliste.

En timeliste forteller kunden hvem som har jobbet med hva. Å fortelle de ansatte at
timene deres vises for kunder, er arbeidsgiverens oppgave — informasjonen GDPR art. 13
krever — og derfor er initialer standard, og fullt navn er et valg som tas på kortet
**Arbeid til fakturering** ([timelisten](/en/reference/invoices/#the-timesheet)).

## Utstede

Klikk **Utsted** i utkastets topptekst — tilbys med `invoices:issue`, etter en lagring,
og bare mens installasjonen har et dokumentlager (*Denne installasjonen har ikke noe
dokumentlager, så ingenting kan utstedes*). Dialogen **Utsted fakturaen** advarer om at
*dette gir dokumentet neste nummer og kan ikke angres*, og viser **Fakturadato**: i dag,
eller et valg mellom i dag og siste dag i forrige måned når forskriften tillater
tilbakedatering ([fakturadatoen](/en/reference/invoices/#the-law-in-one-page)). Klikk
**Utsted**.

«I dag» er dagen i virksomhetens tidssone, som settes under [Administrasjon av
arbeidsområdet](/nb/user/workspace-administration/#innstillinger-for-arbeidsområdet),
ikke i nettleseren din: en faktura utstedt klokken 00.30 dateres den dagen som har
begynt der. Den samme dagen avgjør når en faktura regnes som forfalt, hvilke
purringer som skal sendes, og den seneste dagen en betaling eller en levering kan
registreres på.

Utkastet blir **Faktura 1001** — neste nummer i den ene serien fakturaer og kreditnotaer
deler — og en melding sier *Utstedt som nummer 1001*. Alt på det ligger nå fast: linjene,
mva per sats med satsene på fakturadatoen, forfallsdatoen, og en kopi av kjøperen slik
kunden var i det øyeblikket og av selgeren slik innstillingene var. Senere endringer av
kunden eller innstillingene når aldri et utstedt dokument. Ble leveringen avsluttet for
over en måned siden, lykkes utstedelsen likevel og ber deg *huske fristen neste gang*.

En utstedelse avvises, og nummeret gis tilbake, når selgeropplysningene er
ufullstendige, utkastet mangler linjer eller levering, kjøperen verken har fullstendig
adresse eller organisasjonsnummer, en linjes mva-kode ikke lenger tilbys eller mangler
sats på fakturadatoen, linjene ikke stemmer med selgerens mva-registrering, en linje med
omvendt avgiftsplikt mangler kjøperens organisasjonsnummer, eller den valgte datoen ikke
er tillatt den dagen. Hver avvisning sies i dialogen
([alle avvisningene](/en/reference/invoices/#issuing)).

**Fra 1. januar 2028** skal en faktura eller en kreditnota til en kjøper som er
**bokføringspliktig** — slik kundens faktureringsprofil sier, ifølge registeret eller
etter avgjørelse ([Bokføringspliktig](/nb/user/customers/#bokføringspliktig)) — ha
kjøperens organisasjonsnummer (bokføringsforskriften § 5-1-2). Uten det avvises
utstedelsen: *Kjøperen er bokføringspliktig, og fra 1. januar 2028 skal
organisasjonsnummeret stå på fakturaen.* Før den dagen varsler utkastet og den utstedte
fakturaen om det i stedet. Legg organisasjonsnummeret inn i kundens juridiske identitet,
eller rett avgjørelsen på kunden, og utsted på nytt
([2028-regelen for kjøper](/en/reference/invoices/#the-2028-buyer-rule)). En virksomhet
registeret ikke har sagt noe om, varsles det bare om fra den dagen, den avvises aldri.

En kjøper i Merverdiavgiftsregisteret skrives med *MVA* etter organisasjonsnummeret —
*Org.nr. 923 609 016 MVA* — og en EHF har det samme, slik forskriften krever. Det hentes fra
registeret når fakturaen utstedes.

**Over kredittgrensen.** Når kunden har en [kredittgrense](/nb/user/customers/#kredittgrense)
og de åpne fakturaene og bekreftede ordrene, med dette utkastet, er over den, varsler
utkastet: *Kundens åpne fakturaer og bekreftede ordrer er, med denne fakturaen, over
kredittgrensen. Du kan likevel utstede den.* Utstedelsen avvises aldri for det, og den
utstedte fakturaen varsler på samme måte.

**Bruk kundens kreditt.** Når kunden har [kreditt](#kundens-kreditt) i fakturaens valuta,
tilbyr dialogen **Bruk kundens kreditt** — *Kunden har NOK 500,00 til gode. Den brukes på
fakturaen når den er utstedt* — uten kryss. Kryss av for å bruke kreditten med en gang
fakturaen er utstedt: så mye av den som fakturaens sum tar, registrert under
**Betalinger** med kilden **Kundekreditt**. Utstedelsen venter aldri på den: kan
kreditten ikke brukes, utstedes fakturaen likevel, og en melding sier at *kundens kreditt
ikke kunne brukes på den*; bruk den fra fakturaen i stedet. Det krever `invoices:payments`
i tillegg til `invoices:issue`, og tilbys ikke på en hurtigfaktura eller i en
fakturakjøring.

**Å utstede et utkast laget av arbeid** merker også arbeidet som fakturert — timene,
utleggene og milepælene linjene fakturerer — i samme steg, så de forlater det
ufakturerte arbeidet for godt. Utstedelsen avvises, med linjen nevnt, når et arbeid på
den ikke lenger kan faktureres (*Arbeid på linje 2 kan ikke lenger faktureres*), er endret
siden det ble lagt til, allerede er merket som fakturert, hører til et prosjekt som ikke
lenger fakturerer denne kunden eller som nå er fastpris eller ikke fakturerbart — og også
når Prosjekter-modulen er slått av, siden arbeidet da ikke kan kontrolleres, eller når
utkastet ble lagret av noen andre mens du utstedte. Ingenting utstedes og ingen nummer
brukes: oppdater arbeidet eller endre linjen, og utsted på nytt
([tilbakeskrivingen](/en/reference/invoices/#the-write-back)).

En faktura i en annen valuta avvises når selgeropplysningene mangler IBAN eller BIC
(*En faktura i en annen valuta betales til IBAN og BIC. Fyll ut begge i innstillingene
først.*) og når ingen kurs innen 7 dager før fakturadatoen finnes (*Ingen kurs innen 7
dager ble funnet.*). PDF-en oppgir alle beløp i valutaen, skriver kursen og MVA i NOK per
sats og samlet — loven krever MVA i NOK — og begynner betalingsblokken med IBAN og BIC.
Den får ingen Vipps-betalingslenke.

## Hurtigfaktura

Hurtigfakturaen er for en jobb som er gjort ferdig på stedet, på et nettbrett eller en
telefon. Åpne **Hurtigfaktura** i sidemenyen; den tilbys den som har både
`invoices:create` og `invoices:issue` (med `invoices:access`). Den som mangler dem og åpner
adressen, får siden **Tilgang nektet**; skjermbildets eget *Ikke tillatt* vises bare hvis
rettighetene dine endres mens du er logget inn. Å velge kunden krever `customers:view`;
uten den viser skjermbildet ikke skjemaet, men sier det. Deretter:

1. Velg **Kunde** ved å søke etter den (dette krever `customers:view`). Kundens adresse
   vises under — den primære fakturaadressen, ellers den primære postadressen. En kunde
   som ikke er registrert ennå, kan lages på stedet med **Ny kunde**: navnet, om det er en
   virksomhet eller en privatperson, og adressen, som blir kundens primære
   fakturaadresse. **Ny kunde** tilbys med `customers:create` og `customers:update`.
2. Før opp én til ti linjer — beskrivelse, antall, enhet, enhetspris og mva-kode. **Legg
   til en linje** stopper på ti. **Deres referanse** er valgfri.
3. Velg **Utsted**.

Fakturaen lages og utstedes i ett steg, nummerert i den samme serien som alle andre, med
kundens betalingsbetingelser og en forfallsdato. Fordi du overleverer den der og da,
registrerer Invoices den også som **overlevert** på utstedelsesdagen, i ditt navn; den
registreringen er leveringen en senere purring bygger på
([registrere en levering](#registrere-en-levering)). Skjermbildet sier så *Faktura n er
utstedt og registrert som overlevert* og tilbyr **Last ned PDF**, **Åpne fakturaen** og
**Ny hurtigfaktura**. Mens betaling på stedet er slått av, lastes PDF-en bare ned og åpnes
aldri på skjermen, og skjermbildet viser ingen betalingslenke: å vise en kunde på stedet
hva de kan betale, er kontantsalg. Med betaling på stedet slått på åpner **Vis PDF-en** den
også.

Stopper noe fakturaen — et felt som ikke er riktig fylt ut, en kunde som ikke kan
faktureres, en kjøper uten fullstendig adresse eller organisasjonsnummer, en mva-kode som
ikke kan brukes, eller noe annet som avviser en vanlig utstedelse — beholdes ingenting:
ingen utkast blir liggende igjen og ingen nummer brukes. Skjermbildet sier hvorfor med
ord, på linjen det gjelder der det er en, og tilbyr **Åpne kunden** når kjøperens adresse
eller organisasjonsnummer mangler. Rett opp og utsted på nytt. Faller forbindelsen etter
at du valgte **Utsted**, sier skjermbildet *Svaret kom ikke tilbake* og tilbyr bare
**Prøv igjen**, som sender den samme hurtigfakturaen på nytt og aldri lager en til — du
får den som allerede er utstedt. Skjemaet kan ikke endres mens det sendes; endrer du det
etter at svaret ble borte, lages en ny faktura, slik skjermbildet advarer om. Er fakturaen
allerede utstedt fra dette skjemaet — det første svaret ble borte og noe annet ble sendt
— sier skjermbildet *En faktura er allerede utstedt fra dette skjemaet* og tilbyr **Last
ned PDF**, **Åpne fakturaen** og **Ny hurtigfaktura**; ingenting mer utstedes fra det.

En hurtigfaktura kunden betaler senere — i banken med KID, eller via en betalingslenke
de åpner etter at du har dratt — er et vanlig kredittsalg. Betalt med Vipps på stedet,
eller med betalingslenken eller QR-koden vist kunden der, er det kontantsalg, som
Invoices bare tillater uten kassasystem som kontantfaktura med kjøperen navngitt, gjennom
betaling på stedet
([ta imot betaling på stedet](#ta-imot-betaling-på-stedet)). Mens betaling på stedet er
tilgjengelig for deg, tilbyr skjermbildet **Utsted og ta betalt med Vipps** ved siden av en
påminnelse på én linje om at dette er kontantsalg, og bare for en kunde som har adresse
registrert. Den utsteder fakturaen og lager en Vipps-QR-kode for kunden i samme slengen,
vist i fullskjerm som på fakturasiden: kunden skanner den og godkjenner, skjermbildet
følger betalingen til den er registrert, og **Lukk** åpner fakturaen. Kan QR-koden ikke
lages — betaling på stedet er slått av, kjøperen er ikke navngitt med adresse eller
organisasjonsnummer, Vipps avviser — utstedes fakturaen like fullt, og skjermbildet sier
*Fakturaen er utstedt, men ingen Vipps-betalingsforespørsel ble laget*, med grunnen; feilet
forespørselen uten oppgitt grunn, tar du betalt fra fakturasiden. **Prøv igjen** etter at
forbindelsen falt, lager aldri en QR-kode til: mens kunden ikke har svart, vises den som
allerede er laget, igjen; har kunden godkjent den, følger skjermbildet den betalingen og
tilbyr ingen avbrytelse; og når den tidligere QR-koden ikke kan vises, tilbyr skjermbildet
**Avbryt den og lag en ny**
([hurtigfakturaen](/en/reference/invoices/#the-quick-invoice)).

## Laste ned PDF-en

Et utstedt dokuments side tilbyr **Last ned PDF**. Filen er navngitt etter dokumentet og
kjøperens språk — `faktura-1001.pdf` eller `invoice-1001.pdf`, `kreditnota-1002.pdf`
eller `credit-note-1002.pdf` — og er den ene PDF-en som ble laget og lagret ved
utstedelse, levert nøyaktig som lagret hver gang ([PDF-en](/en/reference/invoices/#the-pdf)).
Alle med `invoices:access` kan laste den ned.

En faktura med KID viser den i betalingsfeltet, som **KID**, og ber kjøperen betale med
den i stedet for fakturanummeret ([KID-avtalen](#avtal-kid-med-banken)).

Kunne lageret ikke nås ved utstedelse, sier siden *PDF-en kunne ikke lagres da dokumentet
ble utstedt. Den lagres første gang den lastes ned* — en nedlasting eller en sending lagrer den.

## Kreditere en faktura

For å reversere en utstedt faktura, helt eller delvis, åpner du den og klikker
**Krediter** — tilbys med `invoices:issue` mens kortet **Kreditnotaer** fortsatt viser
noe *Igjen å kreditere*. Vantigo lager en **Kreditnota — Utkast** som kopierer fakturaen:
kjøperen slik fakturaen navnga den, leveringen og referansene, og hver linje.

I et kreditnotautkast kan du bare ta bort: fjerne linjer, senke et **Antall** eller en
**Enhetspris**, og redigere beskrivelser og merknader. Kunden, leveringen, referansene og
mva-kodene blir som fakturaen hadde dem, og en kreditnota har ingen betalingsfrist.
Behold hver linje for en full reversering; fjern eller senk linjer for en delvis. Så
**Utsted kreditnotaen** slik du utsteder en faktura.

Kreditnotaen tar neste nummer i samme serie og listes under **Kreditnotaer** på
fakturaen, som den lenker tilbake til med *Kreditnota til faktura 1001*. Fakturaens
**Utestående** beløp faller med kreditnotaens sum; når kreditnotaer dekker hele
fakturaen, blir tilstanden **Kreditert**. En kreditnota etter en betaling er tillatt:
det den krediterer utover det som fortsatt stod åpent, blir [kundens
kreditt](#kundens-kreditt), og fakturaen står med ingenting utestående — aldri et negativt
beløp. Kreditten flyttes rett etter utstedelsen; skulle det feile, flytter Vantigo den
innen fem minutter. Fjernes betalingen senere, kommer kreditten tilbake på fakturaen, så
langt kunden fortsatt har den. Utkastet advarer, og
utstedelsen avviser, en kreditnota som er større enn det fakturaen eller en linje har
igjen; en kreditnota kan ikke selv krediteres
([kreditnotaer](/en/reference/invoices/#credit-notes)). **En avskrevet faktura krediteres
ikke**: mens avskrivningen står, avvises **Krediter**, og det samme gjør lagring og utstedelse
av et kreditnotautkast til den — *Denne fakturaen er avskrevet. Angre avskrivningen først, og
krediter den så.* Angre avskrivningen, og krediter så fakturaen.

**Å kreditere en faktura laget av arbeid** gir arbeidet tilbake — timene, utleggene og
milepælene en linje fakturerte, blir ufakturert igjen og klare for en ny faktura — bare
når kreditnotaen returnerer den linjen **i sin helhet**: hele antallet, til fakturaens
egen enhetspris og rabatt, medregnet kreditnotaene som er utstedt før den. En linje som
krediteres delvis, eller til lavere pris, beholder arbeidet sitt fakturert til resten av
linjen er returnert; en milepæl kommer tilbake hel eller ikke i det hele tatt.
Kreditnotautkastets kort **Arbeid denne kreditnotaen gir tilbake** viser, slik utkastet
står, arbeidet utstedelsen ville gi tilbake — *Når den utstedes, blir dette arbeidet
ufakturert igjen og kan faktureres på nytt* — eller sier *Slik den står, gir utstedelsen
ikke noe arbeid tilbake: bare en linje kreditert i sin helhet, til sin egen pris, frigir
arbeidet sitt.* Når den er utstedt, viser fakturaens linjer arbeidet som *Frigitt*, og det er
tilbake på kortet **Ufakturert arbeid**. En ny faktura kan fakturere det frigjorte
arbeidet på nytt; den trenger ikke å nevne kreditnotaen, og veiviseren foreslår en
merknad om hva den erstatter
([frigjøring ved kreditering](/en/reference/invoices/#release-on-credit)).

## Sluttoppgjør

Et stort oppdrag faktureres ofte **a konto** underveis — en vanlig faktura for hvert
avdrag, gjerne en milepæl — og avsluttes med et **sluttoppgjør**: en faktura for helheten
som trekker fra det a konto-fakturaene allerede har fakturert. Et sluttoppgjør er et
vanlig utkast med én **fradragslinje** per tidligere faktura og mva-kode:

- linjen viser til den tidligere fakturaen den trekker fra, en utstedt faktura til samme
  kunde i samme valuta — aldri et utkast, en kreditnota eller en annen kundes faktura;
- **Antall** er **-1** og **Enhetspris** beløpet som trekkes fra, over 0, uten rabatt;
  beløpet skrives med minus, «-125 000,00», og senker totalen;
- **Mva-koden** er en den tidligere fakturaen har en linje på, og linjen avgiftsberegnes
  med satsen den fakturaen ble utstedt med — så en satsendring siden, eller en kode som
  ikke lenger tilbys, endrer den ikke. Teksten som foreslås, er *Tidligere fakturert a
  konto, faktura 985* / *Previously invoiced on account, invoice 985*. Et sluttoppgjør kan
  selv trekkes fra senere, men ikke på en mva-kode der det trekker fra tidligere fakturaer.

For å legge dem til klikker du **Trekk fra tidligere fakturaer** over linjene på et
fakturautkast. Dialogen viser, per mva-kode, hva hver av kundens utstedte fakturaer har
igjen å trekke fra — **Faktura**, **Fakturadato**, **Mva-kode**, **Mva %** og **Igjen å
trekke fra** — *Et fradrag avgiftsberegnes med den tidligere fakturaens sats.* Kryss av
radene som skal trekkes fra, og gi hver et beløp under **Trekk fra**: mer enn 0 og høyst
det som er igjen, som også er det beløpet starter på. Et par utkastet allerede trekker
fra, sier *Står allerede på utkastet*. Klikk **Legg til fradragslinjene**: hver blir en
linje *Tidligere fakturert a konto, faktura 985* eller *Previously invoiced on account,
invoice 985* — på kundens språk fra faktureringsprofilen, ellers ditt — antall -1 til beløpet, med lenken **Trekker fra en
tidligere faktura** under. Antallet, rabatten og mva-koden på en fradragslinje kan ikke
endres; prisen og teksten kan. **Lagre** utkastet for å beholde dem. Har ingen tidligere
faktura noe igjen, sier dialogen *Ingen tidligere faktura til denne kunden har noe igjen
å trekke fra.*

Et fradrag kan ikke ta mer enn den tidligere fakturaen har **igjen** på sin mva-kode: det
den fakturerte der, minus det kreditnotaer har gitt tilbake av det og det tidligere
sluttoppgjør har trukket fra. Et utkast som går over, sier fra under **Verdt å se på**
(*Et fradrag tar mer enn den tidligere fakturaen har igjen på sin mva-kode*), og
utstedelsen avvises med linjen. Et sluttoppgjør må bli **mer enn null**: ett som trekker
fra like mye som det fakturerer, eller mer, får en advarsel og kan ikke utstedes — en
fastpris fakturert i sin helhet a konto avsluttes med den siste a konto-fakturaen. To
fradragslinjer for samme faktura og mva-kode avvises når du lagrer; behold én.

PDF-en viser fakturaene som er trukket fra under referansene (*Fratrukket a konto: Faktura
985 av 01.08.2026*), og EHF-en nevner hver av dem som en tidligere faktura. **Å kreditere
et sluttoppgjør** reverserer også fradragene — kreditnotaen kopierer dem som minuslinjer —
og gir de tidligere fakturaene tilbake det som ble trukket fra; en kreditnota av bare
fradragene, under null, avvises. **Å kreditere en a konto-faktura et sluttoppgjør har
trukket fra** avvises utover det sluttoppgjøret lot være igjen av den: krediter
sluttoppgjøret først
([a konto og sluttoppgjør](/en/reference/invoices/#a-konto-and-the-final-settlement)).

## Registrere betalinger

Mottatte penger registreres for hånd, på den utstedte fakturaens side under
**Betalinger**. Hver registrering krever `invoices:payments`. Vantigo kan også ta inn
bankens egne filer med innbetalinger — OCR-giro og camt.054, importert av noen med
`invoices:payments` ([bankfiler](/en/reference/invoices/#bank-files-and-the-exception-queue);
bankavtalen og nedlastingen står i [Innbetalinger fra banken](/nb/admin/payments/)). En
importert fils innbetalinger avstemmes mot fakturaene dine på KID: en innbetaling som
bærer KID-en til en utstedt faktura, betalt til kontoen den fakturaen viste, registreres
mot den — utestående beløp først, eventuelle purregebyrer og renter med resten — med dagen
banken bokførte den som betalingsdato, KID-en som referanse og den som importerte filen
som den som registrerte den. Hver betaling viser hvor den kom fra: registrert for hånd,
eller hentet fra en linje i en OCR-giro- eller camt.054-fil. En innbetaling avstemmingen
ikke kan plassere — uten KID, med en KID ingen faktura har, mer enn det som gjenstår å
betale, eller en som kan gjenta en betaling som alt er registrert — holdes tilbake for en
person og registreres ikke. Noen med `invoices:payments` behandler den i avvikskøen på
siden **Innbetalinger** ([importere innbetalinger fra banken](#importere-innbetalinger-fra-banken),
[avvikskøen](#avvikskøen)): før den mot én eller flere fakturaer og purrekravene deres, med forslag — en faktura hvis nummer står i
innbetalingens tekst, en hvis utestående beløp den er lik, en for kunden som har betalt fra
samme konto før; avvis den som ikke en kundebetaling, med et notat; for en tilbakeføring,
fjern betalingen banken tok tilbake; bekreft et duplikat eller behold den som en egen
betaling; hold resten som kundens kreditt; eller gjenåpne den. Det en innbetaling ikke
blir ført mot, står synlig på linjen. En innbetaling som avvises fordi fakturaen
er kreditert eller allerede betalt, eller fordi den var mer enn det som skyldtes, står også
som ikke ført: pengene skal tilbake, og tilbakebetalingen gjøres utenfor Vantigo — eller
hold den som [kundens kreditt](#kundens-kreditt) i stedet. Når en
tilbakeføring har tatt en betaling tilbake, føres eller gjenåpnes linjen den kom fra aldri
igjen.
Det gjelder også den samme innbetalingen i en annen fil fra banken, eller en kopi av
linjen: de holdes tilbake for en person og registreres aldri av seg selv. En
tilbakeføring som pekte på feil betaling, kan ikke angres; registrer den betalingen på nytt
for hånd.

Klikk **Registrer betaling** — tilbys mens noe er igjen å betale — og fyll ut:

- **Betalingsdato**: dagen pengene kom inn, forhåndsutfylt med i dag; på eller etter
  fakturadatoen, og ikke etter i dag.
- **Beløp**: forhåndsutfylt med utestående beløp; mer enn 0. Mer enn det utestående
  avvises, med utestående beløp nevnt — med mindre du krysser av for **Hold resten som
  kreditt**, som tilbys når beløpet er over det som står åpent: betalingen tar da det som
  står åpent, og resten blir [kundens kreditt](#kundens-kreditt). På en faktura uten noe
  igjen å betale registreres ikke penger her i det hele tatt; hold dem som kreditt fra
  [avvikskøen](#avvikskøen).
- **Referanse** (bankens eller betalerens) og **Merknad**, begge valgfrie.

Klikk **Registrer**. Tabellen lister hver betalings **Betalingsdato**, **Beløp**, dens
**Kilde** — **Manuelt**, **OCR giro** eller **camt.054**, der en betaling fra banken
viser sin **Banklinje**, lenket til **Innbetalinger** for den som har `invoices:payments` —
dens **Referanse**, **Merknad** og når den ble **Registrert**, og summene får **Betalt** og
**Utestående** — summen minus det som er kreditert og betalt. En betaling på hele det
utestående gjør fakturaen **Betalt**; en mindre gjør den **Delvis betalt**, eller lar den
stå som **Forfalt** etter forfall. En faktura der det utestående er
[avskrevet](#å-avskrive-en-faktura), er **Avskrevet**. En kreditnota tar ingen betaling
([betalinger og tilstanden](/en/reference/invoices/#payments-and-the-state-of-an-invoice)).

En feil registrering redigeres aldri: klikk **Fjern** ved siden av den, oppgi en
**Begrunnelse** i dialogen **Fjern betalingen**, og bekreft. *Betalingen blir stående på
fakturaen, gjennomstreket med begrunnelsen. En fjerning kan ikke angres; registrer
betalingen på nytt om den likevel var riktig.* Å fjerne en betaling med kundekreditt gir
kreditten tilbake; å fjerne en der resten ble holdt som kreditt, tar den kreditten tilbake,
og avvises — *Det er mer enn kundens kreditt* — mens den er brukt: fjern det som brukte den,
først.

### En betaling av en faktura i en annen valuta

På en faktura i en annen valuta spør **Registrer betaling** om beløpet i fakturaens
valuta og **Mottatt i NOK**, foreslått etter dagens kurs. Det som kom inn i NOK, er
sjelden det samme som NOK-beløpet fakturaen ble bokført med; dialogen viser forskjellen,
for eksempel *Agiogevinst NOK 12,40*, og den bokføres som agiogevinst eller agiotap.
Betalingen som bringer fakturaen til null, gjør opp det som er igjen av den i NOK på øret.
Purrekrav på en faktura i en annen valuta registreres ikke som betalinger.

## Kundens kreditt

En kunde har **kreditt** når de har betalt mer enn de skyldte, eller en kreditnota
krediterte mer enn det som var igjen å betale: penger selskapet skylder dem, holdt per
valuta og aldri under null. Kreditten øker når du **holder resten som kreditt** — av en
betaling registrert for hånd, eller av en banklinje i [avvikskøen](#avvikskøen) — og når
[en kreditnotas overskudd](#kreditere-en-faktura) flyttes til kunden. Den brukes på en
senere faktura eller betales tilbake.

**Bruk den på en faktura.** En utstedt faktura med noe utestående sier *Kunden har NOK
300,00 til gode* over **Betalinger** mens kunden har kreditt i fakturaens valuta. Klikk
**Bruk kreditt** (med `invoices:payments`): dialogen **Bruk kundens kreditt** foreslår det
minste av kreditten og det som står åpent, og i dag som **Brukt dato**. Klikk **Bruk
kreditt**. Fakturaen viser det som en betaling med kilden **Kundekreditt**; ingen penger
flyttes. Mer enn kreditten, eller mer enn det som står åpent, avvises med ord. Når du
utsteder en faktura, gjør **Bruk kundens kreditt** det samme [med en gang den er
utstedt](#utstede).

**Se den.** Kundens fane **Fakturaer** viser kortet **Kundekreditt** for en kunde som
noen gang har hatt kreditt: *Kunden har NOK 300,00 til gode*, og hver bevegelse — en
overbetaling på en faktura, en kreditnota utover det som stod åpent, kreditt brukt på en
faktura, en tilbakebetaling, en tilbakeføring — hver med dato, beløp og hva den kom fra,
den nyeste først. Kontoen en tilbakebetaling gikk fra og banklinjen en bevegelse kom fra,
vises bare for den som har `invoices:payments`.

**Betal den tilbake.** Vantigo flytter ingen penger: betal kunden fra banken, og
registrer det så. På kortet **Kundekreditt** klikker du **Registrer tilbakebetaling** (med
`invoices:payments`) og fyller ut **Betalt tilbake dato** (ikke etter i dag), **Beløp** —
høyst kreditten — **Betalt fra konto**, selskapets konto pengene gikk fra (11 siffer), og
eventuelt **Referanse** og **Merknad**. Klikk **Registrer tilbakebetaling**. En
tilbakebetaling registrert ved en feil fjernes med **Fjern tilbakebetaling** og en
begrunnelse: den blir stående på kortet, strøket over, og kreditten kommer tilbake.
Tilbakebetalinger er i NOK i denne versjonen.

Slås to kunder sammen, legges den sammenslåtte kundens kreditt til den gjenværende kundens.
Når en kunde anonymiseres, beholder kreditten beløpene og mister merknadene
([kundekreditt](/en/reference/invoices/#customer-credit)).

Kreditt holdes per valuta. En tilbakebetaling av kreditt i en annen valuta spør også om
**Hva som gikk ut i NOK**; forskjellen mot det kreditten var bokført med, er en agiogevinst
eller et agiotap.

## Å avskrive en faktura

Når en faktura ikke vil bli betalt, gir du opp det som er igjen av den. Under
**Betalinger** klikker du **Avskriv** — tilbys så lenge noe er utestående — og fyller ut:

- **Avskrevet den**: forhåndsutfylt med i dag; på eller etter fakturadatoen, og ikke etter i
  dag.
- **Årsak**: **Konstatert tap**, **Avrunding** for en liten differanse, eller **Annet**.
- **Tilbakefør merverdiavgiften (mval. § 4-7)**: bare for et tap som er konstatert.
  Regnskapet tar da fakturaens merverdiavgift tilbake på mva-meldingen.

Klikk **Avskriv**. Hele det utestående beløpet avskrives: fakturaen blir **Avskrevet**, er
ikke lenger åpen eller forfalt, og purres aldri. Avskrivningen vises under **Betalinger**
med dag, beløp og årsak. En avskrivning avvises mens en Vipps-betaling av fakturaen er under
behandling.

**Angre avskrivning**, med en årsak, åpner fakturaen igjen; avskrivningen blir stående på
fakturaen, gjennomstreket med årsaken. Den kan alltid angres — regnskapet fører angringen i
første åpne måned — unntatt mens det står innbetalinger etter avskrivningen: fjern dem først.

Penger som kommer inn etter en avskrivning, er ikke en vanlig betaling: klikk **Registrer
innbetaling etter avskrivning** på avskrivningen. Beløpet er forhåndsutfylt med det som
gjenstår å kreve inn, og høyst det. Fakturaen forblir avskrevet; betalingen vises som
**Innbetalt etter avskrivning**, og avskrivningen viser hvor mye som er innbetalt. En
bankinnbetaling til en avskrevet faktura — fra en bankfil eller fra bankintegrasjonen — blir
aldri registrert av seg selv, heller ikke mot purrekravene: den venter i
[avvikskøen](#avvikskøen) som **Fakturaen er avskrevet: registrer den som innbetalt etter
avskrivning**. Registrer den her som innbetaling etter avskrivning, og avvis så linjen som
**Ikke en kundebetaling** med en merknad. En avskrevet faktura kan ikke krediteres før
avskrivningen er angret.

### Små differanser, avrundet

Når **Avrundingsgrense** under **Fakturainnstillinger** er over 0, får en betaling som lar
en faktura stå litt åpen — mer enn 0 og høyst grensen — resten avskrevet av seg selv, i
samme øyeblikk, med årsaken **Avrunding**. Det gjelder en betaling du registrerer for
hånd og en som avstemmes eller føres fra en bankfil eller bankintegrasjonen, når
betalingen dekket minst 95 % av det som stod åpent rett før den — så en prøveoverføring på
én krone eller en avdragsbetaling lukker aldri en faktura. Det gjelder aldri en
Vipps-betaling, som betaler beløpet nøyaktig, penger innbetalt etter en avskrivning,
kreditt som brukes, eller en føring som lar penger fra banklinjen stå igjen. Avskrivningen vises under
**Betalinger** som *Avrundet automatisk*, uten noen som den som gjorde den, og bokføres
som en avrunding gjort for hånd. Si at grensen er 5: en faktura på 1 000 som betales med
997, er betalt, og 3 avrundes; betalt med 994 forblir den delvis betalt. En endret grense
gjelder fra neste betaling. Fjernes betalingen — eller tar en tilbakeføring fra banken den
tilbake — angres avrundingen med den, *payment removed*.

En faktura som en avrundingsavskrivning har lukket — automatisk eller gjort for hånd —
står som **Betalt**, ikke **Avskrevet**: en liten differanse er ikke et tap. Betaler
kunden differansen senere, venter banklinjen i [avvikskøen](#avvikskøen) som **Ingenting
er igjen å betale**, og **Hold resten som kreditt** holder den som kundens kreditt; den registreres aldri som
innbetalt etter avskrivning. **Angre avskrivning** angrer en automatisk avskrivning som
alle andre.

Å avskrive, å angre og å registrere en innbetaling etter avskrivning krever
`invoices:payments`. Med [Regnskap](/nb/user/accounting/#slik-kommer-salget-inn-fra-fakturaer)
slått på bokføres hver av dem av seg selv, og siden til en utstedt faktura viser
**I regnskapet:** med en lenke til hvert av bilagene — siden til en kreditnota sitt eget —
de første tjue, og en knapp som **3 til** for resten.

## Importere innbetalinger fra banken

Åpne **Innbetalinger** i sidemenyen. Den vises bare for den som har `invoices:payments`
(en leser med bare `invoices:access` ser den ikke), og den har fire deler: **Importer en
bankfil**, **Bankkontoer**, **Importerte filer** og **Avvikskøen**.

**Hvor filene kommer fra.** Banken gir deg OCR giro-filer under en OCR/KID-avtale, eller
camt.054-meldinger om innbetalinger; last dem ned fra nettbanken
([Innbetalinger fra banken](/nb/admin/payments/) forteller hvilken avtale og hvor). Rediger
aldri en fil for hånd.

**Importer en fil.** Under **Importer en bankfil** velger du filen i **Bankfil** og klikker
**Importer**. Hele filen kontrolleres først, og ingenting av den importeres hvis noe av den
er feil. Siden sier da hvorfor, under *Bankfilen ble ikke importert*: filen er ikke en OCR
giro- eller camt.054-fil, er for stor eller bryter sine egne regler (med hvor i filen); en
konto den nevner, er verken din **Bankkonto** eller en som en utstedt faktura har skrevet
ut; kontoens filer importeres i det andre formatet; eller det finnes ikke noe
dokumentlager å oppbevare filen i. En fil som er importert før, avvises også, med den
tidligere importen nevnt — filnummeret, når den ble lastet opp, og om det var av deg eller en annen bruker — og en lenke,
**Åpne fil**, til den.

**Hva resultatet sier.** Etter en import teller **Resultatet av importen** filens
**Betalinger i filen**: de som er **Avstemt mot fakturaer**, med beløpet som er registrert
som betalinger; de som er **I avvikskøen**, med beløpet som venter der; de som er
**Importert før, beholdt som duplikater** — betalinger en tidligere eller overlappende fil
hadde brakt inn; de som er **Ikke avstemt ennå**; og de som er **Oversett**, etter
slag — kortinformasjon i en OCR-fil, belastninger som ikke er tilbakeføringer, poster som
ikke er bokført, beløp på null. Hver avstemte betaling registreres mot fakturaen sin —
utestående beløp først, eventuelle purrekrav med resten — med dagen banken bokførte den,
KID-en som referanse og deg som den som registrerte den. **Åpne filen** viser filens egen
side, med hver betaling den brakte inn.

**Én betaling for flere fakturaer.** En betaling uten KID — eller med en KID ingen
faktura har, eller som er mer enn fakturaen har åpent — leses for fakturaene den nevner
før den legges i køen: KID-ene og fakturanumrene i meldingen, i hver referanse på en
camt.054-linje og i teksten på en linje fra bankintegrasjonen. Et fakturanummer teller
bare som et eget ord — *Faktura 10023 og 10024*, *Fakt 10023/10024* — aldri som del av et
beløp (*1 250,00*, *NOK 10023*), en dato eller et kontonummer. Er det to eller flere åpne
fakturaer til én kunde, ingen kreditert i sin helhet eller avskrevet, og summerer det
utestående på dem seg nøyaktig til betalingen, registreres den mot hver av dem i sin
helhet, den som forfaller først, først, og filens side viser den **Fordelt automatisk på
fakturaer** med hver faktura under. Purrekrav betales aldri på denne måten. Alt annet — to
kunder, en sum som avviker med en øre — lar betalingen bli i køen som før, med fakturaene
den nevnte blant forslagene.

**Avstem resten.** Avstemmingen kjører rett etter importen, én betaling om gangen.
Stopper den tidlig, står filen likevel importert, og noen av betalingene er **Ikke avstemt
ennå**: klikk **Avstem resten** — i resultatet, på filens rad under **Importerte filer**,
eller på filens side — og du er den som registrerer dem. Resultatet viser da hva den
avstemmingen registrerte og la i køen.

**Importerte filer** lister hver fil, nyeste først: formatet, når den ble lastet opp og om
det var av deg eller en annen bruker, bokføringsdagene den dekker, og betalingene talt opp — avstemt, i køen, duplikater og
ikke avstemt ennå.

**Formatet for hver konto.** **Bankkontoer** lister hver konto det er importert en fil
for: formatet — **OCR giro** eller **camt.054**, satt av kontoens første fil — siste fil og
siste bokføringsdag, og etter en endring det tidligere formatet med skjæringsdagen. En fil
i det andre formatet for en konto avvises. For å bytte en konto — for eksempel fra OCR giro
til camt.054 — klikker noen med `invoices:manage` (og `invoices:payments`, som åpner
**Innbetalinger**) på **Endre formatet** ved siden av den,
velger **Nytt format** og klikker **Endre formatet**. Dialogen forklarer
**skjæringsdagen** først: Vantigo registrerer den siste bokføringsdagen for kontoens
betalinger i det gamle formatet, og holder tilbake en betaling i det nye formatet bokført
den dagen eller tidligere som mulig duplikat, fordi det gamle formatet kan ha brakt den inn
allerede. Gjør endringen når den siste filen i det gamle formatet er importert. Uten
`invoices:manage` vises formatene, og siden sier at det trengs for å endre et.

En konto bankintegrasjonen leser (Administrer arbeidsområde › **Integrasjoner** › **Bank**,
[under](#koble-til-banken)), har formatet **Bankintegrasjon**. Det importeres ikke lenger
filer for den, og **Endre formatet** tilbyr ikke **Bankintegrasjon**: bare det å slå på
integrasjonen setter det. Mens integrasjonen er på for kontoen, avvises en endring av
formatet, og det sies hvorfor; slå integrasjonen av først, og endre så formatet tilbake til
filene.

### Koble til banken

I stedet for å importere filer kan en konto leses fra banken selv. I dag er den banken
**Folio**. Noen med `invoices:manage` åpner avatar-menyen › **Administrer arbeidsområde** ›
**Integrasjoner** › **Bank**:

1. Under **Tilkobling** velger du **Bank** — **Folio** — limer inn **API-nøkkel**en som er
   laget i banken, og klikker **Koble til**. Nøkkelen kontrolleres hos banken først og
   lagres bare hvis banken godtar den; etterpå vises bare de fire siste tegnene. Kortet sier
   hva en nøkkel kan gjøre: den leser alle kontoer og transaksjoner i selskapet, og den kan
   ikke flytte penger — en betaling laget med den er et utkast til en person signerer den
   med BankID.
2. Under **Kontoer** listes bankens kontoer slik banken svarer nå. Velg **Startdag** — i dag
   eller tidligere, høyst 13 måneder tilbake; ingenting som er bokført før den, leses, så betalinger som allerede er registrert,
   registreres ikke på nytt — og slå på bryteren. Bare selgerens **Bankkonto**, eller en som
   en utstedt faktura har skrevet ut, kan slås på, og aldri en kortkonto; raden sier hvorfor
   når en ikke kan.
3. Kontoens format blir **Bankintegrasjon**. En konto som hadde **OCR giro** eller
   **camt.054**, beholder det gamle formatet som det tidligere, med skjæringsdagen, slik en
   endring av formatet gjør.

Fra da av kommer kontoens innbetalinger av seg selv: se
[Innbetalinger hentet fra banken](#innbetalinger-hentet-fra-banken). Raden til hver konto
viser statusen, når den sist ble lest, og hvorfor, når bankens svar ble avvist.

**Bytt nøkkel** lagrer en ny nøkkel på samme måte, og henter tilbake en konto banken hadde
avvist den gamle nøkkelen for. **Koble fra** fjerner nøkkelen og slår av alle kontoer;
bankfilene, betalingene som er registrert fra dem, og formatet til hver konto blir stående.
Når installasjonen ikke tillater bankintegrasjon, sier siden det, og knappen **Koble til**
er ikke aktiv; en konto integrasjonen er slått på for, listes fortsatt, så den kan slås av
([Innbetalinger fra banken](/nb/admin/payments/#bankintegrasjonen)).

### Innbetalinger hentet fra banken

En konto bankintegrasjonen leser, trenger ingen fil. Omtrent hvert 30. minutt spør Vantigo
banken om kontoens innbetalinger de siste dagene, og hver av dem avstemmes på KID-en slik
en innbetaling fra en fil blir: en som peker på en utstedt faktura, registreres med en gang,
og resten går til [avvikskøen](#avvikskøen). Utbetalinger fra kontoen — lønn, leverandører
— kortkjøp og overføringer mellom selskapets egne kontoer telles bare, og beholdes aldri.

- **Hent nå**, ved siden av **Importer** på **Innbetalinger** (og på Bank-siden, for noen
  med `invoices:payments`), spør etter alle kontoer med en gang; innbetalingene kommer innen
  ett minutt. En konto som er lest de siste to minuttene, spørres ikke igjen, og en banken
  har bedt om å vente med, spørres når banken tillater det. Under knappene viser hver konto integrasjonen leser, statusen og når den sist
  ble lest.
- Hver henting som ga nye innbetalinger, listes blant filene som **Bankintegrasjon ·
  Folio**, med tallene sine, og åpnes som en fil. En innbetaling banken viser igjen ved en
  senere henting, kjennes igjen og registreres ikke to ganger.
- Der en fil sier hvem som lastet den opp, og en linje eller en betaling hvem som
  registrerte den, sier en betaling integrasjonen registrerte av seg selv,
  **bankintegrasjonen**. En du fordeler fra avvikskøen, registreres av deg.
- En innbetaling uten KID venter i køen som **Ingen KID**, med forslagene, til ett klikk
  fordeler den.
- **At banken sender en betaling tilbake**: banken merker ingen tilbakeføringer, så penger
  som sendes tilbake, kommer som en utbetaling, som integrasjonen ikke beholder.
  Betalingen blir stående registrert til noen fjerner den med en begrunnelse.
- En innbetaling som ikke kan avstemmes i det hele tatt — KID-en peker på en faktura i en
  annen valuta, for eksempel — venter i bunken sin; resten avstemmes likevel, og kontoens
  rad på Bank-siden sier hvilken innbetaling det er.

Når banken avviser nøkkelen, ikke kan nås tre ganger på rad, eller svarer en henting
Vantigo ikke kan ta imot, sier kontoens status det på Bank-siden, og dashbordets liste
**Trenger oppfølging** forteller det til alle med `invoices:manage` — *Banken avviste
API-nøkkelen*, *Bankintegrasjonen klarer ikke å lese kontoen som slutter på …* eller
*Bankintegrasjonen avviste en bunke for kontoen som slutter på …* — med lenke til
Bank-siden. Ingenting registreres fra en avvist henting, og **en avvist konto leser
ingenting i mellomtiden**: det samme svaret avvises ved hver lesing. Veien ut, for noen med
`invoices:manage` på Bank-siden, er å slå kontoen av og så enten slå den på igjen med en
**Startdag** etter transaksjonen siden navngir — registrer den betalingen for hånd hvis den
var en — eller gå tilbake til å importere kontoens bankfiler (**Endre formatet** under
**Innbetalinger**).

**Regnskapet leser den samme tilkoblingen.** Med Regnskap slått på kan en bankkonto i
regnskapet få hele kontoutskriften fra denne tilkoblingen — også utbetalinger, kortkjøp og
overføringer mellom egne kontoer, som Fakturering ikke tar vare på — uten en ny nøkkel
([Regnskap › Bankintegrasjonen som kilde](/nb/user/accounting/#bankintegrasjonen-som-kilde)).
Innbetalingene Fakturering registrerer fra integrasjonen eller fra en bankfil, avstemmes da
mot regnskapets kontoutskriftlinjer med bankens egen referanse. En innbetaling fra en kunde
registreres alltid her, i Fakturering, aldri kontert i Regnskap
([hvorfor](/nb/user/accounting/#hvorfor-innbetalinger-fra-kunder-registreres-i-fakturaer)).

**En ekte andre betaling som ser ut som en gjentakelse.** En betaling holdes tilbake som
**Et mulig duplikat**, og registreres ikke, når en betaling fra **en annen fil** til samme
konto, bokført samme dag, med samme beløp og samme KID, allerede er registrert — fordi det
er slik én betaling ser ut i to av bankens filer: en melding i løpet av dagen og en ved
dagens slutt, eller en OCR giro- og en camt.054-fil fra samme dag. En kunde som virkelig
betaler samme beløp to ganger samme dag med samme KID, og der de to betalingene kommer i
hver sin fil, får derfor den andre lagt i køen. Sjekk kontoutskriften; er begge
betalingene ekte, finner du linjen i avvikskøen og klikker **Fordel** — mot fakturaen,
purrekravene eller en annen faktura — som for en hvilken som helst annen betaling. To
slike betalinger i samme fil registreres begge.

## Avvikskøen

**Avvikskøen**, nederst på **Innbetalinger**, har betalingene avstemmingen ikke kunne
plassere, fra en fil eller [fra bankintegrasjonen](#innbetalinger-hentet-fra-banken), og
duplikatene — det som venter på en person. Den åpner på **I køen**;
duplikatene står under statusen **Duplikat**. Filtrer den på **Status**, **Årsak** og
**Fil** (skriv for å finne en fil; den tilbyr de siste 500 filene og sier fra når det er
flere), eller kryss av for **Bare betalinger med en rest
som ikke er ført** for å se betalinger som er ført delvis, avstemt og senere fjernet, eller
avvist som penger som skal tilbake. Hver linje viser dagen banken bokførte den, KID-en
eller ellers teksten, betaleren og kontoen deres, beløpet, det som er ført — hver betaling
lenket til fakturaen sin, en fjernet en gjennomstreket — det som ikke er ført, og tilstand
og årsak. **Detaljer** viser hva som har skjedd med linjen, hvert steg med når, og om det var av deg,
en annen bruker eller bankintegrasjonen,
fakturaene den kan betale, og for et mulig duplikat linjen den kan gjenta: den linjens fil,
bokføringsdag og betalinger, og om banken tilbakeførte en betaling fra den.

Hver årsak med vanlige ord, og hva du gjør:

| Årsak | Hva den betyr | Hva du gjør |
| --- | --- | --- |
| **KID-en er ikke gyldig** | KID-ens kontrollsiffer er feil | **Fordel** den for hånd, eller avvis den |
| **Ingen faktura har denne KID-en** | et annet systems eller en annen avtales KID | **Fordel** den, eller avvis den |
| **Fakturaen er kreditert** | KID-ens faktura er kreditert i sin helhet | **Ikke en kundebetaling**, med en merknad: pengene skal tilbake, og betales tilbake utenfor Vantigo |
| **Ingenting er igjen å betale** | fakturaen er betalt, og betalingen er mer enn purrekravene | **Hold resten som kreditt**, eller **Ikke en kundebetaling** med en merknad |
| **Mer enn det som skyldes** | mer enn utestående beløp og purrekravene | **Hold resten som kreditt**: det som står åpent betales, og resten blir kundens kreditt; eller **Fordel** det som skyldes mot fakturaen og purrekravene, med resten stående som ikke ført |
| **Ingen KID** | betalingen har ingen KID | **Fordel** den mot én eller flere fakturaer fra forslagene |
| **Et negativt beløp** | en OCR-linje med minustegn | **Ikke en kundebetaling**, med en merknad |
| **En tilbakeføring** | banken tok en betaling tilbake | **Behandle tilbakeføring** |
| **En Vipps-utbetaling** | en utbetaling fra Vipps, ikke en kundes betaling | **Ikke en kundebetaling** |
| **Betalt før fakturaen ble utstedt** | bokført før KID-ens faktura ble utstedt | **Fordel** den etter å ha sjekket, eller avvis den |
| **Betalt til en annen konto** | ikke til kontoen fakturaen viste | **Fordel** den etter å ha sjekket, eller avvis den |
| **Et mulig duplikat** | kontoens skjæringsdag, eller samme betaling allerede registrert fra en annen fil | **Bekreft duplikat**, eller **Fordel** den som en egen betaling |
| **Betalingen ble fjernet** | en avstemt betaling der alle registreringene ble fjernet, gjenåpnet | **Fordel** den på nytt, eller avvis den |
| **Fakturaen er avskrevet: registrer den som innbetalt etter avskrivning** | KID-ens faktura er [avskrevet](#å-avskrive-en-faktura) | **Registrer innbetaling etter avskrivning** på fakturaen, og så **Ikke en kundebetaling** med en merknad |
| status **Duplikat** | en tidligere eller overlappende fil brakte samme linje | **Bekreft duplikat**, eller **Behold som egen betaling** |

**Fordel.** Dialogen **Fordel linje …** åpner med fakturaene betalingen kan betale — den KID-en
pekte på, og forslagene: en faktura hvis nummer står i betalingens tekst, en hvis
utestående beløp er betalingens beløp, en åpen faktura for en kunde som har betalt fra samme
konto før — fylt ut i rekkefølge, hver med inntil utestående beløp, til betalingen er
brukt opp. Legg til en annen med **Legg til en faktura etter nummer**, eller fjern en. For
hver faktura fyller du inn **Hovedstol** og **Purrekrav** den betaler; en betaling kan
betale bare purrekravene på en faktura som allerede er betalt. Summen under sier hvor mye
som føres og hvor mye som blir stående som ikke ført, og fordelinger som til sammen er mer
enn det som er igjen av betalingen, avvises i dialogen før noe sendes. Klikk **Fordel**. En
avvisning sies med ord, og ingenting føres: et beløp over en fakturas utestående beløp
nevner fakturaen og det beløpet, en betaling av purrekrav over det som står ute nevner det
som står ute, og en faktura utstedt etter at banken bokførte betalingen, kan ikke betales
av den. Det som ikke føres, blir stående synlig på linjen.

**Hold resten som kreditt.** For en linje som er mer enn fakturaen hadde utestående, eller
som kom for en faktura som allerede er betalt: dialogen **Hold resten av linje … som
kreditt** fører det fakturaen — den KID-en peker på — har utestående, som en betaling, og
holder resten som fakturakundens [kreditt](#kundens-kreditt), med en valgfri **Merknad**.
Klikk **Hold resten som kreditt**. Linjen er behandlet, og det som er ført fra den, viser
kreditten (*Faktura 1001, holdt som kreditt: NOK 300,00*). En linje som er holdt som
kreditt, gjenåpnes ikke mens kreditten står; en tilbakeføring av den tar kreditten
tilbake.

**Ikke en kundebetaling.** For en Vipps-utbetaling, en betaling tilbakebetalt utenfor
Vantigo eller et annet systems KID: si hva den er, eller hva som ble gjort med den, i
**Merknad**, og klikk **Avvis**.

**Behandle tilbakeføring.** Dialogen tilbyr betalingene tilbakeføringen kan ta tilbake —
de som er registrert fra banklinjer med samme konto og beløp, bokført samme dag eller
tidligere; den leser de siste 500 slike linjene av hvert slag og sier fra når det er
flere — en eldre betaling tilbys da ikke — og sier fra når de ikke kunne leses, i stedet
for at det ikke finnes noen. Kryss av for den den tilbakefører — en betaling, eller kreditt
en linje holdt for kunden (*Kreditt holdt fra faktura 1001*) — eller velg **Ingen betaling
fjernes; merknaden sier hvorfor** og skriv merknaden, og klikk **Behandle
tilbakeføringen**. Hver valgt betaling fjernes med begrunnelsen «Reversed by the bank»,
hver valgt kreditt tas tilbake — det avvises mens kunden har brukt den — og linjen den kom
fra, føres aldri igjen. En betaling som fjernes her, går som den ville gått fra fakturaen:
kreditten som ble holdt ved siden av den, tas tilbake (det avvises mens kunden har brukt
den), og en faktura den gjenåpner, får tilbake det en kreditnota hadde flyttet til kundens
kreditt. En betaling gjort med kundens kreditt er ingen banks å ta tilbake: fjern den på
fakturaen. Uten en betaling eller en merknad avvises tilbakeføringen, med ord. En
tilbakeføring som peker på feil betaling, kan ikke angres: registrer den betalingen på
nytt for hånd.

**Duplikater.** **Bekreft duplikat**, med en valgfri merknad, beholder linjen og
registrerer ingenting. **Behold som egen betaling** gjør en duplikatrad til en egen
betaling, tilbake i køen som et mulig duplikat, klar til å fordeles med **Fordel**; det avvises når banken
tilbakeførte en betaling fra linjen den gjentar, fordi de pengene gikk tilbake.

**Gjenåpne.** En behandlet linje — eller en avstemt der alle betalingene ble fjernet — går
tilbake til køen med **Gjenåpne**, med sin årsak. Det avvises så lenge en betaling
registrert fra linjen fortsatt står (fjern den på fakturaen først); en linje banken
tilbakeførte en betaling fra, får aldri tilbudet.

Hver handling kontrolleres på nytt idet den gjøres: en linje noen andre har behandlet i
mellomtiden, avvises, med ord, og ingenting endres.

En banklinje er i NOK. En linje der KID-en peker på en faktura i en annen valuta, betales
aldri automatisk: den venter som *Fakturaen er i en annen valuta*. **Bruk** spør, for den
fakturaen, hvor mye linjen betaler i fakturaens valuta og linjens andel i NOK; **Hold som
kreditt** betaler den på samme måte og holder resten av linjen som kundens kreditt i NOK.

## Purringer

Vantigo sender purringer på forfalte fakturaer: brev med gebyret, kompensasjonen og
forsinkelsesrenten loven tillater, på e-post eller på papir
([purringer](/en/reference/invoices/#reminders)). Det de krever, holdes atskilt fra det
fakturaen selv gjelder, og hvert tall i et brev fastsettes den dagen det sendes.

**En fakturas brev.** Siden til en utstedt faktura har kortet **Purringer**. Øverst står
hva som kommer neste gang, slik Vantigo vurderer det i dag: *Neste: en purring*, *Neste:
et inkassovarsel* eller *Neste: overlever fakturaen til et inkassoselskap* — et forslag;
Vantigo gjør det aldri selv — fra en dag, med brevet slik det ville gått i dag: totalen,
fristen, gebyret, kompensasjonen og rentene. Eller det står hvorfor ingen brev går —
fakturaen står på vent, er overlevert, kunden skal ikke purres, purringer er slått av, et
brev er på vei, fristen i forrige brev er ikke passert, ingen levering innen forfall er
registrert, en sats mangler for et halvår, eller regelverket er ikke gjennomgått — og
hvorfor et brev krever mindre enn det kunne, for eksempel *Ikke gebyr: det har gått under
14 dager siden forrige brev.* Under står hvert brev med nummeret sitt: en **Purring**, en
purring som varsler overlevering til inkasso, eller et **Inkassovarsel**; hvordan det
sendes (**E-post**, med adressen, eller **Papir**); statusen — **I kø**, **Venter på
utskrift**, **Skrevet ut, ikke bekreftet postlagt** (med utskriftsbunken), **Sendt**,
**Feilet** eller **Trukket tilbake** — med hvorfor et brev i kø venter, hvorfor et brev
feilet, og hvorfor og av hvem et brev ble trukket tilbake; datoen, fristen og totalen.
**PDF**-en til et utskrevet eller sendt brev lastes ned ved siden av det av alle som kan
lese fakturaen. Den som har `invoices:payments`, kan trekke tilbake et brev som ikke er
sendt (**Trekk tilbake**), med en begrunnelse — et utskrevet brev kan allerede ligge i
posten, så ta det ut først; et som sendes på e-post i samme øyeblikk, avvises — og sende et
som feilet på nytt (**Send på nytt**).

**Forfallslisten og purrekjøringer.** Vantigo vurderer hver forfalte faktura: hva som
kommer neste gang, med brevet slik det ville gått i dag, og om bankdataene er ferske nok
til å stole på. Den som har `invoices:payments`, forhåndsviser en kjøring og gjør den så:
brevene lages, på e-post til kundens purreadresse eller på papir, og tallene i dem
fastsettes når de sendes. Begge deler finnes under **Forfalt**
([Forfalte fakturaer og purringer](#forfalte-fakturaer-og-purringer); referansens
[forfallsliste](/en/reference/invoices/#the-overdue-list) og
[kjøringer](/en/reference/invoices/#runs)).

**Betalt på fristen.** En betaling som er gitt i oppdrag på fristen i et brev, er i tide,
og banken kan bokføre den dager senere. En OCR-girofil sier når en betaling ble gitt i
oppdrag; en camt.054-fil gjør det ikke, så en betaling derfra vurderes etter dagen den ble
bokført. Standardinnstillingen på 3 dagers karenstid etter en frist, før neste brev,
dekker en betaling gitt i oppdrag på fristen og bokført etter en vanlig langhelg; påsken
kan ta lenger tid, og da er det bekreftelsen en kjøring ber om når den siste bankfilen er
gammel, som er vernet. Med 1 dags karenstid kan en slik betaling utløse et nytt gebyr som
aldri ettergis: hold karenstiden på 3 dager eller mer når bankfilene dine er camt.054.

**Forhåndsvise en del av listen.** En forhåndsvisning kan avgrenses til én kunde eller til
fakturaer med forfall før en dag, slik forfallslisten kan — og må avgrenses når over 5 000
fakturaer har forfalt.

**Slik sendes et brev på e-post.** Vantigo sender brevene som går på e-post selv, i
bakgrunnen, ett om gangen. Hvert brev vurderes på nytt den dagen det går: datoen, fristen
— minst 14 dager fram — gebyret og renten er den dagens, ikke kjøringens, og et brev som
ville gått etter midnatt, vurderes på nytt den nye dagen; en faktura som er
betalt, satt på vent eller overlevert i mellomtiden, får ikke brevet, og brevet trekkes
tilbake med årsaken. Brevet er en PDF, vedlagt en kort e-post på kundens språk, sendt fra kanalen
valgt under **Utsending**, og svar går til e-postadressen i fakturainnstillingene. Er
utsendingen avslått, eller kan den valgte kanalen ikke sende, feiler forsøket med
*Utsending er avslått i fakturainnstillingene, eller den valgte kanalen kan ikke sende.*, og
brevet prøves på nytt når en kanal er valgt — innen de 48 timene etter at et brev som ikke kan gå, feiler. Et brev som mangler satser eller en gjennomgått
regelordning, venter, og går når de er på plass. Et brev e-postserveren fortsetter å
avvise, feiler etter 48 timer; det kan da sendes på nytt eller trekkes tilbake fra kortet
**Purringer** ([brev](/en/reference/invoices/#letters),
[jobben](/en/reference/invoices/#the-worker)).

**Brev på papir.** Et brev på papir går når det postlegges. Den som har
`invoices:payments`, skriver ut brevene som venter på utskrift, for dagen de skal
postlegges — i dag eller inntil en uke fram — og hvert brev vurderes for den dagen: datoen,
fristen og gebyret er postleggingsdagens. Et brev som ikke kan gå den dagen, holdes utenfor
og navngis: trukket tilbake i mellomtiden, venter på en sats eller en gjennomgått
regelordning, eller ikke lenger aktuelt — fakturaen er betalt, satt på vent eller
overlevert. Brevene i bunken kommer som én PDF, som kan lastes ned på nytt. Når bunken er
postlagt, bekrefter du at den ble postlagt den dagen, og brevene er sendt; et gebyr dagen
ikke lenger gir grunnlag for — fakturaen er betalt, satt på vent eller overlevert etter
utskriften — ettergis. Ble bunken postlagt en annen dag, må den skrives ut på nytt for
dagen den går. Blir en bunke bekreftet postlagt, eller skrevet ut på nytt, mens den
fortsatt skrives ut, beholder den brevene som allerede er skrevet ut i den; resten
navngis og venter på en annen bunke. Dette gjøres under **Forfalt** → **Papirbrev**
([Skrive ut og postlegge papirbrev](#skrive-ut-og-postlegge-papirbrev); referansens
[papir og postlegging](/en/reference/invoices/#paper-and-posting)).

En faktura der banken har godtatt AvtaleGiro-trekket, venter på det: første brev sendes
ikke før en virkedag etter at forfallsdatoen har gått uten betaling, og til da er neste
handling **Venter** med AvtaleGiro som grunn ([Sende som eFaktura](#sende-som-efaktura)).

### Forfalte fakturaer og purringer

**Forfalt** i sidemenyen viser hver forfalte faktura til alle med `invoices:access`, hver
vurdert per i dag. En rad viser fakturaen, kunden — merket **På vent**, **Overlevert**,
**Purres uten gebyr og renter**, **Purres ikke** eller **Ikke levert innen forfall** når det
gjelder — forfallsdatoen, dagene forfalt, det som er utestående, utestående gebyr og
renter, rentene et brev i dag ville kreve, siste brev og statusen det har, og hva som skal
skje: en **Purring**, et **Inkassovarsel** eller **Overlever til inkasso** fra en dag,
**Venter** til en dag, eller **Stoppet** — hver med årsakene i ord, de samme som kortet
**Purringer** på fakturaen gir. Filtrer etter kunde, neste steg og forfallsdato; **Også
betalte fakturaer med utestående gebyr eller renter** tar med de betalte fakturaene der
gebyr eller renter fortsatt skyldes. Over 5 000 forfalte fakturaer må avgrenses etter kunde
eller forfallsdato.

Over listen står hvor ferske bankdataene er: *Bankdata bokført til og med …*, eller
**Bankdataene er gamle** når den siste bankbokføringen som er importert — eller den
tidligste dagen bankintegrasjonen leste noen av kontoene sine til og med — er eldre enn
grensen i purreinnstillingene, alltid når ingen av dem finnes, og hver gang en konto
bankintegrasjonen leser, ikke er lest ennå, står som **Avvist**, **Feiler** eller **Nøkkel
avvist**, eller har en innbetaling den ikke kunne avstemme, fordi innbetalinger da kan
mangle. Brev
vurdert på gamle bankdata kan kreve gebyr og renter av fakturaer som er betalt. Når en
konto importeres som OCR-giro, står en merknad om at betalinger uten KID aldri kommer med i
en slik fil: **registrer betalingene uten KID for hånd først, og gjør så kjøringen**.

Med `invoices:payments` åpner **Send purringer** forhåndsvisningen av en kjøring, avgrenset
til kunden og forfallsdatoen listen er filtrert på. Den viser hvert brev slik det ville gått
i dag: hva slags brev, hvordan det går og til hvem — på papir når kunden vil ha e-post men
ikke har noen purreadresse, eller når utsendingen er avslått eller den valgte kanalen ikke kan sende, sagt ved
siden av — fristen, totalen med gebyr, kompensasjon og renter, og hvorfor det krever mindre
enn det kunne. Alle brevene er valgt fra start; fjern krysset for dem som ikke skal sendes.
Under dem står fakturaene som ikke får brev i dag, med årsaken, og over dem advarslene: en
sats mangler for et halvår, eller gjennomgangen av regelverket er utløpt. Når
bankdataene er gamle og et valgt brev krever gebyr eller renter, kryss av for
**Bankdataene er gamle: gjør kjøringen med gebyr og renter likevel** — eller importer den
siste bankfilen først; brev uten gebyr og renter holdes aldri tilbake av dette. **Send N
brev** gjør kjøringen, høyst 500 brev om gangen. Den sier hvor mange brev som ble laget,
navngir hver faktura den hoppet over — betalt siden forhåndsvisningen, et annet brev på vei,
satt på vent, eller kunden anonymisert — og lenker til kjøringens egen side: brevene med
statusen sin, telt opp, der et brev som ikke er sendt, kan trekkes tilbake og et som
feilet, sendes på nytt. Kjøringene står under forfallslisten. Hver avvisning sies i ord; en
manglende sats navngir satsen og halvåret.

**Fradrag for tap på krav i mva-meldingen.** Ett av grunnlagene for at et krav regnes som
endelig tapt for merverdiavgiften, er at det er en kundefordring som ikke er innfridd seks
måneder etter forfall, til tross for **minst tre purringskrav med normale
purringsintervaller og slik aktivitet fra kreditors side som forholdene tilsier**
([merverdiavgiftsforskriften § 4-7-1 første ledd bokstav b](https://lovdata.no/forskrift/2009-12-15-1540/§4-7-1));
leddets andre grunnlag omfatter blant annet inndriving som har mislyktes. Et
inkassovarsel teller som ett av de tre purringskravene
([KMVA 8156](https://www.skatteetaten.no/en/rettskilder/type/vedtak/klagenemnda-for-merverdiavgift/kmva-8156/)).
Med standardinnstillingene sender Vantigo to brev før det foreslår overlevering til
inkasso. For tre setter du **Purringer før inkassovarselet** til 2 i purreinnstillingene:
etter inkassoloven av 1988 er det tredje brevet inkassovarselet, som krever at **Send
inkassovarsel** er slått på; etter den nye loven er det purringen som varsler overlevering
til inkasso. Tre brev nås først når en levering innen forfallsdagen er registrert: uten
en slik sender Vantigo høyst to purringer, begge uten gebyr, kompensasjon eller renter, og
fakturaen merkes **Ikke levert innen forfall** på **Forfalt**. Brevene alene er ikke
nødvendigvis nok: i KMVA 8156 la Klagenemnda for merverdiavgift vekt på at
to inkassovarsler ikke ble fulgt opp med inndriving, så dokumenter hva mer du gjorde for å
få inn kravet. Brevene på kortet **Purringer** på hver faktura viser hva som er sendt.

### Skrive ut og postlegge papirbrev

**Forfalt** → **Papirbrev** (med `invoices:payments`) viser brevene som venter på
utskrift, hvert med fakturaen og kjøringen som laget det, alle valgt fra start. Velg
**Postleggingsdag** — i dag eller en av de neste 7 dagene — og **Skriv ut N brev**: hvert
brev vurderes for den dagen, og datoen, fristen og gebyret er den dagens. Svaret navngir
bunken, med **Last ned bunken** for PDF-en, og hvert brev som ble holdt utenfor og hvorfor —
trukket tilbake eller skrevet ut i en annen bunke i mellomtiden, venter på en
sats eller gjennomgangen av regelverket, eller trukket tilbake fordi fakturaen
er betalt, satt på vent eller overlevert siden. Et brev som holdes utenfor på grunn av en
sats eller gjennomgangen, venter fortsatt på utskrift.

**Utskriftsbunker** viser bunkene med postleggingsdagen og statusen: **Skrevet ut, ikke
bekreftet postlagt**, **Postlagt** en dag, eller **Skrevet ut på nytt**; PDF-en til hver
bunke kan lastes ned på nytt. Når bunken er lagt i posten, velger du **Bekreft postlagt**
og dagen den gikk — i dag eller en tidligere dag; en senere dag tilbys aldri. Bare
postleggingsdagen godtas: postlagt en annen dag avvises bekreftelsen i ord, og **Skriv ut
på nytt** tilbys, som setter brevene tilbake til å vente på utskrift, for å skrives ut for
dagen de går. En bunke for en senere dag kan ikke bekreftes før den dagen. Brevene i en
bekreftet bunke er sendt; svaret navngir hvert brev der gebyret eller kompensasjonen ble
ettergitt som krevd ved en feil, og hvorfor — fakturaen er betalt, satt på vent eller
overlevert etter utskriften — og hvert brev som ble trukket tilbake etter utskriften og
derfor ikke ble sendt.

### Purrekrav

Kortet **Purrekrav** på fakturasiden viser det brevene krever, atskilt fra fakturaens eget
utestående beløp: **Krevd** — gebyrene og kompensasjonen de sendte brevene krevde, og
rentene i det siste brevet — **Ettergitt**, **Betalt** og **Utestående**, og **Purrekrav å
betale tilbake** når et krav ble betalt og så ettergitt (tilbakebetalingen gjøres utenfor
Vantigo). Når forsinkelsesrente er slått på, står også rentene påløpt til i dag — bare et
tall; et brev krever dem. Under står hver betaling av purrekrav, en fjernet en
gjennomstreket med begrunnelsen, og hver ettergivelse
([purrekrav](/en/reference/invoices/#charges)).

Den som har `invoices:payments`, klikker **Registrer en betaling av purrekrav** så lenge
noe står ute: **Betalingsdato** (i dag, samme dag som fakturadatoen eller senere og ikke
etter i dag) og **Beløp** — forhåndsutfylt med de utestående purrekravene, og aldri mer: en
overbetaling avvises med det utestående beløpet nevnt — med en **Referanse** og en
**Merknad**. En betaling av purrekrav dekker først gebyrene og kompensasjonen, eldste brev
først, deretter rentene. En feil betaling fjernes med en begrunnelse, slik en betaling
gjør. En betaling av selve fakturaen registreres på kortet **Betalinger**; en
bankbetaling som dekker begge, fordeles i avvikskøen.

### Ettergi et purrekrav

Klikk **Ettergi** på kortet **Purrekrav** (`invoices:payments`) og kryss av det som skal
frafalles: gebyret eller kompensasjonen i et sendt brev — hele kravet i brevet — eller
rentene det siste brevet krevde, som ettergis som et beløp: det brevet krevde og som
fortsatt er ubetalt, ingenting påløpt siden. Velg **Begrunnelse** — *Innsigelsen ble tatt
til følge*, *Krevd ved en feil* eller *Godvilje* — og skriv en merknad. En ettergivelse
fjernes aldri. Ettergivelsene viser hvert krav med brevet, beløpet, begrunnelsen og hvem
som ettergav det og når; en ettergivelse av renter nevner dagen brevet krevde renter til
og med, og en som bankens treff gjorde, sier *Betalt innen fristen likevel*. Et krav som
ikke er krevd, eller som allerede er ettergitt, avvises med ord. Brevene selv er historikk
og beholder det de sa.

### Registrere en levering

En purring kan bare kreve gebyr, kompensasjon eller renter av en faktura som er levert
innen forfall: på e-post, som EHF eller registrert manuelt. Når du overleverte fakturaen
eller sendte den i posten, klikker du **Registrer en levering** på kortet **Leveringer**
(`invoices:issue`), velger **Overlevert** eller **Postlagt**, dagen — fra fakturadatoen
til i dag — og en merknad, og klikker **Registrer**. Kortet viser registreringene under
**Registrert manuelt**, med hvem som registrerte hver. En feil registrering fjernes med en
begrunnelse og blir stående, gjennomstreket; Vantigo avviser fjerningen så lenge et
purrekrav hviler på den leveringen alene — ettergi først de kravene som *Krevd ved en
feil* ([leveringsfaktumet](/en/reference/invoices/#the-delivery-fact)). Uten en levering
innen forfall går bare purringer uten gebyr, og verken inkassovarsel eller overlevering.

### En omtvistet faktura

Når kunden bestrider en faktura, klikker den som har `invoices:payments`, **Sett på vent**
på kortet **Innsigelse** og skriver hva som bestrides. Mens den står på vent, går ingen
purring, forsinkelsesrenten løper videre, og betalinger registreres fortsatt. Brev som ikke
er gått, trekkes tilbake; et utskrevet brev — det kan ligge i posten — og et som sendes på
e-post i samme øyeblikk, gjør det ikke, og siden nevner dem under **Brev som ikke ble
trukket tilbake**, hvert utskrevne med **Trekk tilbake** når du har tatt det ut.

**Fjern fra vent** spør *Var innsigelsen åpenbart grunnløs?* Svaret står på **Nei — den
hadde rimelig grunn**: alle gebyrer og all kompensasjon som er krevd på fakturaen,
ettergis da (innsigelsen tatt til følge), og ingen kreves på den igjen — kortet sier det
etterpå. Bare **Ja — den var åpenbart grunnløs** beholder kravene. Forsinkelsesrente er
ingen kostnad og løper videre uansett
([vent](/en/reference/invoices/#holds-and-the-hand-off-to-collection)).

### Overlevere en faktura til inkasso

Vantigo sender ikke krav til et inkassoselskap; Vantigo registrerer at du gjorde det. På
kortet **Inkasso** (`invoices:payments`) laster **Eksporter til inkassoselskapet** ned
inkassofilen for denne fakturaen — det skyldige beløpet holdt atskilt fra gebyrer og
renter, og det som er ettergitt, i en egen kolonne. Klikk så **Overlever til inkasso** og
oppgi dagen den ble overlevert (ikke før fakturadatoen, ikke etter i dag),
**Inkassoselskap** og **Inkassoselskapets saksnummer**. En faktura uten registrert
levering innen forfall avvises med ord: ble den levert, klikker du **Den ble levert:
registrer leveringen**; ellers krysser du av **Overlever likevel, uten levering innen
forfall** og overleverer igjen. Som når en faktura settes på vent, trekkes brevene som ikke er gått,
tilbake, og de utskrevne nevnes.

Mens den er overlevert, går ingen brev, og betalinger registreres fortsatt: kortet
**Betalinger** sier *Meld fra til inkassoselskapet om hver betaling du får direkte.* Når
kravet kommer tilbake, klikker du **Trekk tilbake overleveringen** med dagen og
begrunnelsen; brev kan følge igjen.

### Purreinnstillinger, regelverket og satser

Under **Fakturainnstillinger** (`invoices:manage`) setter kortet **Purringer** når
purringer går og hva de krever; en endring gjelder brevene som lages etterpå:

- **Tilby purringer** — av: ingen brev lages.
- **Første purring, dager etter forfall** (1 til 60), **Fristen i hvert brev, i dager**
  (14 til 60 — loven krever minst 14), **Karenstid etter en frist, i dager** (1 til 10) og
  **Purringer før inkassovarselet** (0 til 2).
- **Send inkassovarsel** — ditt eget inkassovarsel, bare etter inkassoloven av 1988.
- **Krav overfor en privatperson** (purregebyr eller ingenting) og **Krav overfor en
  næringsdrivende** (purregebyr, kompensasjon for næringsdrivende eller ingenting — aldri
  begge), og **Krev forsinkelsesrente**.
- **Bankdata er gamle etter, i dager** (1 til 30): en kjøring som krever noe på eldre
  bankdata, ber deg bekrefte den.
- **Inkassoregelverket**: den nye inkassoloven trer i kraft en dag som ennå ikke er
  fastsatt, og fra den dagen har ingen brev gebyr. **Den nye loven gjelder fra** står tom
  til dagen er kjent. **Regelverket gjennomgått til og med** er den siste dagen et gebyr
  eller et inkassovarsel lages etter loven av 1988 uten at noen har sett på det igjen —
  høyst ett år fram; kortet sier hvem som gjennomgikk det sist. Etter den dagen venter brev
  med gebyr og inkassovarsler.

Har en kollega lagret innstillingene mens du redigerte, sier kortet **Purreinnstillingene
er endret** og tilbyr **Last inn på nytt**.

Kortet **Inkassosatser** viser **Forsinkelsesrente**, **Kompensasjon for
næringsdrivende** og **Inkassosats** som daterte rader Vantigos utgivelser fyller inn, hver
gjeldende fra sin dag til neste rad av samme slag; raden som gjelder i dag, er merket
**Gjelder**. **Legg til en sats** legger inn en rad før en utgivelse: slaget, dagen den
gjelder fra — etter i dag og etter siste utskrevne eller sendte brev, og 1. januar eller
1. juli for renten og kompensasjonen — verdien innenfor grensene for slaget (rente 0,01 til
30 prosent; kompensasjon 100 til 2 000 og inkassosats 100 til 5 000 kroner) og forskriften.
En rad av samme slag og dag avvises med ord. Dine egne rader som ikke gjelder ennå og som
ingen brev har brukt, kan slettes; en utgivelses rader aldri. Når en utgivelse har en
annen verdi for en rad en administrator la inn, varsler kortet og merker raden med
utgivelsens verdi ([satser](/en/reference/invoices/#collection-rates)).

### En kundes purreregel

Fanen **Fakturaer** hos en kunde slutter med kortet **Purreregel**: **Normal** (brev slik
purreinnstillingene lager dem), **Uten purrekrav** (brev uten gebyr, kompensasjon eller
renter) eller **Ingen purringer** (ingen brev i det hele tatt; kundens forfalte fakturaer
vises fortsatt), med en merknad og hvem som satte den. Alle med `invoices:access` leser
den; den som har `invoices:payments`, endrer den og klikker **Lagre**. En kunde uten
faktura eller kladd her, eller en anonymisert kunde, kan ikke få noen purreregel, og
kortet sier det. Når to kunder slås sammen, vinner den strengeste regelen.

En faktura i en annen valuta purres som alle andre, men brevene krever verken purregebyr
eller kompensasjon — begge er NOK-beløp skrevet for norske skyldnere.
Forsinkelsesrente beregnes fortsatt, i fakturaens valuta.

## Sende et dokument på e-post

### Velge hvor dokumentene sendes fra

Dokumenter og purrebrev går til kundene dine fra **en kanal du velger**, aldri fra
e-postserveren administratoren har satt opp for Vantigos egen e-post. Åpne
**Fakturainnstillinger** og finn kortet **Utsending**, **Dokumenter og purringer sendes
fra**: en liste med hver e-postkanal i [Kommunikasjon](/nb/user/communications/#sett-opp-en-kanal)
— navnet, adressen og et merke med leverandøren, **SMTP** eller **Microsoft 365** — og
**Avslått**. Velg en og klikk **Lagre** sammen med resten av innstillingene (det krever
`invoices:manage`, som resten av siden).

- En kanal merket **Kan ikke sende** — en SMTP-kanal uten lagret legitimasjon, eller en
  Microsoft 365-kanal mens leverandøren er av — vises, men kan ikke velges på nytt. En som
  allerede er valgt, blir stående valgt, og sender ingenting før den er reparert.
- En kanal som er deaktivert eller borte, står som **Avslått – kanalen finnes ikke lenger**.
  Ingenting sendes før du velger en annen; innstillingen endres aldri bak ryggen din.
- **Avslått**, som en ny installasjon starter med, sender ingenting på e-post: knappen
  **Send** finnes ikke, og en kunde som vil ha purringer på e-post, får brev på papir i
  stedet. Å utstede trenger aldri en kanal, og å sende som EHF er en egen innstilling.
- Finnes det ingen kanaler ennå, sier kortet det og peker til **Kanaler** i Kommunikasjon.

### Sende

Åpne en utstedt faktura eller kreditnota og klikk **Send**. Knappen krever
`invoices:issue` og en kanal valgt under **Utsending** som kan sende; ellers finnes
knappen ikke, og innstillingssiden sier det.

Dialogen **Send på e-post** åpnes med **Mottaker** forhåndsutfylt fra kundens
faktura-e-post i faktureringsprofilen — adressen slik den er i dag, ikke slik den var
ved utstedelse. Endre den for å sende dokumentet til en annen adresse; bare *selve
e-postadressen, for eksempel faktura@example.no* godtas. Har kunden ingen
faktura-e-post, eller kunne adressen ikke leses, starter feltet tomt, og du skriver inn
en.

Over feltet viser dialogen det du bør vite før du sender. To er røde og kan ikke
overses: **Kunden forventer EHF** og, fra 1. januar 2027 for en norsk virksomhet,
**Elektronisk faktura er påkrevd** — en PDF på e-post oppfyller ikke plikten; kan
dokumentet sendes som EHF i stedet, sier den første det
([e-post eller EHF](#når-kunden-forventer-ehf-men-du-sender-e-post)). Resten er
merknader: kjøperen er en norsk virksomhet (før 2027), eller kunden foretrekker eFaktura
eller papir. Ingen av dem stopper sendingen. På en faktura som er delvis betalt eller
kreditert, sier en merknad at e-posten bare ber om det utestående beløpet; på en som er
gjort opp, at den sier det ikke er noe å betale.

Under mottakeren tar **Melding** imot en valgfri personlig melding på opptil 2 000 tegn
— *Vises over standardteksten i e-posten.* Den kommer med slik du skriver den, etter
hilsenen, med linjeskiftene bevart, og er aldri en mal: neste sending starter tom.

Klikk **Send**. E-posten går med en gang, fra den valgte kanalens adresse under selgerens
navn, med den lagrede PDF-en vedlagt og en kort tekst — *Faktura 1001 fra <selger>* eller *Invoice 1001 from <selger>* på kjøperens
språk — som ber om utestående beløp til selgerens konto, merket med fakturaens KID når den har
en og med nummeret ellers; svar går til e-posten i
innstillingene ([tekstene](/en/reference/invoices/#sending-a-document)). E-posten er både
ren tekst og en enkel formatert utgave som sier det samme, med logoen dokumentet ble
utstedt med øverst når det har en. En melding
bekrefter *Sendt til …*, og kortet **Leveringer** på dokumentet får en rad med
**Sendt**, **Til** og **Emne**, og den personlige meldingen under emnet — foldet sammen
til første linje, **Vis meldingen** åpner den. Kolonnen **Til** og meldingen vises bare
for den som har `invoices:issue`; andre ser når og under hvilket emne hver sending gikk.
Når kunden anonymiseres, fjernes adressen og meldingen fra raden.

En sending avvises når kunden er anonymisert (*Kunden er anonymisert, og det sendes ikke
mer til den*), når det ikke finnes noen adresse, når dokumentlageret er utilgjengelig,
eller etter mer enn 60 sendinger på ti minutter fra ett sted. Er utsendingen avslått, eller
kan den valgte kanalen ikke sende, sier dialogen *Utsending er avslått i
fakturainnstillingene, eller den valgte kanalen kan ikke sende.* — velg en kanal som over.
Bekrefter e-postserveren ikke sendingen, sier dialogen *E-postserveren bekreftet ikke sendingen. Ingenting ble
registrert; den kan likevel ha kommet fram. Sjekk med kunden før du sender på nytt.* En
rad under **Leveringer** betyr at e-postserveren tok imot e-posten, ikke at den kom
fram: en retur går til kanalens egen postboks og registreres ikke her. Samme
dokument kan sendes på nytt, og loggføres da på nytt.

## Sende som EHF

Å sende som EHF overleverer en utstedt faktura eller kreditnota til kundens eget system
gjennom Peppol-nettverket, med PDF-en inni. Det krever `invoices:issue` og en
installasjon som er satt opp for det — kortet **E-faktura** i innstillingene sier
*Sending som EHF er tilgjengelig* ([Sett opp e-faktura](#sett-opp-e-faktura)) — og et
dokument utstedt til en kunde som hadde en Peppol-ID da.

### Send en faktura som EHF

Åpne det utstedte dokumentet. Hvilken knapp som kommer først, avhenger av kunden:

- Foretrekker kundens faktureringsprofil EHF — eller har kunden en Peppol-ID og ingen
  preferanse — og dokumentet kan sendes, er **Send som EHF** sidens hovedknapp, ved
  siden av **Last ned PDF**, og **Send** (på e-post) står ved siden av som andrevalg.
- Ellers ligger **Send som EHF** på kortet **E-faktura (EHF)**, og tilbys så lenge
  dokumentet kan sendes.

Kan dokumentet ikke sendes, sier kortet hvorfor, med de samme ordene en avvist sending
ville brukt (nedenfor) — eller, når installasjonen ikke er satt opp, *Denne
installasjonen kan ikke sende EHF ennå: se E-faktura i fakturainnstillingene.*

Klikk **Send som EHF**. Dialogen viser hvor dokumentet skal — *Til Peppol-ID 0192:…*,
ID-en dokumentet ble utstedt med — og dokumentet og beløpet, og forklarer hva som skjer:
*Før dokumentet legges i kø, spørres Peppol-nettverket om mottakeren tar imot denne
typen dokument. Et aksesspunkt leverer det deretter, og E-faktura-kortet følger det.*
Er dokumentet allerede sendt på e-post, sier en merknad *Dette dokumentet er allerede
sendt på e-post*; å sende det som EHF i tillegg er lov. Klikk **Send som EHF** i
dialogen. Meldingen *Lagt i kø for sending som EHF* bekrefter det, og kortet viser
**I kø**.

En sending kan avvises; dialogen sier da *Kunne ikke sende som EHF* og hvorfor:

- *Dokumentet ble utstedt til en kjøper uten Peppol-ID, så det kan ikke sendes som EHF.
  Send det på e-post, eller krediter det og utsted det på nytt når kunden har en.*
  Dokumentet beholder kunden slik den var ved utstedelse, så å legge Peppol-ID-en inn på
  kunden etterpå hjelper ikke for dette dokumentet.
- *EHF krever kjøperens referanse eller en ordrereferanse, og dokumentet har ingen av
  dem. Krediter det og utsted det på nytt med en.* Det er fellen utkastet advarer mot.
- *Dokumentet er allerede underveis som EHF, eller levert. Avbryt eller avklar den
  sendingen først.*
- *EHF-en til dokumentet bryter en Peppol-regel, så det kan ikke sendes som EHF*, fulgt
  av *Reglene den bryter:* — en linje med mva-kategori K sies med ord (*En linje har
  mva-kategori K (levering innen EU), som ikke sendes som EHF*), enhver annen regel med
  den offisielle ID-en. Send et slikt dokument på e-post.
- *Mottakeren tar ikke imot dette dokumentet som EHF i Peppol-nettverket. Send det på
  e-post i stedet*, med det nettverket svarte: *Mottakeren er ikke registrert i
  Peppol-nettverket*, eller *Mottakeren er registrert i Peppol-nettverket, men tar ikke
  imot denne typen dokument* — noen mottakere tar imot fakturaer, men ikke kreditnotaer.
- *Peppol-nettverket kunne ikke svare på om mottakeren tar imot EHF. Prøv igjen.*
- At e-faktura ikke er tilgjengelig på denne installasjonen: driftsansvarliges bryter
  eller Peppol-oppslaget er slått av, eller påloggingsdataene til aksesspunktet eller
  selgerens Peppol-ID mangler eller kan ikke lenger leses. Den som har `invoices:manage`,
  ser på **E-faktura** i innstillingene.
- *Dokumentlageret er utilgjengelig*, *Kunden er anonymisert, og det sendes ikke mer til
  den*, eller mer enn 60 sendinger som EHF på ti minutter fra ett sted.

### Følg sendingen på kortet E-faktura (EHF)

Hvert utstedte dokument har kortet **E-faktura (EHF)** ved siden av **Leveringer**.
Det viser siste tilstand med ord, med når dokumentet ble lagt i kø, overlevert, levert
eller feilet, og — for den som har `invoices:issue` — leverandørens referanse og årsaken
til at en sending feilet. Under lister **Sendinger** hvert forsøk, nyeste først, med når
det ble **Lagt i kø**, **Status** og **Mottaker**.

| Kortet sier | Hva det betyr for deg |
| --- | --- |
| **Ikke sendt** | *Ikke sendt som EHF ennå.* |
| **I kø** | Vantigo holder dokumentet og overleverer det til aksesspunktet i løpet av sekunder. Til Vantigo første gang prøver å overlevere det, kan det avbrytes. |
| **Overlevert aksesspunktet** | Aksesspunktet har dokumentet og leverer det. Du trenger ikke gjøre noe: Vantigo får beskjed fra leverandøren og sjekker selv etter fem minutter, igjen etter femten, og så hver time. |
| **Levert til mottakerens aksesspunkt** | Mottakerens aksesspunkt har bekreftet at det fikk dokumentet. Det er det sterkeste beviset Peppol gir — ikke at noen har lest eller godkjent det. Dokumentet kan ikke sendes som EHF igjen. |
| **Feilet** | Det ble ikke levert: aksesspunktet avviste det, mottakeren har forlatt nettverket, eller det sto i kø i to døgn uten å nå leverandøren. Les årsaken, rett det den peker på, og send på nytt — **Send som EHF** tilbys igjen — eller send på e-post. |
| **Ubekreftet – må sjekkes med leverandøren** | Vantigo kan ikke vite om det kom fram: leverandøren tok imot det, men har ikke bekreftet leveringen på sju dager, eller overleveringen ble avbrutt, og leverandøren kan ha det eller ikke. En ny sending venter til en person har avklart den. |
| **Avbrutt** | Noen avbrøt sendingen før den ble overlevert. Dokumentet kan sendes på nytt. |

**Avbryt sendingen** tilbys på en rad i kø for den som har `invoices:issue`, helt til
Vantigo har prøvd å overlevere dokumentet til aksesspunktet; da forsvinner knappen, og
utfallet avgjør. Starter overleveringen idet du klikker, er svaret *Sendingen kan
allerede ha nådd aksesspunktet, så den kan ikke lenger avbrytes* — vent da på
utfallet.

**Avklar** tilbys på en ubekreftet rad. Sjekk først med leverandøren: slå opp sendingen
hos Storecove med leverandørens referanse på kortet, eller med når den ble lagt i kø —
eller spør den i bedriften som har Storecove-kontoen — og se om den ble levert til
mottakerens aksesspunkt eller feilet. Kan ikke leverandøren svare, spør kunden om de
fikk fakturaen. Velg så **Utfall**, **Levert** eller **Feilet**, i **Avklar den
ubekreftede sendingen**, skriv **Hva leverandøren sa** (1 til 500 tegn) og klikk
**Avklar**: *Sendingen er avklart*, og raden viser merknaden som *Avklart: …*.
**Levert** lukker den. **Feilet** lar deg sende dokumentet på nytt, og den sendingen har
nøyaktig den samme EHF-en, slik at kunden, om den første likevel kom fram, har to kopier
av ett dokument, aldri to forskjellige. Vantigo spør også selv leverandøren om en
ubekreftet sending én gang i døgnet i tretti dager, og avklarer den på egen hånd — som
levert, eller som feilet om Storecoves hendelse sier det — om leverandøren til slutt
svarer; merknaden sier da at leverandøren avklarte den, og en sending etter en slik feil
har en ny EHF.

**Last ned EHF (XML)** på hver rad laster ned EHF-en nøyaktig slik Vantigo lagret den da
den ble lagt i kø, navngitt som PDF-en med sendingens nummer lagt til — `faktura-1001-1001.xml`
eller `invoice-1001-1001.xml` — for alle med `invoices:access`. Aksesspunktet bygger EHF-en
det leverer, på nytt ut fra denne filen; kopien det faktisk leverte, oppbevares sammen
med kvitteringen i installasjonens dokumentlager.

### Når kunden forventer EHF, men du sender e-post

E-post er alltid mulig, og ingen av kanalene stopper den andre. Foretrekker kundens
faktureringsprofil EHF, og kan dokumentet sendes som EHF, viser dialogen **Send på
e-post** det røde **Kunden forventer EHF**: *Denne kunden forventer EHF, og dokumentet
kan sendes som EHF. En PDF på e-post oppfyller ikke plikten til e-faktura.* Lukk den og
bruk **Send som EHF** i stedet, med mindre du har avtalt noe annet med kunden. Er
dokumentet allerede underveis som EHF, eller levert, sier e-postdialogen *Dette
dokumentet er allerede underveis som EHF, eller levert*; en e-post sender da kunden en
kopi til.

## Sende som eFaktura

eFaktura legger en faktura i nettbanken til en privatkunde, der kunden godkjenner den
med ett klikk — og har kunden en **AvtaleGiro**-avtale med dere, trekker banken den også
på forfallsdatoen. Vantigo sender begge deler gjennom Mastercard Payment Services (MPS),
med Vantigo som innsender og firmaet deres som utsteder. Det krever `invoices:issue`, en
installasjon som driftsansvarlig har satt opp for det
([eFaktura og AvtaleGiro](/nb/admin/e-invoicing/#efaktura-og-avtalegiro-gjennom-mastercard-payment-services)),
og deres egen eFaktura-avtale med banken, lagt inn under **eFaktura og AvtaleGiro** i
innstillingene (se under).

### Hvem kan få eFaktura

eFaktura er for personer. Vantigo finner personen hos MPS ved kundens telefon, e-post,
fødselsdato, navn og fakturaadresse — aldri ved fødselsnummer, som Vantigo ikke lagrer.
Jo flere av disse kunden har, desto sikrere treff: to av telefon, e-post og fødselsdato
er nok alene; med bare én må også navnet eller adressen stemme. Fødselsdatoen legges inn
på kundens kort **Kontakt og adresser** (Kunder).

Svaret tas vare på i sju dager og spørres på nytt før en sending når det er eldre. På
kundens fane **Fakturaer** viser kortet **eFaktura** svaret — **Funnet**, **Ikke funnet**,
**Sperret** (personen har sperret eFaktura fra dere) eller **Tvetydig** (flere personer
passer) — og når det ble sjekket. **Sjekk eFaktura** spør på nytt nå. En person som er
funnet, får fakturaen når personen tar imot alt i nettbanken, eller har en
eFaktura-avtale med dere.

### Sett opp eFaktura og AvtaleGiro

I **Fakturainnstillinger** har kortet **eFaktura og AvtaleGiro** (`invoices:manage`)
avtalene slik banken registrerte dem hos MPS:

- **eFaktura-avtale** og **AvtaleGiro-avtale**: **Ingen**, **Under behandling** eller
  **Aktiv**. Å sende som eFaktura krever at den første er **Aktiv**.
- **Navn i nettbanken**, høyst 40 tegn, navnet banken viser fakturaen under.
- **Kortnavn for AvtaleGiro**, høyst 10 tegn, og **Konto for AvtaleGiro**, de 11 sifrene
  trekkene betales inn på — begge trengs for AvtaleGiro.

Klikk **Lagre**, deretter **Kontroller**: *Kontrollert*, *Avvist* eller *Ikke nådd*. Når
kortet sier *Denne installasjonen er ikke satt opp for å sende eFaktura ennå*, har ikke
driftsansvarlig slått det på. Kortet viser også hvor mange eFakturaer som ble sendt hver
måned — MPS og banken tar betalt per faktura, og de gebyrene er firmaets.

**AvtaleGiro** er en bryter på det samme kortet. Å slå den på krever KID-avtalen
([se under](#avtalegiro-og-kid)) og en aktiv AvtaleGiro-avtale med konto, og nektes når
KID-en ikke har plass til kunde-KID-ene. Mens den er på, får hver faktura til en person
en linje under betalingsopplysningene — *AvtaleGiro: opprett avtale i nettbanken med
KID 9…* — KID-en kunden oppretter AvtaleGiro-avtalen med i nettbanken. Vantigo henter
avtalene fra MPS én gang i døgnet. En avtale der KID-en ikke viser til noen kunde, står
under **AvtaleGiro-avtaler uten kunde**: skriv kundens ID og klikk **Knytt til kunde**
(`invoices:payments`). KID-en i avtalen bærer kundenummeret den ble laget for; å knytte
den til en kunde med et annet nummer krever at **KID-en viser til et annet kundenummer**
er krysset av og en begrunnelse, som tas vare på. Bare en person som ikke er slått
sammen eller anonymisert, kan få en avtale.

### Send en faktura som eFaktura

Åpne den utstedte fakturaen og klikk **Send som eFaktura**, som vises når fakturaen kan
sendes. Dialogen forklarer: *Fakturaen går til kundens nettbank. Har kunden en
AvtaleGiro-avtale, og forfallsdatoen gir banken tid, trekkes den også med AvtaleGiro.*
Klikk **Send som eFaktura**. Meldingen sier *Lagt i kø for sending som eFaktura.*, og
enten *AvtaleGiro går med.* eller hvorfor ikke:

- *kunden har ingen aktiv AvtaleGiro-avtale*;
- *forfallsdatoen er for nær for banken* — AvtaleGiro krever at forfallsdatoen er minst
  fire dager etter neste virkedag, regnet fra klokka 14.00;
- *beløpet er over kundens beløpsgrense for AvtaleGiro*.

eFakturaen går da alene, og kunden betaler den i nettbanken.

En sending kan nektes, og dialogen sier *Kunne ikke sende som eFaktura* og hvorfor:
forfallsdatoen må være minst tre dager og høyst tolv måneder fram; fakturaen må være i
NOK og ha KID; *Kunden kan ikke få eFaktura*, med om kunden ikke ble funnet, sperrer dere,
ikke har avtale med dere eller passer med flere personer; eller fakturaen er allerede
sendt som eFaktura.

**Kreditnotaer** kan ikke sendes som eFaktura — nettverket fører ingen. Dialogen sier
*Kreditnotaer kan ikke sendes som eFaktura. Send den på e-post eller i posten.* Å utstede
en kreditnota på en faktura med et AvtaleGiro-trekk ber om at trekket stoppes: fram til
klokka 14.00 dagen før forfall stopper banken det, og kortet sier **stoppet**; etter det
er det for sent — *Det var for sent å stoppe trekket. Et overskudd blir kundens
tilgode.*

Det samme skjer når fakturaen **gjøres opp på en annen måte** mens trekket ennå er på
vei — betalt manuelt, med kundens kreditt, med en innbetaling ført fra køen eller fordelt
på flere fakturaer, avrundet eller avskrevet: Vantigo ber banken stoppe trekket innen et
minutt eller så. Er det for sent, kommer trekket likevel, men det betaler aldri fakturaen
to ganger: det fakturaen ikke lenger har åpent, holdes som kundens kreditt, og trekket
merkes **betalt**. Et trekk fra bankfeeden venter i køen på **Hold resten som kreditt**.

### Følg sendingen på kortet eFaktura

Kortet **eFaktura** ved siden av **E-faktura (EHF)** viser tilstanden — **I kø**,
**Sendt**, **I nettbanken**, **Feilet**, **Venter på bekreftelse** eller **Avbrutt** —
hver sending med om den gikk med AvtaleGiro, og AvtaleGiro-trekket: *sendt til banken*,
*blir trukket*, *avvist*, *blir stoppet*, *stoppet*, *betalt* eller *ikke betalt*, med beløp og
forfallsdato. *Banken merker at beløpet er over kundens beløpsgrense* når banken
flagger det. Et trekk er betalt når bankfilen kommer og KID-en — kundens AvtaleGiro-KID —
passer med trekket som forfaller den dagen med det beløpet; Vantigo registrerer da
betalingen og merker trekket **betalt**. En innbetaling med en kunde-KID som ikke passer
med noe trekk, venter i unntakskøen som *Ingen faktura har denne KID-en*.

Et trekk ingen bankfil har betalt fem virkedager etter
forfallsdatoen, er *ikke betalt*, og fakturaen purres da som alle andre; et trekk som
kommer senere, betaler den likevel.

**Venter på bekreftelse** betyr at Vantigo leverte eFakturaen, men aldri fikk svar,
eller at MPS ikke har gitt noe utfall på sju dager. Vantigo fortsetter å spørre MPS én
gang i døgnet, ved sendingens egen referanse, i 37 dager, og avgjør den selv når MPS
svarer — feilet, hvis MPS aldri fikk den. En person kan avgjøre den før: sjekk med banken
eller MPS, klikk **Avklar** på raden, velg **Levert** eller **Feilet** og skriv hva du fikk
vite. Et AvtaleGiro-trekk banken ennå ikke hadde godtatt, stoppes da på Vantigos side;
trekker banken det likevel, venter betalingen i unntakskøen på en person.

En faktura med et AvtaleGiro-trekk banken skal gjøre, purres ikke før en virkedag etter
at forfallsdatoen har gått uten betaling; fram til da sier purringen *venter*, med
AvtaleGiro som grunn.

## Sende mange dokumenter på en gang

**Send alle** sender mange utstedte dokumenter på en gang, hvert slik kunden får
fakturaer ([slik virker det](/en/reference/invoices/#send-all)). Det krever
`invoices:issue`.

### Velg dokumenter i listen

Under **Fakturaer** krysser du av foran hvert dokument som skal sendes, eller i
overskriftsraden for å velge alle dokumentene på siden. Valget blir stående mens du blar og
filtrerer. En linje over listen sier *N valgt*, med **Send alle** og **Fjern valget**. Et
utkast kan velges, men det sendes ikke: linjen sier *1 utkast sendes ikke: det står som
hoppet over.* Høyst 500 dokumenter går i én Send alle.

Klikk **Send alle**. Dialogen spør *Sende N dokumenter?* og forklarer: *Hvert går med
kanalen kunden har valgt, ellers med eFaktura, EHF, e-post eller utskrift slik Vantigo
velger. Et dokument som alt er levert, hoppes over.* Klikk **Send N dokumenter**, og siden
for utsendelsen åpnes.

### Send en hel fakturakjøring

Når en [fakturakjøring](#kjør-fakturering-for-alle-kunder) er **Ferdig** eller
**Avbrutt** og har utstedte fakturaer, har siden **Send alle** øverst. Den sender hvert
dokument kjøringen laget. Under kundene viser kortet **Utsending** kjøringens utsendelser,
hver en lenke til sin side.

### Slik sendes hvert dokument

Vantigo velger måten for hvert dokument når det sendes, ikke når du klikker:

1. **Kundens valgte måte først.** En kunde der faktureringsprofilen sier EHF, eFaktura,
   e-post eller papir, får akkurat det. Avviser den måten — ingen Peppol-adresse, ikke
   funnet for eFaktura, ingen faktura-e-post — **feiler** dokumentet med grunnen, og
   ingenting annet prøves. Å sende det på en annen måte er ditt valg, fra dokumentet.
2. **En person uten valg** får eFaktura hvis personen finnes for det, ellers e-post når
   personen har en faktura-e-post, ellers blir dokumentet stående til **utskrift**.
3. **En virksomhet uten valg** får EHF hvis Peppol-adressen tar imot dokumentet, ellers
   e-post.
4. **En kreditnota** går aldri som eFaktura; den tar neste måte.
5. **Fra 1. januar 2027 sendes aldri e-post til en norsk virksomhet** — enhver kjøper med
   organisasjonsnummer på dokumentet, uansett hva kunden er registrert som: en PDF på
   e-post er ikke lenger en lovlig faktura til den. Uten EHF blir dokumentet **Hoppet over** med
   *En norsk virksomhet kan ikke motta EHF, og fra 2027 er en PDF på e-post ikke en lovlig
   faktura til den.* Send det fra dokumentet når virksomheten kan motta EHF.

eFaktura velges aldri så lenge installasjonen ikke kan sende det.

Et dokument som allerede er levert — sendt på e-post, som EHF eller eFaktura, registrert
som overlevert eller postlagt, eller lagt til utskrift eller postlagt av en tidligere Send
alle — blir **Hoppet over** med *Allerede levert*, og det samme gjør et dokument en annen
Send alle sender akkurat nå. Et dokument en tidligere Send alle kan ha sendt på e-post —
**Usikker**, eller **Feilet** fordi e-postserveren ikke bekreftet den — hoppes også over, med
*En tidligere Send alle kan ha sendt det på e-post*. Å kjøre Send alle på nytt, på en
fakturakjøring eller et utvalg, sender derfor aldri et dokument to ganger. For å sende det
på en annen måte bruker du dokumentets egne **Send**-knapper.

Er den som klikket **Send alle**, ikke lenger aktiv, eller har ikke lenger `invoices:issue`,
når et dokument står for tur, blir det **Hoppet over** med *Den som ba om det, er ikke lenger
aktiv eller kan ikke lenger sende dokumenter.* Høyst 500 dokumenter sendes på 10 minutter
av én person eller én integrasjon.

### Følg en utsendelse

Siden teller dokumentene etter utfall, viser en framdriftslinje mens de går, og
oppdaterer seg selv. Hver rad viser dokumentet, kunden, måten det gikk og utfallet:

- **Sendt** — sendt på e-post;
- **Overlevert** — lagt i kø som EHF eller eFaktura; dokumentets eget kort følger det
  videre;
- **Venter på utskrift** — står igjen for at du skal skrive ut og poste det;
- **Postlagt** — skrevet ut og merket som postlagt;
- **Hoppet over** eller **Feilet** — med grunnen i ord;
- **Usikker** — se under.

En måte som er nede et øyeblikk — Peppol-nettverket eller eFaktura-leverandøren svarer
ikke, dokumentlageret er utilgjengelig — prøves igjen noen ganger av seg selv før
dokumentet feiler.

**Usikker** betyr at serveren stoppet mens den sendte dokumentet på e-post, eller at
e-postserveren tok imot e-posten uten at leveringen kunne registreres. E-posten kan ha gått
eller ikke. Vantigo sender den aldri på nytt
av seg selv. Sjekk med kunden, og send det fra dokumentet hvis det ikke kom fram. En
utsendelse med feilede eller usikre dokumenter står på dashbordet som *Send alle N: M
dokumenter ble ikke sendt* i sju dager.

### Skriv ut og post

Når dokumenter **venter på utskrift**, har siden **Last ned for utskrift**: én ZIP med
PDF-en til hvert dokument akkurat slik det ble utstedt, navngitt etter nummeret. Skriv ut
og post dem, klikk så **Merk som postlagt** og velg dagen de ble postlagt. Hver faktura
får da en levering av typen *postlagt* den dagen, slik **Registrer en levering** ville
registrert den, og radene sier **Postlagt**.

## Vipps og betalingslenker

Fakturaer tar imot betaling med Vipps MobilePay: en betalingslenke på en utstedt faktura
som kunden betaler fra telefonen, og betaling på stedet, der kunden skanner en QR-kode
ved disken. En leder (`invoices:manage`) setter det opp først, på to kort i
**Fakturainnstillinger**: **Vipps** og **Betalingslenker og betaling på stedet**.

### Sett opp Vipps

Vipps krever firmaets avtale med Vipps MobilePay om integrert betaling og nøklene til
**salgsenheten** fra Vipps' bedriftsportal. På kortet **Vipps** fyller du inn
**Salgsenhet (MSN)** — opptil ti sifre — **Klient-id**, **Klienthemmelighet** og
**Abonnementsnøkkel**, og klikker **Lagre Vipps**. Fyll inn alle fire første gang.
Senere kan du fylle inn bare det som endres: et nøkkelfelt du lar stå tomt, sendes
ikke, og den lagrede nøkkelen beholdes. Nøklene vises aldri igjen, heller ikke for deg;
kortet sier **Nøkler lagret** når de er det.

**Bekreft Vipps** spør Vipps om nøklene og salgsenheten godtas, og sier *Vipps godtar
nøklene og salgsenheten*, *Vipps avviste nøklene* (legg dem inn på nytt) eller *Vipps
kunne ikke nås* (prøv igjen senere). Når Vipps avviser nøklene, når som helst, husker
Fakturaer det — kortet sier **Vipps avviste nøklene** og når — og tilbyr ingen
Vipps-betaling før nye nøkler er lagret eller en bekreftelse lykkes. Betalingslenker og
betaling på stedet som sto slått på, virker da igjen av seg selv, uten å slås på eller
bekreftes på nytt.

Mens en Vipps-betaling pågår, kan du ikke bytte til en annen salgsenhet (MSN), og heller
ikke **Fjern Vipps-nøklene**: Fakturaer trenger fortsatt den salgsenheten for å fullføre
betalingen. Nye nøkler for samme salgsenhet — en ny klient-id, klienthemmelighet eller
abonnementsnøkkel — kan alltid lagres, så nøkler Vipps har avvist kan byttes når som helst.

### Betalingslenker og betaling på stedet

To brytere på kortet **Betalingslenker og betaling på stedet** bestemmer hva Vipps
brukes til. Alle med `invoices:access` kan lese dem; å endre dem krever
`invoices:manage`. Klikk **Lagre betalingsinnstillingene** etter en endring. Har noen
andre lagret dem i mellomtiden, blir ikke endringene dine lagret: kortet sier det og viser
innstillingene slik de er nå, så du kan gjøre endringen på nytt.

- **Betalingslenker** setter en lenke til en betalingsside på utstedte fakturaer. De
  krever **Adressen til salgsvilkårene** og **Adressen til personvernerklæringen** —
  begge `https`-adresser, som Vipps og betalingssiden viser kunden — lagrede
  Vipps-nøkler, og en betalingsside som kan nås fra internett, som driftsansvarlig
  setter opp (`PUBLIC_BASE_URL`); uten den nekter Fakturaer å slå på betalingslenker, og
  sier det.
- **Betaling på stedet** lar deg ta imot en Vipps-betaling fra en kunde som står foran
  deg. Det er kontantsalg: fakturaen er da en kontantfaktura og må oppfylle reglene for
  en slik. For å slå det på må du krysse av for *Jeg har lest merknaden, og betaling på
  stedet brukes bare slik den tillater*; Fakturaer registrerer hvem som krysset av og
  når — kortet sier når — og glemmer det når betaling på stedet slås av igjen.

Mens en av bryterne er på, viser kortet merknaden om kontantsalg i sin helhet, siden det
å vise en kunde en betalingslenke på stedet er det samme kontantsalget. Den lyder:

> **Betaling på stedet er kontantsalg**
>
> - Å ta imot en Vipps-betaling fra en kunde som står foran deg, er kontantsalg, selv om
>   kunden får en faktura: betaling med Vipps regnes som kontant betaling.
> - Uten kassasystem er kontantsalg bare tillatt etter bokføringsforskriften § 5-4-1
>   tredje ledd: for en virksomhet som hovedsakelig selger på kreditt til kunder den
>   identifiserer, med en kontantfaktura for hvert salg.
> - Salg i butikk eller over disk krever et produkterklært kassasystem. Slå ikke på
>   betaling på stedet for slikt salg.
> - Oppgi kjøperen sannferdig. Vantigo kontrollerer at et navn og en adresse eller et
>   organisasjonsnummer finnes, ikke at de stemmer.
> - Å vise en kunde på stedet en fakturas betalingslenke eller QR-koden til den er det
>   samme kontantsalget. Derfor viser appen dem på skjermen bare mens betaling på stedet
>   er slått på.

Begge bryterne krever lagrede Vipps-nøkler for å kunne slås på. Om hver av dem faktisk
er tilgjengelig — slått på av driftsansvarlig, nøklene ikke avvist, innstillingen på —
er det Fakturaer-appen går etter; en bryter som er på, men ikke tilgjengelig, forklares
på kortet, med `PUBLIC_BASE_URL` blant grunnene for betalingslenker.

### Betalingslenken på en faktura

Mens betalingslenker er tilgjengelige, får hver faktura du utsteder en betalingslenke,
og PDF-en skriver **Betal med Vipps** (**Pay with Vipps** på en engelsk faktura), lenken og en QR-kode av den under
betalingsopplysningene, slik at en kunde som leser fakturaen hjemme, kan betale den fra
telefonen. PDF-en lages én gang, når fakturaen utstedes, og endres aldri: en faktura
utstedt før betalingslenker ble slått på, har ingen lenke i PDF-en.

Lenken følger også fakturaen når du **sender den på e-post** — e-posten sier *Du kan
også betale med Vipps* (*You can also pay with Vipps* på en engelsk faktura) med lenken — og med hvert **purrebrev**, som legger til at
lenken betaler selve fakturaen, mens gebyrer og renter betales til kontonummeret med
KID, eller fakturanummeret når det ikke er noen KID. Når du sender en faktura som ikke
har noen lenke på e-post, lages det en først. En hurtigfaktura som overleveres på
stedet, får lenke ved utstedelse bare når betaling på stedet er slått på; ellers får den
en når du sender den på e-post.

En utstedt faktura viser kortet **Betalingslenke** mens den har en lenke eller en kan
lages, med dagen lenken ble laget. Den som har `invoices:issue`, kan **Trekk tilbake
lenken** (Fakturaer spør først) og **Lag en betalingslenke** på nytt: en tilbaketrukket
lenke betaler ikke lenger fakturaen, og e-poster og brev slutter å ta den med — en PDF
laget tidligere skriver den fortsatt. Selve lenken, QR-koden og **Kopier lenken** vises
bare for den som har `invoices:issue`, og bare mens betaling på stedet er slått på: å
vise kunden lenken der du står, er også kontantsalg. Ellers sier kortet at lenken følger
med e-posten og brevene, og hvorfor den ikke vises på skjermen.

### Hva kunden ser på betalingssiden

Lenken åpner installasjonens **betalingsside** i kundens nettleser. Den virker uten
innlogging, og på mobil like godt som på datamaskin. Steg for steg:

1. **Fakturaen.** Siden viser selgerens navn og organisasjonsnummer, fakturanummeret,
   fakturadatoen og forfallsdatoen, **Å betale** og **KID**, med en linje om at kunden
   heller kan betale i nettbanken med KID. Den viser aldri kundens eget navn eller
   adresse. Siden er på kundens språk slik fakturaen oppgir det, norsk eller engelsk,
   og kunden kan bytte mellom **Norsk** og **English** øverst.
2. **Vilkårene.** Lenker til **Salgsvilkår** og **Personvernerklæring**, og en boks å
   krysse av: *Jeg godtar selgerens salgsvilkår og personvernerklæring*. Uten krysset
   ber **Betal med Vipps** bare om det.
3. **Vipps.** **Betal med Vipps** åpner Vipps med en gang, der kunden godkjenner
   betalingen.
4. **Tilbake på betalingssiden.** Vipps sender kunden tilbake, og siden venter på at
   Vipps bekrefter: den sjekker hvert annet sekund det første minuttet, deretter hvert
   femte sekund, i opptil ti minutter, og bare mens siden er synlig; feiler en sjekk,
   venter den lenger for hver gang, opptil ett minutt, og har den spurt for ofte,
   stopper den og tilbyr **Sjekk igjen**. Så sier den at **betalingen gikk gjennom og
   fakturaen er betalt**, at den **ikke gikk gjennom**, eller at den ble **avbrutt eller
   gikk ut på tid** — med **Prøv igjen** i samme nettleser. Har Vipps ikke bekreftet
   etter ti minutter, sier siden det, og at kunden ikke skal betale igjen; **Sjekk
   igjen** spør én gang til. Åpnet i en annen nettleser enn den som startet betalingen,
   viser siden bare utfallet av betalingen.

Lenkens kode tas ut av adresselinjen så snart siden har lest den, så den ikke vises
der eller i et skjermbilde av siden; nettleserfanen tar vare på den så lenge den er
åpen.

Siden kan ikke starte en betaling når fakturaen allerede er betalt eller kreditert, når
den er overlevert til et inkassobyrå (kunden får beskjed om å kontakte byrået), når
lenken er trukket tilbake, når Vipps-betalinger ikke er tilgjengelige, når en
Vipps-betaling av fakturaen allerede er i ferd med å fullføres, eller når beløpet som
står åpent er under 1,00 eller over 650 000,00 — siden sier hvilket, med enkle ord, og
viser til betaling i nettbanken med KID. Høyst fem Vipps-betalinger av én lenke kan
pågå samtidig; den sjette betaleren blir bedt om å prøve igjen senere, og å trekke
tilbake lenken og lage en ny begynner på nytt. En lenke som ikke viser til noen faktura,
og en kunde som prøver for mange ganger på kort tid, får også beskjed om det.

Hver Vipps-betaling som er startet for en faktura, vises på kortet **Vipps-betalinger**,
enten den kom fra betalingssiden (**Betalingslenke**) eller ble tatt **På stedet**:
referansen hos Vipps, statusen — *Venter på kunden*, *Godkjent av kunden*, *Trekkes*,
*Betalt*, *Utfall ukjent*, *Kunne ikke trekkes*, *Avbrutt*, *Utløpt* og lignende —
beløpet, og det Vipps meldte: godkjent, trukket, frigitt, refundert i Vipps-portalen, og
det den holder av på fakturaen mens den fullføres. En forlatt betaling sier når og
hvorfor.

### Ta imot betaling på stedet

Når jobben er gjort og kunden vil betale der og da, klikker den som har
`invoices:issue`, **Ta betalt med Vipps nå** på fakturaen: kunden skanner en QR-kode med
Vipps-appen og godkjenner betalingen, og Vantigo registrerer den på fakturaen av seg
selv. Knappen vises bare mens betaling på stedet er tilgjengelig og noe står åpent.
Skjermbildet viser QR-koden i full størrelse og følger betalingen til den er betalt,
avbrutt eller utløpt; en QR-kode lever i ti minutter og skrives aldri ut.

En betaling ved overlevering er kontantsalg — betaling med Vipps regnes som kontanter —
selv om kunden får en faktura. En virksomhet kan bare ta imot kontantsalg uten
kassasystem ved å skrive en kontantfaktura for hvert salg, og bare hvis den hovedsakelig
selger på kreditt til kunder den kjenner: et butikk- eller disksalg krever et
produkterklært kassasystem. Derfor lar Vantigo deg bare ta imot betaling på stedet når:

- betaling på stedet er slått på, med merknaden om kontantsalg bekreftet av en leder
  ([betalingslenker og betaling på stedet](#betalingslenker-og-betaling-på-stedet));
- fakturaen er utstedt — aldri et utkast eller en kreditnota — og navngir kjøperen, med
  adresse eller organisasjonsnummer, og kunden ikke er anonymisert. Navngi kjøperen
  sannferdig: Vantigo sjekker at opplysningene finnes, ikke at de er riktige. Mangler
  de, sier skjermbildet det og tilbyr **Åpne kunden**;
- betalingen gjelder hele beløpet som står åpent, og ingen annen betaling på stedet for
  fakturaen pågår. En betalingsforespørsel Vantigo har gitt opp, sperrer for en ny til en
  leder har forlatt den ([når en Vipps-betaling trenger deg](#når-en-vipps-betaling-trenger-deg)).

Det finnes ingen måte å ta imot en betaling uten faktura, for en kunde uten navn eller
bare mot kvittering. Å vise kunden betalingslenken eller QR-koden på stedet er det samme
kontantsalget, og derfor vises lenken bare på skjermen mens betaling på stedet er slått
på. En kunde som betaler senere, hjemme, gjør et vanlig kredittsalg.

**Avbryt forespørselen** stopper en forespørsel kunden ikke har godkjent; en som er
godkjent, fullføres og registreres. Mister skjermen QR-koden — forbindelsen falt — klikker
du **Ta betalt med Vipps nå** igjen: mens kunden ikke har svart, vises den samme
QR-koden igjen (*Forespørselen som allerede er åpen, vises igjen*). En som kunden har
godkjent, følges til den er betalt, uten mulighet til å avbryte den — pengene kan være
på vei. En som fortsatt lages, eller der koden er borte, tilbys **Avbryt den og lag en
ny**; en som allerede er over, tilbys **Ta betalt med Vipps nå** på nytt. En forespørsel som ikke kan avbrytes — Vipps
har ikke bekreftet den, eller kunden har godkjent den — sies det fra om; blir den
stående, forlater den som har `invoices:manage`, den på fakturaens kort
**Vipps-betalinger**.

### Dagens Vipps-betalinger og avstemming

Området **Innbetalinger** har to faner: **Bankfiler** og **Vipps**. Fanen **Vipps**
lister **én dags Vipps-betalinger** — i dag som standard; **Forrige dag**, **Neste dag**
og feltet **Dag** flytter den — med hver betaling Vipps trakk den dagen: når den ble
registrert, fakturaen, kjøperen, beløpet, om den ble betalt **På stedet** eller via en
**Betalingslenke**, og en eventuell refusjon gjort siden, med dagens antall og summer per
måte. **Last ned CSV** gir den samme dagen som en fil til et regneark. En betaling står
på dagen Vipps trakk pengene, som i Vipps-oppgjøret, også når Vantigo registrerte den
senere. Betalingslenke-betalinger er med, siden Vantigo ikke kan vite hvor kunden var da
de betalte. En refusjon vises ved siden av betalingen og endrer ikke summene, og en
betaling som er fjernet senere, står fortsatt på listen og telles med: summene er det
Vipps trakk den dagen. Dagens
betalinger kan leses med `invoices:access`; selve området Innbetalinger vises for
`invoices:payments`.

Når en dag er over, sammenligner den som har `invoices:payments`, den med
Vipps-oppgjøret, klikker **Merk dagen som avstemt**, legger til en **Merknad** om noe
trengte en forklaring, og klikker **Merk som avstemt**. Registreringen beholder summene
slik de var da, og hvem som registrerte den og når; fanen viser den i stedet for
knappen, og den kan aldri endres eller registreres to ganger. En betaling som
registreres senere for den dagen — en Vipps trakk den dagen og som Vantigo fikk vite om
sent — vises i listen ved siden av registreringen. I dag kan ikke avstemmes før dagen er
over, og fanen sier det.

### Når en Vipps-betaling trenger deg

Vantigo fullfører Vipps-betalinger på egen hånd: den trekker det kunden godkjente, og
registrerer det som en betaling av fakturaen. Noen tilfeller trenger en person, og hvert
av dem vises i dashbordets liste **Trenger oppfølging** for dem med `invoices:payments`,
med lenke til fakturaen:

- **En betaling der utfallet av trekket er ukjent.** Vipps har ikke på en uke sagt om
  pengene ble tatt, eller pengene ble tatt og kunne ikke registreres. Slå opp betalingen
  i Vipps-portalen på referansen (vist på fakturaen). Er den trukket der, registrerer
  Vantigo den så snart Vipps svarer; er den ikke det, frigi den i portalen og la noen
  med `invoices:manage` klikke **Forlat** på fakturaens kort **Vipps-betalinger**, oppgi
  en **Begrunnelse** og krysse av for *Jeg har sjekket i Vipps-portalen at ingenting ble
  trukket*, og så **Forlat betalingen**. Vantigo leser Vipps før den slipper: penger Vipps viser som
  trukket, registreres i stedet, og en betaling Vipps fortsatt holder, avvises til den
  er frigitt. Beløpet den holdt av på fakturaen, er da ledig for en annen betaling.
- **En mislykket betaling.** Vipps avviste å trekke pengene (for eksempel for manglende
  dekning). Ingenting ble tatt, og fakturaen er åpen; kunden betaler på annen måte.
  Punktet forsvinner etter 14 dager, eller når fakturaen er betalt.
- **En strandet betaling.** Vipps er slått av på denne installasjonen, betalingen ble
  laget under en annen salgsenhet, eller Vantigo ga opp en betalingsforespørsel (på
  stedet hindrer den en ny forespørsel for fakturaen) eller å frigi det som ikke ble
  trukket. Slå Vipps på igjen, eller sjekk betalingen i portalen og la en leder forlate
  den.
- **En refusjon gjort i Vipps-portalen.** I 30 dager etter en betaling sjekker Vantigo
  den hos Vipps én gang i døgnet. Ser den en refusjon gjort i portalen, fjerner den
  ingenting: fjern Vipps-betalingen fra fakturaen, og registrer den delen bedriften
  beholdt, om noen. Punktet forsvinner når betalingen er fjernet.

## Kontrollere journalen

**Fakturajournal** i sidemenyen er beviset bokføringsforskriften krever: hvert utstedte
dokument i nummerrekkefølge, og kontrollen av at serien ikke har hull. Den krever
`invoices:access`. Intervallet **Utstedt fra** / **Utstedt til** starter som inneværende
måned; endre den ene eller begge datoene.

Øverst står kontrollen i ord: *Ingen dokumenter er utstedt i perioden, så det er
ingenting å kontrollere*, eller *Ingen hull mellom 1001 og 1042*, eller det røde
**Nummerserien har brudd** med *Manglende nummer*. Et annet rødt varsel, **Telleren og
dokumentene stemmer ikke overens**, betyr at et nummer er tatt uten dokument. Ingen av
delene skjer ved vanlig bruk — en avvist utstedelse gir nummeret tilbake, og et utstedt
dokument slettes aldri — så begge betyr at dataene er endret utenfor Vantigo
([journalen](/en/reference/invoices/#the-journal)).

Under står **Summer per mva-kode** over hele intervallet (**SAF-T-kode**, **Kategori**,
**Sats %**, **Grunnlag**, **Mva**) med *Netto · Mva · Sum*, og dokumentene én side om
gangen: **Nummer**, **Type** (en kreditnota står som *Kreditnota til 1001*),
**Fakturadato**, **Kunde**, **Sum eks. mva**, **Mva** og **Sum**. En kreditnota vises
negativt, så summene er periodens nettosalg.

## Eksportere perioden til regnskapsføreren

På journalen laster **Eksporter CSV** ned intervallet som vises, som
`invoices-<fra>-<til>.csv`. Filen har én rad per dokument og mva-sats — en kreditnotas
beløp negative — med faste engelske kolonner: Number, Kind, Issue date, Delivery, Due,
Customer number, Buyer, Buyer org no, Currency, SAF-T code, Rate, Base, VAT, Base NOK,
VAT NOK, Credits number, KID og Project — importer KID-kolonnen som tekst, ellers fjerner
regnearket de innledende nullene. Den åpnes i et regneark slik norske systemer venter: `;`
mellom cellene, desimalkomma, UTF-8 ([CSV-eksporten](/en/reference/invoices/#the-csv-export)).

Et intervall på mer enn 5000 rader avvises — *Eksporten ville hatt mer enn 5000 rader;
snevre inn perioden* — før noe skrives, aldri kuttet.

## Kortet på dashbordet

**Hjem** viser et **Fakturaer**-kort til alle med `invoices:access`. Tallet er
**Utestående**: utestående beløp, akkurat nå, for hver faktura som er åpen, delvis
betalt eller forfalt. Under det vises *N forfalte (beløp)* bare mens noe er forfalt, og
prosenten *fakturert mot forrige periode* sammenligner det som er fakturert i
dashbordets valgte periode (7, 30 eller 90 dager, 12 måneder eller tilpasset) med
perioden av samme lengde før ([statistikken](/en/reference/invoices/#stats)). Kortet
har ingen graf; et klikk på det åpner listen.

Dashbordets liste **Trenger oppfølging** viser også det som venter i Fakturaer, og hvert
punkt leder til siden der det tas hånd om: *En faktura til … har forfalt* (de 20 som har
vært forfalt lengst) og *… skal ha penger tilbake på en faktura* — purrekrav som ble
betalt og så ettergitt; det en kreditnota krediterer utover det som stod åpent, er
[kundens kreditt](#kundens-kreditt) i stedet — for alle med `invoices:access`; med `invoices:payments` også banklinjene som venter i avvikskøen, per
fil; en purring som ikke kunne sendes; purringene som venter på en sats eller på
gjennomgangen av inkassoregelverket, som leder til **Forfalt**; og en utskriftsbunke som
ikke er bekreftet postlagt to dager etter postleggingsdagen, med antallet utskrevne brev
som fortsatt ligger i den, som leder til **Papirbrev**; og Vipps-betalingene som trenger
en person, hver med lenke til fakturaen — *En Vipps-betaling fra … må sjekkes: det er
ukjent om pengene ble trukket*, *… kunne ikke trekkes*, *… står fast og trenger en
person* og *… ble refundert i Vipps-portalen*
([Når en Vipps-betaling trenger deg](#når-en-vipps-betaling-trenger-deg)); og med
`invoices:manage` bankintegrasjonens kontoer som trenger en ansvarlig, hver med lenke til
**Administrer arbeidsområde** › **Integrasjoner** › **Bank** — *Banken avviste
API-nøkkelen: kontoen som slutter på …, leses ikke*, *Bankintegrasjonen klarer ikke å lese
kontoen som slutter på …* og *Bankintegrasjonen avviste en bunke for kontoen som slutter
på …* ([Innbetalinger hentet fra banken](#innbetalinger-hentet-fra-banken)). Fra 1. januar
2028 kommer også *Fakturaen til … ble utstedt for over 7 dager siden og er ikke sendt*,
for alle med `invoices:access`: en faktura til en bokføringspliktig kjøper skal sendes til
den (bokføringsforskriften § 5-2-1), og Vantigo viser en som er utstedt den dagen eller
senere uten e-post, uten EHF og uten registrert levering en uke etter. Send den, eller
registrer hvordan den ble levert, så forsvinner den. En
faktura som en pågående Vipps-betaling dekker helt, vises ikke som forfalt
([oppmerksomhet](/en/reference/invoices/#stats)).

## En kundes fakturaer

En kundes side i Kunder-appen har en **Fakturaer**-fane (vises når Fakturaer-modulen er
på og du har `invoices:access`): den samme listen, filtrert til den kunden, med hvert
dokuments tilstand og utestående beløp. Knappen **Ny faktura** der lager utkastet for
den kunden — *levert i dag til du endrer det* — og åpner redigeringen; den tilbys med
`invoices:create` og `customers:view`, og bare på en aktiv kunde, aldri en arkivert,
sperret, sammenslått eller anonymisert. Over listen viser kortet **Ufakturert arbeid**
kundens arbeid som ikke er fakturert ennå, til den som også har `invoices:create`
([Fakturere arbeid](#fakturere-arbeid)). Under listen viser kortet **Kundekreditt**
kundens kreditt og bevegelsene, for en kunde som noen gang har hatt kreditt, med
**Registrer tilbakebetaling** for `invoices:payments` ([Kundens kreditt](#kundens-kreditt)),
og kortet **Purreregel** sier om kunden purres og avkreves gebyrer, endret med
`invoices:payments` ([En kundes purreregel](#en-kundes-purreregel)).

## Oppbevaring og anonymiserte kunder

Ingenting utstedt slettes noensinne: et utstedt dokument, betalingene, sendingsloggen og
EHF-sendingene er bokføringsmateriale som oppbevares fem år etter regnskapsårets slutt,
og PDF-ene og EHF-filene ligger i installasjonens dokumentlager, der sikkerhetskopiene
er en del av oppbevaringen
([oppbevaring](/en/reference/invoices/#retention-and-personal-data)). Slås to kunder
sammen, følger dokumentene den gjenværende kunden, men beholder kjøperen som står på
dem. Anonymiseres en person i Kunder, slettes utkastene deres, mottakeren på hver
sending blankes — kolonnen **Til** viser da *(anonymisert)* — merknadene på betalingene
deres tømmes, og en EHF som fortsatt venter i køen, og som Vantigo aldri har prøvd å
overlevere til aksesspunktet, avbrytes; de utstedte dokumentene, med kjøperen de
navngir og timelistene sine, blir stående. Purrebrev som fortsatt er underveis — i kø,
venter på utskrift eller feilet — trekkes tilbake, og adressen på hvert brev blankes,
også på et sendt brev; et brev som allerede er skrevet ut, lar Vantigo stå, slik at du
kan ta det ut av posten og trekke det tilbake for hånd — det står fortsatt som utskrevet
på fakturaens kort **Purringer**, og administratorens serverlogg navngir det.
Merknadene på betalinger av purrekrav, ettergitte purrekrav, registrerte leveringer, vent
og overleveringer tømmes, og det samme gjør merknadene på banklinjene kundens betalinger
kom fra; en linje som behandles i avvikskøen etterpå, får heller ingen merknad. Brevene, banklinjene og betalerens opplysninger blir
stående, som bankens og kravets dokumentasjon. Hver aktive betalingslenke deres trekkes
tilbake, så en lenke på en PDF eller et brev betaler ikke lenger — betalingssiden sier at
lenken ikke lenger gjelder — og ingen ny lages. Vipps-betalingene deres beholdes, og en
betaling som allerede er i gang, får fullføre: penger Vipps trekker for den, registreres
fortsatt på fakturaen. Ingen dokumenter sendes til en anonymisert kunde igjen, men en
kreditnota kan fortsatt utstedes, med kjøperen originalen navnga.

## Rettigheter

Ingen innebygd rolle har disse; en eier har alt
([rettigheter](/en/reference/invoices/#permissions)).

| Du vil | Du trenger |
| --- | --- |
| Åpne appen, lese hvert dokument, laste ned PDF-er og EHF-filer, se betalinger, sendinger og EHF-tilstander, lese journalen, eksportere CSV-filen, se kortet på dashbordet, lese forfallslisten, se en fakturas purringer, purrekrav, leveringer, vent og overlevering og laste ned PDF-en til et brev, lese en kundes purreregel, inkassosatsene og purreinnstillingene, se dashbordets varsler om forfalte fakturaer og penger som skal tilbake, se en fakturas betalingslenke og Vipps-betalinger, liste dagens Vipps-betalinger og laste dem ned som CSV | `invoices:access` |
| Lage, redigere, forhåndsvise og slette utkast | `invoices:create`, og `customers:view` for å velge kjøperen |
| Se det ufakturerte arbeidet — timene, personene og satsene — på en kundes fane Fakturaer eller et prosjekts fane Fakturagrunnlag, lage et utkast av det eller legge det til i et, oppdatere arbeidet på et utkast, slå timelisten av eller på, trekke fra tidligere fakturaer; se en kundes forbruk som skal faktureres, og lage et utkast av det eller legge det til i et; fakturere ordre med **Fra ordre**; lage, følge og avbryte fakturakjøringer | `invoices:create` (og `invoices:issue` for en kjøring som utsteder fakturaene) |
| Utstede et utkast — som merker arbeidet på det som fakturert i Timer, Utlegg og Prosjekter, forbruket i Energi og ordrelinjene i Ordre, uten å spørre etter rettighetene der — lage en kreditnota, sende et dokument på e-post eller som EHF, se hvor hver sending gikk, avbryte eller avklare en EHF-sending, registrere en levering manuelt eller fjerne en, lage eller trekke tilbake en betalingslenke og se adressen og QR-koden mens betaling på stedet tilbys, ta imot en Vipps-betaling på stedet | `invoices:issue` |
| Registrere en betaling eller fjerne en med begrunnelse; holde resten av en betaling eller en banklinje som kundens kreditt, bruke kreditt på en faktura, registrere og fjerne en tilbakebetaling av den; importere bankfiler, **Hent nå** fra bankintegrasjonen, og bruke **Innbetalinger** og avvikskøen der; sette en kundes purreregel; forhåndsvise og gjøre purrekjøringer, skrive ut papirbrev, bekrefte en bunke postlagt eller skrive den ut på nytt; trekke tilbake et brev eller sende et som feilet på nytt; registrere en betaling av purrekrav, fjerne en, ettergi et purrekrav; sette en faktura på vent og fjerne den fra vent, registrere en overlevering til inkasso og trekke den tilbake, eksportere inkassofilen; registrere en dags Vipps-betalinger som avstemt; se dashbordets varsler om banklinjer, brev, utskriftsbunker og Vipps-betalinger | `invoices:payments` |
| Lage en hurtigfaktura — laget og utstedt i ett steg, registrert som overlevert — og ta betalt for den med Vipps på stedet | `invoices:create` og `invoices:issue` |
| Redigere selgeropplysningene, nummerserien, Peppol-ID-en, aksesspunktet, KID-avtalen, mva-kodene, kortene **Arbeid til fakturering** og **Forbruk til fakturering**, inkassosatsene og purreinnstillingene, gjennomgangen av regelverket blant dem; endre en bankkontos filformat under **Innbetalinger**, som også krever `invoices:payments` for å åpnes; sette opp Vipps og betalingsinnstillingene, bekrefte kontantsalg, forlate en Vipps-betaling som står fast; koble til banken, slå kontoene av og på og koble den fra, under **Administrer arbeidsområde** › **Integrasjoner** › **Bank** | `invoices:manage` |

Innbetalinger og purring har ingen egen rettighet. Purringer, avvikskøen, vent og
overlevering til inkasso krever `invoices:payments`, ikke `invoices:issue`: en purring er
ikke et salgsdokument, men kredittstyring — det selskapet sier at det har til gode. Å
registrere en levering manuelt hører til å overlevere salget, og er derfor
`invoices:issue` — det samme er en betalingslenke og en betaling tatt imot på stedet, som
overleverer salget og ikke registrerer penger for hånd: Vantigo registrerer det Vipps
trakk.

## Vis meg hvordan

[Assistent](/nb/user/assistant/#vis-meg-hvordan) kan vise deg hvordan du lager og utsteder en faktura. Spør «hvordan oppretter jeg en faktura?» og trykk **Vis meg**: omvisningen peker på **Ny faktura**, kunden, **Lag utkastet**, og så, på utkastet, **Legg til en linje**, **Lagre** og **Utsted**.
