# Satellietservers (vestigingen)

Een satellietserver (voorheen distributieserver) doet twee dingen voor een
vestiging:

1. **Cache.** Elk goedgekeurd
installatiebestand, elk driver- of firmwarebestand en elke agent-update gaat
**één keer** over de (trage) verbinding met de beheerserver; de agents op die
vestiging halen het daarna via het lokale netwerk bij de satellietserver.
2. **Aanspreekpunt.** De agents op zijn locatie maken verbinding met de
   satellietserver in plaats van met de beheerserver. Hij houdt één uitgaande
   tunnel naar de beheerserver open en stuurt hun verkeer daardoor door (de
   agentverbinding, overname- en terminalsessies, inventaris, downloads die
   hij niet cachet). De beheerserver maakt zelf nooit verbinding met de
   vestiging. Zie [Locaties en doorsturen](#locaties-en-doorsturen).

```
beheerserver ◀══ één tunnel ══ satellietserver (vestiging) ◀──LAN── agents
             ──één keer per bestand──▶
```

Verderop staat nog "distributieserver" waar de cache bedoeld is; het is
dezelfde machine en hetzelfde pakket (`fleetwarden-distribution`).

- De distributieserver **maakt zelf verbinding** met de beheerserver, op
  hetzelfde adres als de agents (via je reverse proxy of een secure gateway).
  Vanaf internet hoeft niets hem te bereiken.
- Hij bewaart alle geüploade installatiebestanden, de drivers en firmware in
  de repository en de agentpakketten. Bestanden die niet meer worden
  aangeboden, verwijdert hij.
- **Wie wat krijgt, bepaalt nog steeds de beheerserver.** Bij elke download
  stuurt de distributieserver het ondertekende verzoek van de agent door naar
  de beheerserver en levert alleen het bestand dat die noemt; een agent zonder
  openstaande taak voor een bestand krijgt niets, precies zoals zonder
  distributieserver.
- **Agents controleren elk bestand.** Ze vergelijken de grootte en SHA-256 die
  de beheerserver gaf en pinnen het certificaat van de distributieserver (de
  beheerserver geeft de vingerafdruk door), dus een distributieserver kan niets
  anders uitleveren.
- **Agents vallen terug** op de beheerserver als de distributieserver offline
  is, weigert of het bestand nog niet heeft. Een bestand waar een agent om
  vroeg, haalt hij als eerste op.

Windows Update-bestanden worden ook verspreid als de bron voor Windows Update
de **Servercache** is (zie [patchbeheer](patching.nl.md#servercache)); de
voortgang per distributieserver staat onder Updates > Servercache.

Wat niet wordt gecachet: Windows Update-inhoud als apparaten die rechtstreeks
bij Microsoft halen, apt-pakketten voor Linux en winget-installatiebestanden, die van
de downloadsites van de leveranciers komen. Alleen bestanden die op de
beheerserver staan, worden verspreid.

## Vereisten

- Een Debian 13-machine (amd64 of arm64) op de vestiging: een kleine VM met 1
  CPU, 1 GB RAM en genoeg schijfruimte voor je installatiebestanden en drivers.
  De pagina toont de totale grootte van wat wordt verspreid.
- De machine bereikt de beheerserver op het adres van de agents.
- De agents op de vestiging bereiken de machine op TCP **8445** (HTTPS).
- Voor het doorsturen: de tunnel is een WebSocket naar
  `/agent/v1/dist/tunnel` op het adres van de agents. Hij gaat door reverse
  proxy's en secure gateways zoals de agentverbinding; de handtekening staat
  ook in de querystring, omdat sommige proxy's (Zoraxy) eigen headers bij een
  WebSocket-upgrade weglaten.

## Inrichten

1. Maak eerst de **locatie** aan (zie hieronder). Open dan **Administratie >
   Satellietservers** en kies **Toevoegen**. Geef een naam, kies de
   **locatie** en laat **Aanspreekpunt voor agents op deze locatie**
   (doorsturen) aan. Voor de downloadcache kun je meer agents toevoegen:
   - **Netwerken**: CIDR's zoals `10.20.0.0/16`, of losse adressen. Een agent
     past als een van zijn lokale adressen erin valt, of het publieke adres dat
     de beheerserver ziet; een vestiging achter NAT stel je dus in met haar
     publieke IP (`203.0.113.7`).
   - **Apparaatgroepen**: apparaten in deze groepen gebruiken de server, waar
     ze ook zijn.
   Passen er meerdere servers, dan komt die met het meest specifieke netwerk
   eerst (een agent probeert er maximaal drie).
   Satellieten van de eigen locatie van een apparaat komen altijd eerst; de
   netwerken en groepen voegen daar caches aan toe (ze maken de server nooit
   een aanspreekpunt).
2. Stel eventueel een **downloadlimiet** in Mbit/s in, zodat het
   synchroniseren de internetverbinding van de vestiging niet volzet. De
   limiet geldt voor alle bestanden die de satelliet van de beheerserver
   downloadt, samen: het vullen van zijn cache, een bestand waar een agent om
   vraagt en dat hij nog niet heeft (één keer opgehaald, hoeveel agents er ook
   op wachten) en bestanden die hij doorstuurt zonder ze te cachen. Ander
   doorgestuurd agentverkeer (de agentverbinding, overname op afstand, kleine
   verzoeken) wordt niet begrensd.
3. Kopieer de **installatieopdracht** die verschijnt en voer hem als root uit
   op de machine. Die installeert dezelfde versie, meldt aan met het eenmalige
   token (24 uur geldig) en start de dienst. Kwijt? Kies **Nieuwe
   installatieopdracht**.
4. De server wordt **Online** en begint te downloaden. Het adres voor agents
   wordt ingevuld met het adres dat hij doorgeeft (`https://<ip>:8445`); pas
   het aan voor een DNS-naam.

```
curl -fsSL https://github.com/rhisijmuiden/fleetwarden/releases/download/v1.1.0/install-distribution.sh \
  | sudo bash -s -- --server https://fleet.example.com --token fwd_… --version 1.1.0
```

Opties van de installer: `--listen ADRES` (standaard `:8445`),
`--content-dir MAP` om de bestanden op een andere schijf te zetten,
`--min-free-gb N` (standaard 2: hij stopt met downloaden voordat de schijf vol
is), `--deb BESTAND` voor een lokaal pakket.

## Locaties en doorsturen

Een **locatie** is een fysieke plek met eigen lokale subnetten, bijvoorbeeld
"Hoofdkantoor" `10.0.0.0/16` en "Vestiging Amsterdam" `10.1.0.0/16`. Beheer
ze onder **Administratie > Locaties**. Eén locatie mag de **serverlocatie**
zijn: het netwerk waar de beheerserver zelf staat.

- **Indeling.** Een apparaat hoort bij de locatie waarvan een subnet een van
  zijn lokale adressen bevat; het meest specifieke subnet over alle locaties
  wint (overlappende subnetten mogen, exact hetzelfde subnet op twee locaties
  niet). Alleen als geen lokaal adres past, telt het publieke adres dat de
  server ziet. Geen match: "Onbekende locatie", en het apparaat werkt zoals
  voorheen (direct, gateways, distributieservers per groep). De locatie wordt
  bij elke heartbeat bijgewerkt, en voor alle apparaten als je een locatie
  wijzigt; het bewerkvenster toont direct hoeveel apparaten een wijziging
  verplaatst.
- **Aanspreekpunt.** Elke agent krijgt dezelfde adreslijst: de standaard
  adressen (externe URL, dan de secure gateways) en per locatie de online
  satellietservers die doorsturen (laatst geziene eerst, maximaal drie), met
  hun gepinde certificaten. De serverlocatie krijgt geen satellieten: agents
  daar gaan direct.
- **Vertrouwen.** De agent accepteert het (meestal zelfondertekende)
  certificaat van een satelliet alleen als de SHA-256 overeenkomt met de pin
  van de beheerserver. De agentsessie bewijst nog steeds de sleutel van de
  beheerserver die bij aanmelding is vastgelegd, dus een satelliet stuurt
  alleen door en kan zich nooit voordoen als de server.
- **Terugvallen.** Is een satelliet onbereikbaar, of zijn tunnel (hij
  antwoordt 503 `server_unavailable`), dan probeert de agent het volgende
  adres: de andere satellieten, de externe URL, de gateways, het ingestelde
  adres. Er is geen strikte modus. Werkt de satelliet weer, dan gaat de agent
  terug.
- **Laptops die reizen.** De agent kiest zelf het dichtstbijzijnde adres,
  zonder op de server te wachten: voor elke verbinding kijkt hij naar zijn
  huidige lokale adressen en probeert eerst de satellieten van de locatie
  waar hij is. Elke minuut controleert hij of er een dichterbij adres is (hij
  is naar een ander kantoor gegaan, of een satelliet is terug); antwoordt dat
  adres, dan sluit hij de sessie en maakt daar opnieuw verbinding. Hij
  verhuist hoogstens eens per twee minuten en verlaat nooit een werkende
  sessie voor een adres dat niet antwoordt.
- **Wie zit waar.** De apparatenlijst en de apparaatpagina tonen per
  apparaat de **Locatie** en **Beheerd via** (hoofdserver, satelliet of
  gateway).

Oudere agents negeren de locatieroutes en blijven de standaard adressen
gebruiken.

## Dagelijks gebruik

De pagina toont per server: opgeslagen en nog te downloaden bestanden, wat hij
nu downloadt, schijfruimte, hoeveel agents hem gebruiken, hoeveel bestanden hij
leverde, verzoeken voor bestanden die hij nog niet had en verzoeken die de
beheerserver weigerde, de laatste melding (elke minuut), en de tunnel:
verbonden sinds, agents die erdoor verbonden zijn, open sockets en
doorgestuurde verzoeken.

- **Uitschakelen** stuurt de agents terug naar de beheerserver; de bestanden
  blijven staan. **Doorsturen** uitzetten sluit de tunnel; de agents vallen
  terug op de standaard adressen en de server blijft een downloadcache.
- **Bijwerken naar …** verschijnt als de server een andere versie draait dan de
  beheerserver; hij installeert dezelfde release van GitHub, controleert
  `SHA256SUMS` en zet de oude versie terug als de nieuwe niet start (zoals bij
  de gateway). Je kunt ook de installer opnieuw uitvoeren.
- **Verwijderen** vergeet de server. Haal hem van de machine met
  `apt purge fleetwarden-distribution`.

Op de machine:

| | |
|---|---|
| Configuratie | `/etc/fleetwarden-distribution/distribution.env` |
| Bestanden | `/var/lib/fleetwarden-distribution/content/<sha256>` |
| Logboek | `journalctl -u fleetwarden-distribution` |
| Aanmelding | `sudo fleetwarden-distribution status` |
| Opnieuw aanmelden | `sudo fleetwarden-distribution enroll --server URL --token TOKEN` |

Instellingen in `distribution.env`: `FW_DIST_SERVER`, `FW_DIST_LISTEN`,
`FW_DIST_CONTENT_DIR`, `FW_DIST_MIN_FREE_GB`, `FW_DIST_TLS_CERT` en
`FW_DIST_TLS_KEY` (je eigen certificaat; agents pinnen ook dat),
`FW_DIST_CA_FILE` (een interne CA voor het certificaat van de beheerserver).

## Beveiliging

- De distributieserver heeft een eigen Ed25519-sleutel; elk verzoek aan de
  beheerserver is daarmee ondertekend. Het eenmalige token werkt maar één keer.
- Hij bewaart geen inventaris, wachtwoorden of tokens: alleen de bestanden en
  zijn sleutel.
- De dienst draait als eigen gebruiker met systemd-sandboxing en kan alleen in
  zijn eigen datamap schrijven.
- Een gestolen distributieserver kan de verspreide installatiebestanden lezen
  (net als elke agent met een taak), maar geen bestanden krijgen die de
  beheerserver niet uitgeeft, en niet veranderen wat agents installeren.
- De tunnel draagt alleen agentpaden (`/agent/…`), nooit de eigen verzoeken
  van de distributieserver of de webinterface. Agentberichten zijn van begin
  tot eind ondertekend met de sleutels van de aanmelding, dus een satelliet
  die doorstuurt, kan ze niet vervalsen of wijzigen.
- Een satelliet beëindigt TLS en zou dus op zichzelf kunnen lezen wat er
  langskomt. Agents en servers van deze versie **versleutelen de
  agentsessie daarom ook van begin tot eind**: de (ondertekende) uitdaging
  van de server biedt een tijdelijke X25519-sleutel aan, de agent antwoordt
  met de zijne in zijn ondertekende aanmelding, en beide leiden per richting
  een AES-256-GCM-sleutel af (HKDF-SHA256). Elk bericht na de aanmelding is
  versleuteld; een gewijzigd, herhaald of verwisseld bericht beëindigt de
  sessie. Bestandsoverdrachten van het bestandsbeheer (van en naar het
  apparaat) worden versleuteld met een willekeurige sleutel die de server
  over dat kanaal stuurt. De apparaatpagina toont **Versleuteld kanaal** bij
  een apparaat dat online is.
- Wat een satelliet die doorstuurt **nog wel ziet**: welk apparaat verbinding
  maakt (het aanmeldbericht), wanneer, hoe vaak en hoe groot de berichten en
  bestandsoverdrachten zijn, de betrokken adressen, en de bestanden die hij
  zelf verspreidt (installatiebestanden, drivers, updates; die worden op hash
  gecontroleerd en zijn niet geheim). Wat hij in een versleutelde sessie
  **niet ziet**: inventaris, beveiligingsrapporten (BitLocker-herstelsleutels),
  BIOS-wachtwoorden, scripts en hun uitvoer, configuraties, chat en de inhoud
  van bestanden.
- Oudere agents (of een oudere server) blijven onversleuteld werken: de
  sessie wordt alleen versleuteld als beide kanten het ondersteunen. Werk de
  agents bij om het overal te krijgen; tot dan kan een satelliet de berichten
  van die agents lezen. Een agent die versleuteling ondersteunt maar het
  aanbod niet krijgt (een tussenstation heeft het weggehaald), wordt
  geweigerd in plaats van onversleuteld verder te gaan.
- Een satelliet mag alleen clientadressen binnen zijn eigen locatiesubnetten
  en extra netwerken doorgeven; elk ander doorgegeven adres wordt vervangen
  door dat van de satelliet zelf. Mislukte pogingen via een satelliet tellen
  per satelliet, dus een satelliet die zich misdraagt, kan alleen zijn eigen
  clients buitensluiten.
- Een satellietadres mag niet de host en poort van de publieke URL van de
  server of van een gateway gebruiken (agents pinnen satellietcertificaten op
  host en poort); agents negeren zo'n pin ook.
