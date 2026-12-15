# OS-installatie

FleetWarden installeert Windows 10, Windows 11 en Windows Server op nieuwe of gewiste machines vanaf een opstartmedium (USB-stick, ISO of PXE). Het is geen PXE-server: het opstartmedium weet al welke FleetWarden-server het moet gebruiken. Het werkt dus op elk netwerk dat de server via HTTPS bereikt, ook via de reverse proxy.

Elke geïnstalleerde machine krijgt meteen de FleetWarden-agent, meldt zich aan in de juiste groep en verschijnt onder Apparaten.

*English: [osdeploy.md](osdeploy.md)*

## Zo werkt het

1. **Upload een Windows-ISO** (*OS-installatie > Windows-images*). FleetWarden haalt er twee dingen uit: WinPE (`sources/boot.wim`) voor het opstartmedium en het installatie-image (`install.wim` of `install.esd`) met de edities. Microsoft staat niet toe dat WinPE met andere software wordt meegeleverd, dus het komt altijd uit je eigen ISO.
2. **Maak een profiel** (*Profielen*): editie, taal, landinstelling, toetsenbord, tijdzone, werkgroep of domein (met OU), de lokale beheerder, de FleetWarden-groep en de drivers die erbij moeten.
3. **Maak een opstartmedium** (*Opstartmedia*) en download het als ISO of ZIP.
4. **Start een machine** ermee op. WinPE start, laadt de netwerk- en opslagdrivers van het medium en maakt verbinding met de server.
   - Een **geregistreerde machine** (MAC-adres, serienummer of SMBIOS-UUID, zie *Geregistreerde machines*) installeert unattended met haar hostnaam, profiel en groep.
   - **Elke andere machine** toont een wizard: kies een profiel, typ de hostnaam, bevestig de schijf. Daarna wacht ze op goedkeuring onder *Installaties*, met de code op haar scherm, tenzij het medium verzoeken zelf goedkeurt.
5. De client wist de schijf (GPT/UEFI of MBR/BIOS), downloadt en past het image toe, voegt de drivers toe, schrijft `unattend.xml` en het agent-installatiebestand, maakt de schijf opstartbaar en start opnieuw op.
6. Windows Setup loopt unattended. In de specialize-fase wordt de FleetWarden-agent geïnstalleerd met een eenmalig inschrijftoken voor de groep. Zodra de agent zich aanmeldt, staat de installatie op *voltooid*.

## Wat de server nodig heeft

De server bouwt opstartmedia zelf op Linux, zonder Windows-machine:

```
apt install wimtools xorriso 7zip cabextract
```

Het Debian-pakket raadt deze aan, dus een normale installatie heeft ze. De pagina waarschuwt als er een ontbreekt.

Windows-ISO's zijn groot (5-7 GB). De browser uploadt ze in hervatbare stukken van 64 MB, dus een reverse proxy met een bodylimiet van minstens 64 MB volstaat. Kopieer de ISO anders naar `/var/lib/fleetwarden/osdeploy/import/` (scp, USB-schijf) en kies *Importeren uit servermap*.

Windows-images en opstartmedia staan in `/var/lib/fleetwarden/osdeploy/` en zitten **niet** in back-ups. Upload de ISO na een herstel opnieuw en klik bij elk medium op *Opnieuw bouwen*. Driverpakketten (`osdeploy-drivers/`) en alle instellingen zitten wel in de back-up.

## Opstartmedia

- **ISO**: zet hem met Rufus of Ventoy op een stick, koppel hem aan een VM, of start hem via het netwerk met iPXE en wimboot (`bootmgr`, `boot/bcd`, `boot/boot.sdi`, `sources/boot.wim` uit de ISO).
- **ZIP**: pak hem uit op een USB-stick met FAT32; die start op UEFI-machines.

Een medium bevat het serveradres (alleen HTTPS) en een **opstartsleutel**. Die sleutel is het enige wachtwoord van het medium: trek een kwijtgeraakt medium in onder *Opstartmedia* en het werkt meteen niet meer. Instellingen per medium:

| Instelling | Betekenis |
|---|---|
| Geregistreerde machines installeren unattended | Standaard aan. Uit: elke machine wacht op goedkeuring. |
| Wizard | Niet-geregistreerde machines kunnen bij de machine een profiel kiezen. Uit: ze wachten op een technicus, die alles in de webinterface kiest. |
| Automatisch goedkeuren | Verzoeken uit de wizard starten zonder goedkeuring. Alleen voor een testomgeving: iedereen met de stick kan dan elk profiel installeren. |
| Verloopt na | Aantal dagen tot het medium niet meer werkt. |
| Opdrachtprompt op het foutscherm | Standaard uit. |
| WinPE-drivers | Netwerk- en opslagdrivers (Intel RST/VMD, RAID, NVMe, netwerkkaarten) die in het medium zitten en bij het opstarten met `drvload` worden geladen. |
| Extra CA-certificaten | Voor een server achter een interne certificaatautoriteit. Publieke rootcertificaten zitten er al in. |

