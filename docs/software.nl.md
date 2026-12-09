# Software uitrollen

*English: [software.md](software.md)*

FleetWarden installeert en verwijdert software op Windows- en Linux-apparaten.
Open **Software** in het menu voor de bibliotheek en de geïnstalleerde
software, en **Uitrollen** voor de taken en hun resultaten.

## De softwarebibliotheek

**Software > Bibliotheek > Pakket toevoegen** biedt drie bronnen:

- **Winget-catalogus**: zoek in de openbare winget-catalogus (dezelfde
  catalogus die `winget` gebruikt, meer dan 15.000 applicaties). FleetWarden
  kiest per apparaat het beste installatiebestand (voor de hele computer, x64
  of arm64, MSI voor EXE) met de stille parameters uit de catalogus. Kies
  *Nieuwste* om altijd de nieuwste versie te installeren, of zet een versie
  vast.
- **Installatiebestand uploaden**: je eigen `.msi` of `.exe` voor Windows, of
  een `.deb` voor Linux, tot 2 GB. FleetWarden herkent Inno Setup- en
  NSIS-installers en vult hun stille parameters in; vul voor andere
  EXE-installers de stille parameters van de leverancier in (bijvoorbeeld
  `/S`, `/quiet` of `/silent`).
- **apt-pakket**: een pakketnaam zoals `htop`, geïnstalleerd uit de
  repository's die het Linux-apparaat al gebruikt.

Onder *Geavanceerd* stel je de naam in waarmee het programma in *Programma's
en onderdelen* wordt herkend, een MSI-productcode en een time-out.

### De winget-catalogus

De server downloadt de catalogusindex (ongeveer 20 MB) één keer per dag van
`cdn.winget.microsoft.com` en bewaart hem in `/var/lib/fleetwarden/catalog`.
**Nu vernieuwen** op de pagina Software laadt hem meteen. De apparaten zelf
hebben geen winget nodig: de agent downloadt het installatiebestand
rechtstreeks van het HTTPS-adres van de leverancier en controleert de
SHA-256-hash uit de catalogus voordat hij het uitvoert. Sommige leveranciers
(bijvoorbeeld Google Chrome) vervangen het bestand achter dezelfde link; zet
voor die pakketten *Gewijzigd installatiebestand toestaan* aan onder
*Geavanceerd*.

Geüploade installatiebestanden staan op de server
(`/var/lib/fleetwarden/software`) en alleen apparaten met een openstaande taak
voor dat bestand kunnen ze downloaden. Ze zitten in de back-up (volledig en
incrementeel), dus een herstel zet ze terug; de winget-catalogus niet, die
wordt opnieuw gedownload.

## Sjablonen

Software > Bibliotheek > **Pakket toevoegen** opent de pakketbouwer. De eerste
stap toont de sjablonengalerij: geteste recepten voor veelgebruikte
programma's (Chrome, Firefox ESR, 7-Zip, Adobe Reader, Zoom, Teams, FortiClient
VPN, Notepad++, VLC, Visual C++ runtime, .NET Desktop 8, Temurin JRE, Git,
PuTTY, WinSCP, VS Code, KeePassXC, Greenshot, LibreOffice, PowerToys). Een
sjabloon bevat de bron van het installatieprogramma, stille opties,
detectieregels, verwijdergegevens en instelbare opties (bijvoorbeeld de taal
van Firefox of het SSO-domein van Zoom). Ingebouwde sjablonen komen mee met
FleetWarden-updates.

- **Gebruiken** vult de bouwer vanuit het sjabloon met de gekozen opties.
- **Opslaan als sjabloon** in de bouwer bewaart een eigen sjabloon. Een kopie
  van een ingebouwd sjabloon laat het origineel staan en krijgt `-own` achter
  de sleutel.
- **Exporteren** downloadt je eigen sjablonen als JSON
  (`fleetwarden-software-templates`, versie 1); **Importeren** leest zo'n
  bestand in. Maximaal 500 eigen sjablonen.

## De pakketbouwer

De bouwer is een stapsgewijze pagina op `/software/packages/new` (of
`/software/packages/<id>` om te bewerken):

1. **Bron**: winget, een upload (MSI, EXE, ZIP), een download-URL (HTTPS,
   alleen openbare adressen) of een PowerShell-script.
2. **Bestanden**: bij een ZIP de opdracht die in de uitgepakte map draait
   (`setup.cmd`, `install.ps1`, `setup.msi /qn`, ...). Paden buiten de map
   worden geweigerd.
3. **Installeren**: stille argumenten, scripts voor en na (PowerShell),
   succescodes en codes die "herstart nodig" betekenen.
4. **Detectie**: regels die *allemaal* moeten kloppen: geïnstalleerd programma
   (naam en eventueel minimale versie), bestand (eventueel bestandsversie),
   registerwaarde, MSI-productcode of een script dat met 0 eindigt. De agent
   controleert de regels vóór het installeren (al geïnstalleerd = overgeslagen)
   en erna (klopt de controle niet, dan mislukt de taak).
