# Apparaatgroepen en de lijst met endpoints

*English: [groups.md](groups.md)*

Elk apparaat zit in precies één **vaste groep**. Die groep bepaalt wie het
apparaat mag zien (rolbereik), de updatering, het agentkanaal, het
onderhoudsvenster, de toestemming voor overname en de scanintervallen, en
nieuwe apparaten melden zich erin aan. Daarnaast is een apparaat lid van elke
**dynamische groep** waarvan het aan de regels voldoet. Alles wat zich op
apparaatgroepen richt (configuraties en profielen, endpointbeleid,
browserprofielen, software-uitrol en -sets, selfservice, meldingen, rapporten
en de andere modules) accepteert ook dynamische groepen.

## Dynamische groepen

**Apparaten > Groepen > Nieuwe groep**, kies **Dynamisch** en voeg regels
toe. **Voorbeeld** laat vóór het opslaan zien hoeveel van jouw apparaten
voldoen, met een greep daaruit.

- Voldoen aan **alle** voorwaarden of aan **een van** de voorwaarden; 1 tot
  20 voorwaarden.
- Velden: subnet (een lokaal adres of het adres waarvandaan het apparaat
  verbindt), lokaal IP, extern IP, platform (windows, linux, macos), soort
  (workstation, server, hypervisor), OS-naam, OS-versie, OS-build, hostnaam,
  domein, lid van domein (true/false), OU, fabrikant, model, aangemelde
  gebruiker en agentversie.
- Operatoren:
  - *in* / *niet in* voor subnet, lokaal IP en extern IP: een of meer CIDR's
    of adressen, gescheiden door komma's (IPv4 en IPv6), bijvoorbeeld
    `10.1.2.0/24, 192.168.10.5`.
  - *is gelijk aan*, *is niet gelijk aan*, *bevat*, *bevat niet*, *begint
    met*, *eindigt op* (hoofdletters maken niet uit) en *regex* (RE2, ten
    hoogste 200 tekens).
  - *versie ≥, ≤, >, <, =* vergelijken versies deel voor deel als getallen:
    `10.0.22631` is nieuwer dan `10.0.19045` en build `22631.4460` nieuwer
    dan `22631.982`. Een apparaat zonder die waarde voldoet nooit.

Voorbeelden: "alle Windows 11-werkplekken" (platform is windows, soort is
workstation, OS-build versie ≥ 22000); "vestiging Utrecht" (subnet in
`10.20.0.0/16`); "oude agents" (agentversie < 1.4).

Lidmaatschappen volgen de apparaten: ze worden opnieuw bepaald na elke
inventarisatie, als de adressen van een apparaat veranderen, na aanmelden en
na verplaatsen, voor alle apparaten een paar seconden nadat een dynamische
groep is opgeslagen of verwijderd, en elke 15 minuten als vangnet. Apparaten
die een groep in- of uitgaan krijgen direct hun configuraties; de wijzigingen
komen in het auditlog (`group.membership`).

Regels voor dynamische groepen:

- Apparaten kunnen niet naar een dynamische groep worden verplaatst en
  aanmeldtokens kunnen er niet naar wijzen: de vaste groep blijft altijd de
  thuisgroep van een apparaat.
- Een vaste groep kan alleen dynamisch worden als er geen apparaten in zitten
  en geen aanmeldtokens die nog bruikbaar zijn.
- Updatering, kanaal, venster, toestemming en scanintervallen horen bij de
  vaste groep; een dynamische groep negeert ze. Een dynamische groep mag wel
  een **patchbeleid** hebben: voldoet een apparaat aan meerdere dynamische
  groepen met een patchbeleid, dan wint die met de laagste
  **regelprioriteit** (daarna de oudste groep). Zonder geldt het patchbeleid
  van de vaste groep.
- Een dynamische groep verwijderen haalt hem uit elk beleid, profiel en elke
  uitrol die erop gericht is. De apparaten blijven waar ze zijn.
- Het rolbereik werkt alleen op vaste groepen: een bereik kan alleen vaste
  groepen bevatten, dus gebruikers met een bereik kunnen geen dynamische
  groepen als doel kiezen.
- De meeste regelvelden (hostnaam, OS, build, lokale IP's, OU, model,
  gebruiker) meldt de agent zelf. Een gehackt apparaat kan die vervalsen en zo
  in een dynamische groep komen. Gebruik voor groepen met gevoelige
  configuraties of scripts het **externe IP** (dat ziet de server zelf) of een
  vaste groep.

## Filters in de lijst met endpoints

De lijst filtert op groep (vast of dynamisch lid), platform, status,
geïnstalleerde software, soort, OS-naam, OS-build en OS-versie (begint met),
subnet (CIDR, lokaal of extern adres), lid van domein, fabrikant en model, en
sorteert op elke kolom (status zet online apparaten eerst, IP sorteert als
adres). De filtermenu's bieden de waarden die voorkomen, met aantallen, ook
de /24-netwerken van de lokale IPv4-adressen.

**CSV exporteren** downloadt de gefilterde lijst (of de geselecteerde
apparaten). Cellen die met `=`, `+`, `-` of `@` beginnen krijgen een `'`
ervoor, zodat spreadsheets ze niet als formule uitvoeren.

## Bulkacties

Selecteer apparaten (tot 5.000) en kies:

- **Inventaris vernieuwen** (online apparaten).
- **Zoeken naar updates** (patchbeheer aan).
- **Configuraties toepassen** (module configuraties aan).
- **Naar groep verplaatsen**: een vaste groep.
- **Beleid toewijzen**: voeg een endpointbeleid, configuratieprofiel,
  browserprofiel of softwareset toe aan de vaste groepen van de geselecteerde
  apparaten, of aan een groep die je kiest (vast of dynamisch). Beleid richt
  zich altijd op groepen, dus het venster laat eerst zien hoeveel apparaten
  het krijgen, ook apparaten die je niet had geselecteerd. Je hebt het
  recht van die module nodig.
- **Herstarten / afsluiten / wekken** gaan zoals altijd via energiebeheer.

Alleen apparaten binnen jouw bereik worden aangeraakt; de uitkomst toont
hoeveel er zijn uitgevoerd, overgeslagen en offline waren.

## API

- `GET /api/v1/groups` geeft `dynamic`, `rules` en `rulePriority`;
  `POST`/`PUT /api/v1/groups` accepteren `rules` (`{"match":"all","conditions":[{"field":"subnet","op":"in","value":"10.1.2.0/24"}]}`)
  en `rulePriority`. Ongeldige regels: 400 `invalid_rules` met een `detail`.
- `POST /api/v1/groups/rules/preview` `{rules}` → `{count, sample}`.
- `GET /api/v1/devices` filters: `group, platform, status, software, search,
  kind, osName, osBuild, osVersion, subnet, domainJoined, manufacturer, model`;
  `sort` en `dir`; `limit` (hoogstens 1.000) en `offset`.
- `GET /api/v1/devices/facets`, `GET /api/v1/devices/export.csv` (dezelfde
  filters plus `ids`; `POST` met `{ids, filters}` voor een grote selectie),
  `POST /api/v1/devices/bulk`,
  `POST /api/v1/devices/assign-policy` (`dryRun: true` telt alleen).