Alleen gebruikers zonder groepsbeperking kunnen media maken of downloaden, want een sleutel geeft toegang tot elk profiel.

De client op het medium werkt zichzelf bij: als de server een nieuwere client heeft, downloadt het medium die en start hem. Na een serverupdate blijft een medium dus werken zonder opnieuw te bouwen. Bouw opnieuw om drivers of het adres te wijzigen.

## Profielen

- **Windows-image en editie.** Windows Server-edities zijn gemarkeerd. Daarbij krijgt de ingebouwde Administrator hetzelfde wachtwoord als de lokale beheerder. Rollen en onderdelen in het profiel installeert de Windows Server-module (met beheertools) na de eerste inventarisatie van de nieuwe server; de installatie toont dan "server roles and features queued". Daarvoor moet de Windows Server-module aan staan; komt er binnen 7 dagen geen inventarisatie, dan vervallen de rollen en staat dat bij de installatie.
- **Hostnaamsjabloon**, ingevuld voor de wizard: `{serial}`, `{mac}` (laatste zes hexcijfers), `{model}`, `{rand}` (vier tekens), bijvoorbeeld `LT-{serial}`. Namen worden ingekort tot 15 tekens.
- **Domeinkoppeling.** FQDN, optioneel een OU (`OU=Laptops,DC=corp,DC=example,DC=com`) en een koppelaccount (`CORP\joiner` of `joiner@corp.example.com`). **Gebruik een account dat alleen computerobjecten in die OU mag aanmaken.** Het wachtwoord gaat in `unattend.xml` naar de machine. Windows wist het tijdens Setup en FleetWarden verwijdert het antwoordbestand daarna.
- **Lokale beheerder.** *Willekeurig per machine* (aangeraden): elke machine krijgt een eigen wachtwoord, dat je onder *Installaties* kunt tonen (daarvoor is het recht *security.keys* nodig, net als voor BitLocker-sleutels). Of één *vast* wachtwoord.
- **Productcode.** Optioneel; laat leeg voor een firmwarecode (OEM) of KMS.
- **Windows-drivers** die altijd worden toegevoegd.

Geheimen (domeinwachtwoord, beheerderswachtwoord, productcode) worden versleuteld opgeslagen en nooit meer getoond.

## Drivers

Upload `.zip`- of `.cab`-pakketten met `.inf`-drivers, zoals de driverpacks van Dell, HP en Lenovo.

- **WinPE-drivers** gaan in een opstartmedium; kies ze bij het maken of opnieuw bouwen. Gebruik ze als WinPE de netwerkkaart of de schijf niet ziet.
- **Windows-drivers** worden na het toepassen van het image met DISM toegevoegd. Een machine krijgt:
  - de drivers van het profiel,
  - de drivers van haar registratie,
  - elke Windows-driver waarvan fabrikant en model overeenkomen. Patronen zijn hoofdletterongevoelig en mogen `*` bevatten, bijvoorbeeld `LENOVO` / `21AH*`. `HP` past ook op `Hewlett-Packard`.

  Een pakket zonder fabrikant en model wordt alleen gebruikt als het aan een profiel of registratie is gekoppeld.

## Geregistreerde machines

Registreer machines vooraf met hun MAC-adres, serienummer of SMBIOS-UUID (minstens één), hostnaam, profiel en eventueel een groep. *CSV importeren* verwacht een kopregel met `hostname`, `mac`, `serial`, `uuid`, `profile`, `group`, `notes` (profiel en groep op naam). Met *Alleen de volgende installatie* is de registratie op zodra de machine geïnstalleerd is. Vanuit een installatie kun je met één klik *Deze machine registreren*.

Het serienummer van een machine staat op de sticker en in het BIOS. WinPE meldt dezelfde waarden die FleetWarden toont.

## Installaties

Elke machine die van een medium opstart, verschijnt onder *Installaties* met haar code, hardware, status en voortgang: partitioneren, downloaden, toepassen, drivers, afronden, herstarten. Wachtende machines kun je goedkeuren, eventueel met een andere hostnaam, ander profiel, andere groep of schijf; afwijzen; of registreren. Machines die langer dan een dag wachten, worden geannuleerd. Installaties die een week niets melden, mislukken.

Een machine die direct na haar installatie opnieuw van de stick opstart (de stick zat er nog in), installeert niet vanzelf opnieuw: ze wacht op goedkeuring.

## Profielmigratie

Installeer een Windows-pc opnieuw en geef de gebruiker zijn profiel terug: bestanden, bureaublad, AppData en, bij domein- en Entra ID-accounts, zijn instellingen.