5. **Vereisten**: architectuur (x64, x86, arm64), minimale Windows-build en
   vrije schijfruimte. Apparaten die er niet aan voldoen melden "niet van
   toepassing".
6. **Afhankelijkheden en vervangt**: afhankelijkheden installeren eerst, op
   volgorde, en worden overgeslagen als hun eigen detectie al klopt. Kringen
   worden geweigerd. Een pakket kan oudere pakketten vervangen, eventueel door
   ze eerst te verwijderen. **Apparaten met een oudere versie bijwerken** in de bibliotheek rolt het
   nieuwe pakket uit naar alle apparaten die nog een vervangen pakket hebben.
   Een pakket waarvan een ander pakket afhangt of dat vervangen wordt, kan niet
   worden verwijderd.
7. **Selfservice**: bied het pakket aan in de catalogus van de tray-app.

## Microsoft 365 Apps

Kies **Microsoft 365 Apps** als bron in de pakketbouwer, of begin met een van
de sjablonen (Apps for enterprise, Apps for business, alleen Outlook, Apps
met Visio). Apparaten installeren rechtstreeks vanaf het Office CDN van
Microsoft: de agent downloadt de Office Deployment Tool (`setup.exe` van
`officecdn.microsoft.com`), controleert dat die een geldige handtekening van
Microsoft Corporation heeft en draait `setup.exe /configure` met een
`configuration.xml` die FleetWarden opbouwt. Er staat niets op je server.

- **Producten**: één suite (enterprise of business, ook de EER-edities
  zonder Teams) plus Visio en Project.
- **Apps**: klik op een app om hem weg te laten (bijvoorbeeld alleen Outlook).
- **Kanaal, architectuur, talen**: de taal van Windows (met Engels als
  terugval) en/of vaste talen zoals `nl-nl`.
- **Updates**: *Microsoft, automatisch* laat Office zichzelf bijwerken op zijn
  kanaal. *FleetWarden, gecontroleerd* zet automatische updates uit en brengt
  apparaten naar een build die je vastzet, of naar de nieuwste build van het
  kanaal zodra die een wachttijd uit is (standaard 7 dagen). FleetWarden leest
  de lijst met builds van Microsoft elke 6 uur; verandert het doel, dan krijgen
  apparaten in doorlopende uitrollen van het pakket de update.
- **Opties**: eerst oudere MSI-Office verwijderen, gedeelde computeractivering
  (Remote Desktop), open Office-apps sluiten.

Detectie kijkt naar `ProductReleaseIds` (en in gecontroleerde modus
`VersionToReport`) onder
`HKLM\SOFTWARE\Microsoft\Office\ClickToRun\Configuration`. Microsoft 365
Apps verwijderen vanuit de inventaris draait de eigen verwijdering van Office
zonder vragen. Apps of talen wijzigen geldt voor nieuwe installaties.

## Uitrollen

Kies **Uitrollen** naast een pakket en kies groepen, apparaten of allebei:

- **Groepen bijhouden**: apparaten die later bij de groepen komen, krijgen de
  taak ook, totdat je de uitrol annuleert.
- **Later starten**: de apparaten beginnen vanaf het gekozen tijdstip.
- **Vervalt na**: apparaten die niet begonnen zijn (bijvoorbeeld omdat ze uit
  stonden) worden na dit aantal dagen als *verlopen* gemarkeerd.

Elk apparaat voert één softwaretaak tegelijk uit, en nooit tegelijk met een
patchinstallatie. De agent kijkt eerst of het programma al geïnstalleerd is
(met dezelfde of een nieuwere versie); dan wordt de taak *overgeslagen*.
Anders downloadt hij, installeert stil als SYSTEM of root, en meldt het
resultaat: exitcode, het einde van het installatielog, de versie die hij
daarna vindt en of een herstart nodig is (exitcodes 3010 en 1641). Een taak
die een herstart nodig heeft, herstart het apparaat niet; dat doet het
volgende patchvenster of jijzelf.

**Uitrollen** toont elke uitrol met de voortgang. Open er een om het
resultaat per apparaat en het installatielog te zien, mislukte apparaten
**opnieuw** te proberen of de rest te **annuleren**. Het tabblad **Software**
van een apparaat toont de eigen taken en heeft **Software installeren** voor
één apparaat.

## Softwaresets

**Software > Sets** bundelt pakketten die bij elkaar horen, zoals *Standaard
werkplek*, en koppelt ze aan groepen. Een set houdt per pakket één doorlopende
uitrol bij (met de naam *Set: pakket*): apparaten die in een groep komen
krijgen de hele set, in de volgorde van de lijst, en een nieuwe versie van een
pakket gaat opnieuw uit. De kaart toont hoeveel apparaten alles hebben en
hoeveel er een fout hebben.

