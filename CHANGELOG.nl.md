# Wijzigingen

Alle belangrijke wijzigingen in FleetWarden. Engelse versie: [CHANGELOG.md](CHANGELOG.md).
Versienummers volgen [semantic versioning](https://semver.org/lang/nl/);
testversies verschijnen vóór een release als `X.Y.Z-test.N`.

## Nog niet uitgebracht

### Toegevoegd
- Appliance-installer-ISO: Debian 13 met FleetWarden in één installer
  (BIOS en UEFI, geen internet nodig tijdens de installatie). Naast de
  Debian-vragen vraagt hij de FleetWarden-instellingen in het Engels of
  Nederlands: wachtwoord en e-mail van de beheerder, hoe de webinterface
  bereikbaar is, reverse proxy, publiek adres, updatekanaal en optioneel
  SMTP. Na de eerste start toont de console alleen de URL en de
  gebruikersnaam. CI bouwt hem en installeert hem in een virtuele machine;
  testbuilds staan onder de vaste release `appliance-test`, zie
  docs/install.nl.md.
- Appliance-updates (Administratie > Appliance): FleetWarden controleert de
  Debian-pakketten van de server waarop het draait op updates en bekende
  CVE's (uit de Debian security tracker, met CVSS en KEV), en installeert
  vanuit de webinterface alle updates of alleen security-updates, via een
  nieuwe root-hulpdienst (`fleetwarden-os-update`). Optioneel dagelijks
  automatisch security-updates, met een automatische herstart als dat nodig
  is; mislukte runs worden naar de beheerders gemaild. Zie
  docs/appliance.nl.md.
- Patchregels per beleid (patchgroep): goedgekeurde updates van gekozen
  soorten (bijvoorbeeld definities en security-updates) continu installeren,
  ook buiten het venster; kiezen wat er gebeurt met updates die een herstart
  nodig hebben (wachten op het venster, nu installeren en later herstarten,
  of direct herstarten); een wekelijkse herstart voor apparaten die daarop
  wachten; een maandelijks venster een aantal dagen na Patch Tuesday; en
  uitsluitingen (titel, KB of pakket, met jokers) die nooit automatisch
  worden goedgekeurd. Testapparaten zijn nu optioneel: een beleid wacht
  alleen op ze met "Wachten op testapparaten" aan. Updates > Automatisch
  goedkeuren toont per patchgroep wat die zelf goedkeurt.
- Automatisch goedkeuren met test-pc's (Updates > Automatisch goedkeuren):
  test-pc's (met de hand of hele groepen) installeren de automatisch
  goedgekeurde updates als eerste, zonder de wachtdagen van het beleid;
  alle andere apparaten volgen zodra genoeg test-pc's een update zonder
  fouten hebben geïnstalleerd en de wachttijd voorbij is. Een mislukte
  testinstallatie houdt de update tegen; een update die geen test-pc nodig
  heeft volgt na een terugvalperiode.
- Gemiste onderhoudsvensters inhalen: een apparaat dat uit stond tijdens
  zijn venster installeert de goedgekeurde updates zodra het weer online is
  (standaard aan, binnen 72 uur).
- Een volledige scan (inventaris, geïnstalleerde software, ontbrekende
  updates en drivers, beveiligingsstatus, BIOS) direct nadat een nieuw
  apparaat is ingeschreven, als knop op de apparaatpagina en als
  bulkopdracht in de apparatenlijst.
- Tips bovenaan elke modulepagina en de hoofdpagina's van het linkermenu, en
  een controle "Weinig updates te zien?" op het updateoverzicht.
- Locaties en satellietservers: een locatie heeft eigen subnets (één kan de
  serverlocatie zijn). Distributieservers heten nu satellietservers: naast
  het cachen van software, drivers, Windows Update- en agentbestanden zijn
  ze het aanspreekpunt voor de agents op hun locatie en sturen ze al het
  agentverkeer, ook overname op afstand, via één uitgaande tunnel naar de
  beheerserver door, met een bandbreedtelimiet op wat ze daarvandaan
  downloaden. Agents kiezen zelf de dichtstbijzijnde server op basis van hun
  adressen (laptops die verhuizen schakelen vanzelf) en wijken uit naar de
  beheerserver als een satelliet plat ligt. Apparaten tonen hun locatie en
  door welke server ze beheerd worden. Zie docs/distribution.nl.md.
- Het agentkanaal is nu end-to-end versleuteld tussen agent en beheerserver
  (X25519 + AES-256-GCM), inclusief bestandsoverdrachten, zodat een
  satelliet of reverse proxy die TLS afhandelt niets kan meelezen. Oudere
  agents werken onversleuteld door; de apparaatpagina laat zien welke.
- Dynamische apparaatgroepen: naast zijn ene vaste groep is een apparaat lid
  van elke dynamische groep waarvan het aan de regels voldoet (subnet, IP,
  platform, soort, OS-naam, -versie en -build, hostnaam, domein, OU,
  fabrikant, model, gebruiker, agentversie; versievergelijking, CIDR-lijsten
  en regex). Lidmaatschappen volgen inventarisatie en adreswijzigingen, met
  een voorbeeld vóór het opslaan. Alles wat zich op groepen richt accepteert
  dynamische groepen; een dynamische groep kan een patchbeleid met een
  regelprioriteit hebben. Zie docs/groups.nl.md.
- Lijst met endpoints: filters op soort, OS-naam, -build en -versie, subnet,
  lid van domein, fabrikant en model met aantallen per waarde, sorteren op
  elke kolom, CSV-export (veilig voor spreadsheets) en bulkacties op tot
  5.000 apparaten (inventaris vernieuwen, zoeken naar updates, configuraties
  toepassen, verplaatsen, en een beleid, profiel of softwareset toewijzen aan
  de groepen van de apparaten).
- Endpointbeheer voor pc's buiten een domein: de bouwsteen *Lokale beheerders*
  heet nu *Lokale groepen* (Administrators, Gebruikers van Extern bureaublad
  en de andere ingebouwde groepen op SID, of een eigen groep die de agent
  aanmaakt), een bouwsteen *Extern bureaublad* (aan of uit via policy, wie
  mag inloggen, firewall alleen vanaf gekozen adressen en netwerkprofielen,
  NLA, doorsturen en limiet voor inactieve sessies) en een bouwsteen
  *Microsoft Defender* (bescherming, geplande scans, uitsluitingen, en
  instellingen op slot voor lokale beheerders). Nieuw startpunt *Losse pc*.
  Zie docs/endpoint-management.nl.md.
- Windows Update-cache: apparaten zonder internet (alleen cache of altijd
  offline) installeren nu cumulatieve Windows- en .NET-updates die de offline
  catalogus vindt. Windows Update kan deze bundels niet uit de cache
  klaarzetten, dus de agent voegt de gecachte pakketten toe met DISM.
- Module Browsers: beheer Microsoft Edge en Google Chrome met elke policy uit
  de Group Policy-templates van de leveranciers (ongeveer 640 Edge- en 520
  Chrome-policies, in het Engels en Nederlands). Browserprofielen per
  apparaatgroep met snel instellen (startpagina's, favorietenbalk met een
  beheerde map, snelkoppelingen, cookies, extensies, zoekmachine,
  beveiliging), de volledige templateboom met zoeken en uitleg, per policy
  verplicht of aanbevolen, import van edge://policy- / chrome://policy-exports
  en JSON-export. Status per apparaat; agents zetten gewijzigde policies terug.
  Zie docs/browsers.nl.md.
- Wat de gebruiker ziet (patchbeleid): een voortgangsscherm tijdens updates
  (venster of volledig scherm met de huidige update, percentage, fase,
  resterende tijd en of er een herstart volgt; volledig scherm kan op slot
  bij functie-updates, updates die een herstart nodig hebben of elke taak),
  korte meldingen als FleetWarden software installeert of verwijdert, en een
  nieuwe herstartinstelling "Gebruiker kiest, herstart uiterlijk op de
  deadline": de gebruiker kiest een tijd tot een maximum (standaard 12 uur),
  krijgt 30 minuten vooraf een waarschuwing en de laatste 5 minuten een
  aftelling die in beeld blijft, en kan altijd meteen herstarten. Alles in te
  stellen per beleid. Zie docs/patching.nl.md.
- Apparaatbeheer: BIOS-instellingen per apparaatgroep (per merk), met welke
  apparaten afwijken, **Instellingen toepassen** per apparaat en optioneel
  automatisch herstel (hooguit één keer per dag per apparaat). BIOS-updates
  installeren nu ook op vergrendelde Dell- en HP-apparaten met het wachtwoord
  dat FleetWarden bewaart. Linux-apparaten worden beheerd via
  /sys/class/firmware-attributes (kerneldrivers van Dell, Lenovo en HP).
- Offline scannen met de catalogus van Microsoft (Updates > Servercache >
  Offline scannen): apparaten zonder internet, of alle apparaten als
  Microsoft niet bereikbaar is, vinden ontbrekende beveiligingsupdates met
  wsusscn2.cab, die de server actueel houdt en distributieservers kopiëren.
  Zie docs/patching.nl.md.
- Softwaresets (Software > Sets): bundel pakketten zoals "Standaard
  werkplek", koppel ze aan groepen, en apparaten die erbij komen krijgen de
  hele set op volgorde, met per set hoe compleet hij is. De bibliotheek toont
  welke pakketten open CVE's oplossen ("Fix uitrollen"), en Kwetsbaarheden > Bronnen en
  instellingen kan CVE's in programma's automatisch oplossen vanaf een
  gekozen ernst of bij misbruikte (KEV) CVE's. Zie docs/software.nl.md en
  docs/vulnerabilities.nl.md.
- Microsoft 365 Apps (Software > Bibliotheek > Pakket toevoegen > Microsoft
  365 Apps): installeren vanaf het Office CDN van Microsoft met de Office
  Deployment Tool (handtekening gecontroleerd door de agent), met producten
  (ook Visio en Project), apps, kanaal, talen, gedeelde computeractivering en
  verwijderen van MSI-Office. Updates door Microsoft op het kanaal, of
  gecontroleerd door FleetWarden: een vastgezette build of de nieuwste build
  na een wachttijd. Vier nieuwe sjablonen. Zie docs/software.nl.md.
- OS-installatie: Windows Server-rollen en -onderdelen uit het profiel
  worden na de eerste inventarisatie van de nieuwe server via de Windows
  Server-module geïnstalleerd.
- Softwaresjablonen en pakketbouwer (Software > Bibliotheek > Pakket
  toevoegen): 20 ingebouwde geteste sjablonen met instelbare opties, eigen
  sjablonen met importeren/exporteren, en een stapsgewijze bouwer voor winget-,
  upload- (MSI/EXE/ZIP), download-URL- en scriptpakketten met scripts voor en
  na, succes- en herstartcodes, detectieregels (programma, bestand, register,
  MSI-code, script; alle moeten kloppen), vereisten (architectuur,
  Windows-build, vrije schijfruimte), afhankelijkheden en vervangt met "Apparaten
  met een oudere versie bijwerken". Zie docs/software.nl.md.
- Serverpolicies: policies in Endpointbeheer kunnen gelden voor alle
  apparaten, alleen werkplekken of alleen servers, en hun configuraties
  bereiken alleen apparaten van dat soort. Nieuwe bouwsteen
  *Serverhardening* (module Windows Server; SMB-ondertekening, alleen NTLMv2,
  geen anonieme toegang, SSL 3.0 en TLS 1.0/1.1 uit, Extern bureaublad met
  NLA, Print Spooler uit) en het startpunt *Windows Server-baseline*.
- Endpointbeheer (Beheer > Endpointbeheer): bouw policies met een wizard uit
  bouwstenen: apparaatbeheer (USB-opslag, telefoons en cd/dvd toegestaan,
  alleen-lezen, geblokkeerd of alleen met BitLocker To Go; muis en toetsenbord
  worden nooit geraakt; Windows en Linux), een beveiligingsbasis (Defender,
  SmartScreen, firewall, LLMNR en SMBv1 uit), bureaublad en taakbalk
  (achtergrond, vergrendeling, thema, taakbalk, zoeken, Widgets, Copilot,
  bureaubladiconen, met live voorbeeld), energie, browser, netwerkschijven,
  printers en lokale beheerders. Bouwstenen van modules die uit staan worden
  niet aangeboden. Een policy wordt configuraties en een profiel die agents
  afdwingen en herstellen; het overzicht toont de naleving per policy en
  apparaat. Zie docs/endpoint-management.nl.md.
- Module Windows Server: een pagina Servers en een tabblad Server voor elke
  Windows Server met rollen en onderdelen, een openstaande herstart en
  bewaakte services. Rollen en onderdelen installeren of verwijderen vanuit de
  webinterface (met beheerhulpprogramma's, herstart optioneel); de agent
  bewaakt services elke minuut, start gestopte services opnieuw en de nieuwe
  meldingsregel *Watched service down* meldt de services die eruit blijven
  liggen. Zie docs/windows-server.nl.md.
- Modulebalk bovenaan: een tab per module die aan staat, met een menu van de
  pagina's en een startpagina die het proces stap voor stap uitlegt met een
  link naar elke stap. Het menu links houdt dashboard, apparaten, groepen,
  rapporten, meldingen en administratie.
- Nieuwe standaardhuisstijl **Pulse**: elektrisch blauw met een blauw-cyaan
  verloop, een limegroene signaalkleur voor alles wat live is, een
  inktblauw menu en een eigen kleur per module. Ook e-mails, PDF-rapporten en
  de Windows-traypopup gebruiken hem.
- Keuze van de huisstijl onder Administratie > Huisstijl: Pulse (standaard)
  of Classic (de oorspronkelijke look), te wisselen zonder nieuwe build. Je
  eigen naam, logo en kleuren gaan nog steeds voor. De IJmond360-stijl is
  verwijderd; installaties die hem gebruikten gaan over op Pulse.
- Het dashboard is nu een controlepaneel: score voor de vlootgezondheid,
  kerncijfers met iconen, tegels onder "Wat wil je doen?" die direct naar elk
  onderdeel van FleetWarden springen, een lijst van wat om aandacht vraagt met
  een knop om het op te pakken, en de verdeling van besturingssystemen.
- Windows Update overnemen: nieuwe Updates-tabbladen *Apparaten* (versie,
  build, bron, conflicten en ontbrekende kritieke/beveiligings-/overige
  updates per apparaat, met goedkeuringsstatus per update) en
  *Overname-instellingen* (ook andere Microsoft-producten bijwerken via
  Microsoft Update, Windows Update verbergen voor gebruikers, apparaten op één
  Windows-versie houden, WSUS- en uitstelbeleid melden of overrulen). Een
  *Noodstop* pauzeert alle update-installaties voor 1-35 dagen. Zie
  docs/patching.nl.md.
- Servercache voor Windows Update: kies onder Updates > Servercache of
  apparaten updates bij Microsoft of bij de FleetWarden-server halen. De
  server haalt goedgekeurde updates één keer op (vóór het onderhoudsvenster,
  SHA-1-gecontroleerd, limieten voor grootte/leeftijd, bandbreedtelimiet,
  herhaalpogingen), distributieservers kopiëren ze en de agent geeft ze met
  CopyToCache aan Windows. Optioneel "alleen uit de cache" voor locaties met
  een trage verbinding.
- Apparaatbeheer (BIOS) voor zakelijke Dell-, HP- en Lenovo-apparaten, via de
  WMI-koppeling van de fabrikant: op slot zetten (BIOS-beheerderswachtwoord),
  wijzigen, open zetten en een met de hand gezet wachtwoord overnemen.
  Wachtwoordbeleid per apparaatgroep: niet beheerd, uniek per apparaat
  (eventueel elke N dagen gewijzigd), één gedeeld groepswachtwoord of open.
  Wachtwoorden worden versleuteld bewaard, tonen wordt gelogd (recht
  bios.passwords); wijzigen vraagt bios.manage. BIOS-instellingen zijn per
  apparaat te zien. Lenovo kan geen eerste wachtwoord vanuit Windows zetten.
  Zie docs/device-management.nl.md.
- Modules: zet onderdelen van FleetWarden aan of uit onder Administratie >
  Modules (Windows Update, Linux-updates, software-uitrol, overname op
  afstand, beheer zonder overname, configuraties, drivers, beveiliging,
  energiebeheer, assets, self-service, AI-assistenten). Een module die uit
  staat verdwijnt uit het menu en de apparaatpagina's, de API antwoordt 404,
  achtergrondwerk stopt en agents negeren de taken ervan; de gegevens blijven
  bewaard. Profielen (*Alles*, *Alleen overname*, *Patchen en beveiliging*).
  Na een upgrade staat alles aan. Zie docs/modules.nl.md.
- OS-installatie (docs/osdeploy.nl.md): installeer Windows 10/11 en Windows
  Server vanaf een FleetWarden-opstartmedium (ISO of ZIP, ook via PXE met
  iPXE/wimboot) dat de server op Linux bouwt uit je eigen Windows-ISO.
  Geregistreerde machines (MAC, serienummer of UUID) installeren unattended;
  andere machines krijgen een wizard en wachten op goedkeuring. Profielen voor
  editie, taal, tijdzone, werkgroep of domeinkoppeling (OU), lokale beheerder
  met een willekeurig wachtwoord per machine, productcode en drivers.
  WinPE-drivers gaan in het medium, Windows-drivers worden op fabrikant en
  model gekoppeld. De agent wordt tijdens Setup met een eenmalig token
  geïnstalleerd en meldt zich in de juiste groep.
- Endpointbeheer: bouwsteen BitLocker (module Beveiliging) versleutelt de
  systeemschijf met de TPM en eventueel de andere interne schijven,
  herstelsleutels komen direct in FleetWarden en er wordt nooit ontsleuteld.
  Bureaublad en taakbalk kan snelkoppelingen naar websites en programma's op
  het bureaublad van iedere gebruiker zetten.
- Tweestapsverificatie kan verplicht worden voor alle lokale accounts
  (Administratie > Authenticatie, standaard uit). Accounts zonder moeten het
  bij de volgende aanmelding instellen en kunnen het niet uitzetten. Zolang
  2FA voor je account uit staat, toont elke pagina een opvallend advies met een
  knop "Nu instellen"; bij de eerste aanmelding kies je nu of later.
- install.sh eindigt met de URL, gebruikersnaam en het eenmalige wachtwoord
  als laatste regels op het scherm.
- MCP-server voor AI-assistenten zoals Claude (`/mcp`, standaard uit):
  37 tools om apparaten, updates, kwetsbaarheden, beveiliging, meldingen,
  software en assets op te zoeken en te beheren. Assistenten handelen als een
  FleetWarden-gebruiker (rol en apparaatgroepen gelden), elke aanroep staat in
  het auditlogboek, toegangsniveaus lezen / uitvoeren / volledig (ingrijpende
  tools vragen de hostnaam als bevestiging). Persoonlijke tokens en OAuth
  2.1-aanmelding voor claude.ai. Beheer > AI-assistenten (MCP); eigen tokens
  onder Profiel. Zie docs/mcp.nl.md.
- Proxmox LXC-containertemplate (Debian 13, `.tar.zst`). Download het via
  CT Templates > Download from URL, maak een container aan en FleetWarden
  draait: de eerste start maakt de SSH-sleutels, database en het admin-account
  aan, en de console toont alleen de URL, gebruikersnaam en het eenmalige
  wachtwoord. Gebouwd en opgestart getest in CI; het testkanaal heeft een vaste
  URL (release `lxc-test`), productie gebruikt `releases/latest/download/`.
  Zie docs/install.nl.md.
- install.sh: `--listen` en `--trusted-proxies` voor een reverse proxy op een
  andere machine, en een controle of hij op een VM, fysieke machine of
  container draait, met waarschuwingen bij te weinig geheugen of schijfruimte.

### Gewijzigd
- Agents volgen de serverversie: na een serverupdate werkt elke agent zich
  bij naar dezelfde versie (binnen het updatevenster van zijn groep, nooit
  terug naar een oudere). Agentversies goedkeuren, update-ringen en het
  agentkanaal per groep zijn weg; oudere agentversies worden niet meer
  bewaard.
- Elk apparaat wordt nu gescand op ontbrekende updates, ook zonder
  patchbeleid, zodat de updatelijsten en rapporten de hele vloot tonen.
  Installeren vraagt nog steeds een beleid.
- Pagina's gebruiken de volle breedte van grote schermen.
- Het aantal ontbrekende updates linkt naar de updates van dat apparaat.
- Nieuwe huisstijl: IJmond360 (paars, roze en aubergine, Inter met Epilogue
  voor paginatitels, het IJmond360-logo). Die vervangt de blauwe
  FleetWarden-stijl in de webinterface, e-mails, PDF-rapporten en de
  Windows-traypop-up. De oude stijl blijft in branding/fleetwarden/.
  Eigen kleuren onder Beheer > Huisstijl gaan er nog steeds boven.

### Beveiliging
- Beveiligingsreview van de hele code (server, agent, webinterface,
  Windows-installer en tray, installers, CI). Afhankelijkheden bijgewerkt: Go
  1.26.12, golang.org/x/crypto 0.60.0 en de andere golang.org/x-modules,
  webpakketten binnen hun bereik; govulncheck en npm audit melden niets.
- Windows: de agent maakt `C:\ProgramData\FleetWarden` eigendom van SYSTEM met
  alleen toegang voor SYSTEM en Administrators, ook als een gebruiker de map
  vóór de installatie aanmaakte. Een MSI-reparatie kan de server of het token
  niet meer wijzigen. De tray praat alleen met een pipe van SYSTEM of
  Administrators, en toestemming voor overname telt alleen van de gebruiker
  aan de console.
- Opnieuw inschrijven neemt een apparaat niet meer over op alleen de
  machine-ID (zie docs/agents.nl.md); een onbewezen inschrijving verbreekt
  nooit de echte agent.
- Inloggen: een juist wachtwoord zet de mislukte tweestapspogingen niet meer
  op nul, tweestapscodes hebben een eigen limiet, en IPv6-adressen tellen per
  /64 in elke limiet.
- Opgeslagen wachtwoorden en sleutels (mail, koppelingen, back-uplocaties)
  worden alleen hergebruikt voor dezelfde server en hetzelfde account; een
  andere host vraagt het geheim opnieuw (behalve SFTP-sleutels, die verlaten
  de server nooit).
- Technici die beperkt zijn tot enkele groepen kunnen geen licenties,
  updatebeslissingen voor de hele vloot of taken buiten hun groepen meer
  wijzigen; scriptuitvoer is verborgen voor wie scriptinstellingen niet mag
  zien; apt-argumenten zijn beperkt tot veilige opties.
- Apparaten kunnen gedeelde drivercatalogus-items niet meer herschrijven en
  niet rapporteren over wake-ups die ze niet moesten doorsturen.
  MCP-inlogfouten tonen een pagina in plaats van door te sturen, en de
  toestemmingspagina toont het volledige terugkeeradres.
- Updaters weigeren oudere versies en gebruiken alleen HTTPS; install.sh,
  install-gateway.sh en install-distribution.sh controleren SHA256SUMS. De
  LXC-console toont het admin-wachtwoord niet meer. CSV-exports escapen ook
  `-1+...`-formules. Back-uplocaties: sleutelafleiding en objectgroottes zijn
  begrensd.

### Opgelost
- Externe terminal: geen geknipper meer van voortgangsbalken en andere
  schermupdates. De agent stuurt de uitvoer gebundeld, de viewer tekent die
  één keer per frame, en PowerShell start met voortgangsbalken uit (net als
  bij PowerShell remoting), wat `Expand-Archive` ook veel sneller maakt.
- Externe terminal: de console knippert niet meer. Bij sommige vensterhoogtes
  veranderde de terminal tientallen keren per seconde van grootte (en Windows
  tekende de hele console steeds opnieuw); hij past zich nu één keer per frame
  aan en meldt de agent de grootte pas als die stilstaat.
- Goedgekeurde agentversies kwamen niet aan bij agents op 1.0.0: testversies
  heetten nog 1.0.0-test.N, wat lager sorteert dan de release 1.0.0, dus die
  agents telden als bijgewerkt. De versie is nu 1.1.0, dus testversies heten
  1.1.0-test.N. De goedkeurkaart zegt hoeveel agents een versie bijwerkt en
  waarom andere blijven staan (een nieuwere versie, of een ander kanaal).

### Toegevoegd
- Agent-updates met goedkeuring: Agent-updates toont de 5 nieuwste
  agentversies; keur er één goed en elke agent met een oudere versie werkt
  bij naar die versie, zonder uitrolringen. Dit is nu de standaard; ring voor
  ring uitrollen blijft beschikbaar als instelling. Zie docs/agents.nl.md.
- Chatten met de aangemelde gebruiker: een chatpaneel op de apparaatpagina en
  in hulpvragen, een chatvenster in de tray, afleverstatus, automatisch einde
  na een uur, en het verslag als notitie bij het gekoppelde servicedeskticket.
  Onbeheerd overnemen per apparaatgroep: overnemen verbindt als niemand de
  toestemmingsvraag beantwoordt. Beide zijn ticketlink-acties. Zie
  docs/selfservice.nl.md en docs/remote.nl.md.
- Tickets vanuit de tray: het hulpformulier wordt een ticketformulier met een
  verplichte omschrijving, urgentie en categorie. Een ticket gaat naar
  FleetWarden, de eigen Outlook van de gebruiker (met het apparaatrapport als
  bijlage), de mailserver of een servicedeskkoppeling, met een apparaatrapport
  (hardware, IP, herstart nodig, wachtende updates, catalogussoftware,
  beveiliging, waarschuwingen) en een link die het apparaat in FleetWarden
  opent met overnemen, terminal of scan. Ticketnummer en status uit de
  servicedesk, antwoorden als notitie, een voorbeeld in de instellingen, en
  links die de aanmelding overleven. Zie docs/selfservice.nl.md.
- Koppelingen (Administratie > Koppelingen): kant-en-klare koppelingen met
  TOPdesk, Freshservice, Jira Service Management, ServiceNow, Zendesk,
  HaloITSM, Zammad en GLPI (ticket met aanmelder, prioriteit, interne notities,
  status), en eigen API-koppelingen met methode, URL, authenticatie (bearer,
  Basic, API-sleutel, OAuth 2.0 client credentials, HMAC), headers en een
  body-sjabloon met variabelen. Nieuwe waarschuwingen en nieuwe apparaten
  kunnen ze starten; verbinding testen, testticket en een logboek van 30 dagen.
  Zie docs/integrations.nl.md.
- Distributieservers voor vestigingen (Administratie > Distributieservers): een cache
  die geüploade installatiebestanden, drivers en firmware en agentpakketten
  bewaart en uitlevert aan de agents in zijn netwerken of apparaatgroepen. De
  beheerserver beslist nog steeds per download; agents pinnen het certificaat,
  controleren de SHA-256 van elk bestand en vallen terug op de beheerserver.
  Installatie met een eenmalig token, optionele bandbreedtelimiet, bijwerken
  vanuit de webinterface. Nieuw pakket `fleetwarden-distribution` en
  `install-distribution.sh`; zie docs/distribution.nl.md.

## 1.0.0 (2026-11)

De eerste productierelease. Alles hieronder is gebouwd en getest op het
testkanaal in de 0.1-reeks.

### Platform
- Installer voor Debian 13, systemd-services, server en agents bijwerken vanuit
  de webinterface met een productie- en een testkanaal, automatisch
  terugdraaien.
- Lokale accounts met argon2id, TOTP, rollen (beheerder, technicus,
  alleen-lezen) beperkt tot apparaatgroepen, nood-beheerder; optioneel inloggen
  met Microsoft Entra ID met rolkoppeling.
- Eigen SMTP-serverinstellingen (STARTTLS/TLS, maillog met opnieuw versturen),
  huisstijl en volledig white-label, Engelse en Nederlandse interface,
  auditlog.
- Backups naar FTP, FTPS, SCP (SFTP) en OneDrive, volledig en incrementeel,
  versleuteld, met herstel vanaf de externe locatie.
- Reverse-proxypagina met kant-en-klare configuraties en een test van begin
  tot eind; secure gateway voor agents op internet.

### Endpoints
- Windows-agent (MSI met wizard, stille installatie, tray-app) en Linux-agent
  (.deb, Debian/Ubuntu/Proxmox VE); wizard Add client met
  enrollment-tokens; agent-updates in ringen met terugdraaien; instelbare
  scanintervallen.
- Inventaris van hardware en software, apparaatgroepen, assetbeheer
  (eigenaar, locatie, garantie, softwarelicenties).

### Beheer
- Patchbeheer voor Windows Update en apt met beleid, goedkeuringen,
  onderhoudsvensters en meldingen aan gebruikers.
- Repository voor drivers en firmware (Windows Update, Dell, HP, Lenovo, fwupd,
  eigen pakketten), alleen na goedkeuring.
- Software uitrollen uit winget en eigen pakketten, verwijderen, browsers
  geforceerd bijwerken met herstel van de sessie.
- Configuratiebeheer: browserbeleid, register, scripts, schijf- en
  printerkoppelingen, Windows-instellingen, profielen per groep.
- Overnemen op afstand in de browser, terminal op afstand, processen,
  services, logboeken en bestandsoverdracht zonder het scherm over te nemen.
- Energiebeheer: Wake-on-LAN, geplande herstarts en afsluiten.
- Selfservice vanuit de tray-app: softwarecatalogus, updates, hulpvragen.

### Inzicht
- Beveiligingsstatus: BitLocker-herstelsleutels, Defender, firewall, lokale
  beheerders.
- Kwetsbaarheden (NVD, CISA KEV, Microsoft, Debian) met uitrol van de oplossing
  en geaccepteerde risico's.
- Rapporten met PDF/CSV-export en geplande mails; meldingen.

### Hardening voor 1.0 (fase 17)
- Security-review, zie [docs/hardening.nl.md](docs/hardening.nl.md): Go 1.26.10
  (41 kwetsbaarheden in de standaardbibliotheek opgelost), `GROUP=` bij
  inschrijven beperkt tot de groepen van de maker van het token, een limiet op
  gelijktijdige wachtwoordberekeningen, een limiet op het uitzetten van TOTP,
  strengere systemd-sandbox, extra beveiligingsheaders, en govulncheck en npm
  audit in CI.
- Belastingtest met 2.000 gesimuleerde agents, zie
  [docs/load-test.nl.md](docs/load-test.nl.md): agents die hun verbinding
  konden verbreken als de server meerdere berichten tegelijk stuurde opgelost,
  geheugen van de server met 2.000 agents van 3,1 GB naar 0,2 GB,
  kwetsbaarheidspagina's tot zeven keer sneller, tuning van databasepool en
  indexen.
- Documentatie compleet in het Engels en Nederlands.