1. Open *OS-installatie > Profielmigratie* en kies *Herinstalleren met profielmigratie*, of gebruik de knop met die naam op de pagina van een Windows-apparaat. De pc moet online zijn.
2. Kies het gebruikersprofiel. FleetWarden vraagt de agent welke profielen de pc heeft en selecteert de hoofdgebruiker (het laatst gebruikte echte account). Je ziet of de gebruiker is aangemeld, beheerder is, het type account, wanneer het profiel het laatst is gebruikt en een schatting van de grootte.
3. Kies het installatieprofiel, de computernaam (standaard de huidige naam) en eventueel een apparaatgroep.
4. Stel in wat wordt gekopieerd:
   - *OneDrive-mappen overslaan* (standaard aan): OneDrive zet deze bestanden terug als de gebruiker zich aanmeldt.
   - *Outlook-cache overslaan* (`.ost`, standaard aan): Outlook downloadt het postvak opnieuw.
   - *Lokaal account opnieuw maken*: alleen voor lokale accounts. Het account wordt opnieuw gemaakt met een eenmalig wachtwoord dat de gebruiker bij de eerste aanmelding moet wijzigen. *Beheerdersrechten terugzetten* zet het terug in Administrators als het daar lid van was.
   - *Maximale grootte* (standaard 100 GB) en *Deze mappen ook overslaan*: één pad per regel vanaf de profielmap, zoals `Downloads` of `AppData/Local/Spotify`; `*` en `?` zijn jokertekens.
5. *Profiel kopiëren en registreren* kopieert het profiel meteen (met een schaduwkopie, dus de gebruiker kan doorwerken) en registreert de machine voor haar volgende installatie.
6. Start de pc op vanaf een FleetWarden-medium. De installatie wacht tot de kopie klaar is (*Wacht op de profielback-up* onder *Installaties*) en begint dan vanzelf. Annuleer de profielmigratie om zonder te installeren.
7. Als de nieuwe Windows zich aanmeldt, zet de agent het profiel terug. Hij wacht zolang de gebruiker is aangemeld, de Windows-installatie nog niet klaar is, of de pc het account nog niet kent (nog niet aan het domein of Entra ID gekoppeld); de reden staat in de lijst.

**Registerinstellingen komen alleen terug bij domein- en Entra ID-accounts**, omdat die dezelfde identiteit (SID) houden. Een opnieuw gemaakt lokaal account krijgt een nieuwe SID; dan komen alleen de bestanden en AppData terug.

De lijst toont elke migratie van oude pc via de server naar de nieuwe pc, met de voortgang, wat is overgeslagen (alleen in de cloud, OneDrive, Outlook-cache, uitgesloten, te groot, vergrendeld) en hoe lang de kopie bewaard blijft. Acties: *Opnieuw kopiëren* na een mislukte of geannuleerde kopie, *Terugzetten op apparaat…* (bijvoorbeeld op een vervangende laptop), annuleren en verwijderen. Met het recht *security.keys* zie je het *Tijdelijk wachtwoord* van een opnieuw gemaakt lokaal account; elke keer inzien staat in het auditlog.

De kopie staat versleuteld op de server en wordt verwijderd 7 dagen na het terugzetten, 30 dagen na het kopiëren als niets hem terugzette, of als je de migratie annuleert of verwijdert.

## Beveiliging

- Media werken alleen via HTTPS. De client vertrouwt de ingebouwde publieke rootcertificaten en de eigen CA-certificaten van het medium, nooit de (lege) certificaatopslag van WinPE.
- De opstartsleutel opent per opstart een sessie. Hello-verzoeken zijn per adres begrensd. Bestanden (image, drivers, agent) worden alleen aan een goedgekeurde installatie gegeven.
- Een geregistreerde machine wordt herkend aan gegevens die de machine zelf doorgeeft, en die zijn niet geheim. **Bewaar opstartmedia goed en trek kwijtgeraakte media in.** Wie een medium en een geregistreerd serienummer heeft, kan de installatie van die machine krijgen, inclusief de domeinkoppeling. Zet *Geregistreerde machines installeren unattended* uit als dat risico te groot is.
- Het inschrijftoken is eenmalig, 7 dagen geldig, en wordt ingetrokken als de installatie wordt geannuleerd of verloopt.
- Het antwoordbestand, het installatiescript en het agent-installatiebestand worden na Setup verwijderd: door `SetupComplete.cmd`, en door een opstarttaak op machines waar Windows `SetupComplete.cmd` overslaat (OEM-productcodes).
- Elke stap staat in het auditlogboek (`osdeploy.*`).

## Problemen oplossen

| Wat je ziet | Oorzaak |
|---|---|
| "Geen netwerkverbinding" | WinPE heeft geen driver voor de netwerkkaart: voeg hem toe als WinPE-driver en bouw het medium opnieuw. |
| "Geen interne schijf gevonden" | Opslagdriver ontbreekt (Intel VMD/RST op veel nieuwe laptops): voeg hem toe als WinPE-driver, of zet de controller in het BIOS op AHCI. |
| "Dit opstartmedium is ingetrokken of verlopen" | Maak een nieuw medium. |
| Het medium start niet met Secure Boot | Gebruik een recente Windows-ISO; de opstartbestanden komen daar ongewijzigd uit. |
| Setup stopt bij OOBE | Controleer de taal in het profiel: de weergavetaal moet in het image zitten. |

De log van de client staat in WinPE op `X:\Windows\Temp\fleetwarden-pe.log`. Setup-logs staan op de geïnstalleerde machine in `C:\Windows\Panther\` en `C:\Windows\Temp\fleetwarden-deploy.log`.