- Haal je een pakket of groep uit een set, dan stoppen de taken die nog niet
  begonnen zijn. Geïnstalleerde software blijft op de apparaten staan; gebruik
  daarvoor **Verwijderen**.
- Een set verwijderen stopt de uitrollen op dezelfde manier. Een pakket dat in
  een set zit kan niet worden verwijderd, en de uitrollen van een set stop je
  alleen door de set aan te passen.
- Een set heeft hooguit 50 pakketten en 100 groepen. Je hebt het recht
  **Software uitrollen en verwijderen** nodig, en je kunt alleen groepen koppelen die je mag
  beheren.

## Kwetsbaarheden oplossen vanuit de bibliotheek

Lost een nieuwere versie van een pakket in de bibliotheek een open CVE op een
apparaat op (gekoppeld op winget-ID of programmanaam, en niet vastgezet op een
oudere versie), dan toont de bibliotheek *Verhelpt N CVE's op N apparaten*
naast het pakket. **Fix uitrollen** installeert het pakket op precies die
apparaten. Kwetsbaarheden kan dit ook automatisch doen; zie
docs/vulnerabilities.nl.md.

## Verwijderen

Je kunt elk programma uit de inventaris verwijderen, ook programma's die
FleetWarden niet heeft geïnstalleerd:

- **Software > Geïnstalleerde software** toont alle programma's op je
  apparaten. **Verwijderen** selecteert elk apparaat waar het op staat; vink
  apparaten uit of voeg groepen toe als je wilt.
- Op het tabblad **Software** van een apparaat verwijdert het prullenbakje
  een programma van dat apparaat.

Op Windows gebruikt de agent het stille verwijderprogramma van het programma
als dat er is, `msiexec /x {productcode} /qn /norestart` voor MSI-pakketten,
en de standaard stille parameters voor Inno Setup- en NSIS-verwijderprogramma's.
Vul voor andere programma's de stille parameters van de leverancier in bij
*Parameters voor verwijderen*. Op Linux voert hij `apt-get remove` uit (of
`purge` met *Ook configuratiebestanden verwijderen*). De FleetWarden-agent zelf
kan zo niet worden verwijderd.

## Browserupdates

**Software > Browsers** toont de versie van Google Chrome, Microsoft Edge en
Mozilla Firefox op elk Windows-apparaat, naast de nieuwste versie in de
winget-catalogus. **Browsers bijwerken** start een uitrol voor de verouderde
apparaten; je kunt er ook een starten via **Uitrollen** voor groepen (met
*Groepen bijhouden*) of hem plannen met *Later starten*.

Per apparaat doet de agent het volgende:

1. kijkt welke browsers voor de hele computer geïnstalleerd zijn en ouder zijn
   dan de catalogus. Browsers die bijgewerkt of niet aanwezig zijn, worden
   overgeslagen. Firefox houdt zijn editie (ESR) en taal (bijvoorbeeld
   `Mozilla.Firefox.nl`).
2. downloadt de installatiebestanden en controleert hun SHA-256-hash.
3. toont, als een browser open is, een pop-up: *Google Chrome wordt
   bijgewerkt. De browser sluit over 60 seconden en je tabbladen komen daarna
   terug.* De gebruiker kan uitstellen met dezelfde instellingen als het
   patchbeleid van de groep van het apparaat (standaard 3 keer, 60 minuten).
   De uitrol toont *Wacht op gebruiker* zolang hij is uitgesteld.
4. sluit de browsers: Chrome en Edge sluiten normaal met alle vensters tegelijk
   en starten opnieuw met `--restore-last-session`; Firefox wordt beëindigd en
   herstelt zijn sessie bij de volgende start
   (`browser.sessionstore.resume_session_once`).
5. installeert stil, opent de browsers weer voor de gebruiker en meldt de
   versies voor en na.

Browserupdates gebruiken de FleetWarden-tray-app (geïnstalleerd met de agent)
voor de pop-up en om de browsers weer te openen. Zonder aangemelde gebruiker
wordt de update meteen uitgevoerd.

## Rechten

- **Softwarebibliotheek beheren** (`software.manage`, beheerders): pakketten
  toevoegen, wijzigen en verwijderen, bestanden uploaden, de catalogus
  vernieuwen.
- **Software uitrollen en verwijderen** (`software.deploy`, beheerders en
  technici): uitrollen starten, opnieuw proberen en annuleren.
- Gebruikers met alleen leesrechten zien de bibliotheek, de geïnstalleerde
  software en de uitrollen. Gebruikers die beperkt zijn tot apparaatgroepen
  zien en kiezen alleen hun eigen groepen.

## Reverse proxy

Uploads kunnen tot 2 GB groot zijn. Stel de uploadlimiet van je reverse proxy
daarop in, voor nginx `client_max_body_size 2g;` (zie
[reverse-proxy.md](reverse-proxy.md)).
