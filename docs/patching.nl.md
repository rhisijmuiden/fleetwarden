# Patchmanagement

*English: [patching.md](patching.md)*

FleetWarden installeert Windows-updates en apt-updates (Debian, Ubuntu,
Proxmox VE) in onderhoudsvensters die je per apparaatgroep instelt. Open
**Patchbeheer** in het menu.

## Zo werkt het

1. Maak een **patchbeleid** onder **Patchbeheer > Beleid** en koppel het aan
   een of meer groepen onder **Groepen** (groep bewerken, *Patchbeleid*).
   Apparaten in een groep zonder beleid worden niet automatisch gepatcht.
2. Online agents scannen op ontbrekende updates volgens het interval onder
   **Instellingen > Agentscans** (standaard elke 6 uur; een groep kan een
   eigen interval hebben), en direct na een taak. **Nu scannen** op het tabblad **Updates**
   van een apparaat scant meteen.
3. Als het venster opengaat, stuurt de server elk online apparaat één taak met
   de goedgekeurde updates. Apparaten die offline zijn krijgen hun updates in
   het volgende venster. Een venster mag over middernacht lopen en gebruikt de
   tijdzone van het beleid (of die van de server).
4. De agent vraagt eerst de ingelogde gebruiker als het beleid dat wil,
   installeert, en herstart volgens de herstartinstelling. De taak en het
   resultaat per update staan in de patchgeschiedenis van het apparaat en
   onder **Patchbeheer > Overzicht**.

## Goedkeuring

Elke update valt in een categorie: security, kritiek, cumulatief, definities,
functie-updates of overig. Drivers en firmware zijn geen patches: die lopen
via je eigen repository, zie [drivers.nl.md](drivers.nl.md). Op Linux is een update *security* als hij
uit een security-suite komt (bijvoorbeeld `trixie-security`); de rest is
*overig*.

Per categorie zegt het beleid:

- **Automatisch goedkeuren**, eventueel pas na een aantal dagen (vanaf de
  releasedatum, of vanaf het moment dat FleetWarden de update voor het eerst
  zag). Standaard wacht cumulatief 7 dagen en overig 3 dagen.
- **Handmatig goedkeuren**: pas geïnstalleerd nadat je hem goedkeurt.
- **Nooit installeren** (standaard voor functie-updates zoals een nieuwe
  Windows-versie).

Onder **Patchbeheer > Updates** zie je alle ontbrekende updates van je
apparaten. **Goedkeuren** of **Weigeren** geldt voor alle apparaten en gaat
altijd voor de categorieregel; **Volg beleid** haalt het besluit weg. Op het
tabblad **Updates** van een apparaat kun je ook updates selecteren en direct
installeren (buiten het venster), bijvoorbeeld een fix voor één machine.

### Patchgroepen: continu installeren, schema's en uitsluitingen

Elk patchbeleid is een patchgroep: de apparaatgroepen waaraan het is
gekoppeld volgen zijn regels. Naast de goedkeuring per categorie heeft een
beleid:

- **Schema**: het venster op gekozen weekdagen, of één keer per maand een
  aantal dagen na Patch Tuesday (de tweede dinsdag), bijvoorbeeld servers
  twee dagen na Patch Tuesday.
- **Continu installeren**: goedgekeurde updates van de soorten die je kiest
  (bijvoorbeeld definities en security-updates) installeren zodra een scan
  ze vindt, ook buiten het venster, op de achtergrond. **Updates die een
  herstart nodig hebben** wachten dan op het venster, installeren nu en
  herstarten bij de wekelijkse herstart (of in het volgende venster), of
  installeren en herstarten direct volgens de herstartregel van het beleid.
- **Wekelijkse herstart**: apparaten die op een herstart wachten, herstarten
  één keer per week op een vaste dag en tijd.
- **Uitsluitingen**: een deel van een titel, een KB-nummer of een pakketnaam
  (`*` en `?` zijn jokers). Een update die past wordt nooit automatisch
  goedgekeurd; hij installeert pas als je hem zelf goedkeurt.

### Testapparaten (optioneel)

Onder **Patchbeheer > Updates > Automatisch goedkeuren** zie je per
patchgroep wat die zelf goedkeurt, en kies je testapparaten (losse apparaten
of hele groepen). Ze zijn geen verplichting: alleen beleid met **Wachten op
testapparaten** aan gebruikt ze. Testapparaten krijgen de gekozen categorieën
zodra de categorieregel ze goedkeurt. De apparaten van een wachtend beleid
volgen pas als de update zonder fouten is geïnstalleerd op het ingestelde
aantal testapparaten, plus een wachttijd (standaard 24 uur). Mislukt een
update op een testapparaat, dan wordt hij tegengehouden, tenzij je *stoppen
bij fout* uitzet. Een update die geen testapparaat nodig heeft, wordt na de
terugvalperiode (standaard 7 dagen) goedgekeurd. Het tabblad **Updates** van
een apparaat toont een badge bij testapparaten.

### Scannen en gemiste vensters

Elk apparaat wordt gescand op updates, ook zonder patchbeleid; installeren
vraagt nog steeds een beleid. Een nieuw ingeschreven apparaat krijgt direct
een volledige scan (software, updates, beveiligingsstatus en BIOS), en
**Volledige scan** op een apparaat of in het bulkmenu doet hetzelfde later.
Was een apparaat offline tijdens zijn onderhoudsvenster, dan haalt FleetWarden
dat binnen 72 uur in (instelling op de pagina Automatisch goedkeuren) met de updates
die bij de start van het gemiste venster waren goedgekeurd. Drivers wachten
op het volgende gewone venster.

## Drivers en firmware

Een beleid zegt ook of apparaten in het venster de drivers en firmware uit de
[driver-repository](drivers.nl.md) installeren (**Drivers uit de repository
installeren**, standaard aan, en **Firmware (BIOS/UEFI) uit de repository
installeren**, standaard uit). Ze gebruiken hetzelfde venster, dezelfde pop-up
en dezelfde herstartinstellingen als de andere updates, in dezelfde taak.

## Herstarten en de gebruiker

- **Gebruiker kiest, herstart uiterlijk op de deadline** (standaard voor
  nieuw beleid): na de installatie kiest de gebruiker wanneer de computer
  herstart (over 1, 2, 4 of 8 uur, of zo laat mogelijk), of herstart meteen.
  *Maximaal uitstellen* (1 tot 72 uur, standaard 12) is de deadline: daarna
  herstart het apparaat hoe dan ook. *Waarschuwing* minuten voor de herstart
  (standaard 30) verschijnt een melding die de gebruiker kan wegklikken of
  kan gebruiken om uit te stellen (binnen de deadline). In de laatste
  *Aftelling* minuten (standaard 5) blijft rechtsonder een aftelling staan
  met alleen **Nu herstarten**. Het tray-menu biedt altijd **Nu herstarten**
  en **Herstarttijd wijzigen**. Zonder aangemelde gebruiker, of als de
  gebruiker zich afmeldt, herstart het apparaat meteen. De taak blijft open
  tot de herstart en toont de geplande tijd; een herstart van de agent houdt
  het plan vast. Agents ouder dan deze versie vragen met de oude
  uitstel-pop-up.

- **Gebruiker vragen, daarna herstarten**: de gebruiker mag de herstart
  uitstellen (maximaal *Aantal keer uitstellen*, telkens met *Uitstellen met*
  minuten); na de laatste keer herstart het apparaat toch.
- **Automatisch herstarten**: herstart direct na het installeren; een
  ingelogde Windows-gebruiker ziet eerst de pop-up met een aftelling.
- **Nooit herstarten**: het apparaat meldt *Herstart nodig* en je herstart het
  zelf.

Met **Eerst de ingelogde gebruiker vragen** toont Windows vóór het installeren
een pop-up rechtsonder, met dezelfde regels voor uitstellen. Bij een herstart
ziet een ingelogde gebruiker de pop-up altijd, ook als dit uit staat. Zonder
antwoord binnen de aftelling gaat de taak door. Zonder ingelogde gebruiker
(servers) start de taak meteen. De pop-up gebruikt je huisstijl (productnaam
en kleur) en de Windows-taal van de gebruiker (Engels of Nederlands).

De pop-up komt van de FleetWarden-trayapp (`FleetWardenTray.exe`), die de MSI
naast de agent installeert. Die start bij het inloggen, en de agent start hem
ook in open sessies zodra hij iets te vragen heeft. Er is geen extra runtime
nodig (.NET Framework 4.7.2 zit in Windows 10 en 11) en hij praat alleen via
een lokale named pipe met de agentservice.

### Wat de gebruiker ziet

Onder **Wat de gebruiker ziet** in het beleid (Windows, via de tray-app):

- **Gebruiker melden wat FleetWarden doet**: een korte melding rechtsonder
  als software via FleetWarden wordt geïnstalleerd of verwijderd, en als
  updates zonder voortgangsscherm worden geïnstalleerd. Hij sluit vanzelf.
- **Voortgangsscherm tijdens updates**: *Uit*, *Venster* (rechtsonder: de
  huidige update, een balk met percentage, fase en resterende tijd, en of er
  een herstart volgt) of *Volledig scherm* (hetzelfde, groot, met de stappen
  voorbereiden, downloaden, installeren en klaar). De gebruiker kan het
  volledige scherm verkleinen tot het venster en doorwerken.
- **Volledig scherm op slot**: *Nooit*, *Bij functie-updates*
  (Windows-upgrades), *Bij updates die een herstart nodig hebben* of *Bij
  elke updatetaak*. Een scherm op slot bedekt alle beeldschermen, blijft
  bovenop en kan niet worden gesloten tot de taak klaar is; het gaat van slot
  als de taak klaar of mislukt is, of als de agent stopt. Het is een
  mededeling, geen beveiliging: Ctrl+Alt+Del werkt nog.

Het percentage komt van Windows Update zelf (voortgang van downloaden en
installeren, elke seconde opgevraagd); tussen twee meldingen schuift de
balk op met een schatting, en de resterende tijd wordt berekend uit de
voortgang tot nu toe. De takengeschiedenis toont het percentage terwijl een
taak loopt. Deze instellingen volgen het beleid van de groep van het
apparaat; apparaten zonder patchbeleid krijgen geen activiteitsmeldingen.

## Windows Update

Met **Windows Update overnemen** aan (standaard) zet de agent de eigen
automatische installaties van Windows uit, zodat updates alleen in jouw
vensters komen. Zet je het uit, of haal je het beleid weg, dan krijgt Windows
de controle terug.

Krijgen apparaten ook updates via Intune (Windows Update for Business) of een
WSUS-server via GPO, kies dan één tool die de baas is: twee tools die allebei
updates installeren zitten elkaar in de weg. FleetWarden gebruikt de
updatebron waarvoor Windows is ingesteld (Microsoft Update of WSUS) en toont
die bij het apparaat.

### Overname-instellingen

**Updates > Overname-instellingen** (module Windows Update) bevat de
instellingen voor elk Windows-apparaat in een groep met een patchbeleid:

| Instelling | Wat de agent doet |
| --- | --- |
| Ook andere Microsoft-producten bijwerken | Registreert de Microsoft Update-service, zodat ook updates voor Office (MSI), .NET, Visual C++ en SQL Server-tools verschijnen. Wordt weer verwijderd bij uitzetten, als FleetWarden hem registreerde. |
| Windows Update verbergen voor gebruikers | Zet `SetDisableUXWUAccess`: gebruikers kunnen in Instellingen niet zoeken naar, installeren of pauzeren. |
| Apparaten op één versie houden | Zet `TargetReleaseVersion`, `ProductVersion` en `TargetReleaseVersionInfo` (bijvoorbeeld Windows 11 24H2). Functie-updates hebben daarnaast goedkeuring in het beleid nodig. |
| Conflicten: melden | Toont WSUS, Intune, uitstelbeleid en automatische installatie via Groepsbeleid op het tabblad Apparaten. |
| Conflicten: overrulen | Zet `UseWUServer` op 0 en verwijdert uitstel- en pauzebeleid van Windows Update for Business. Intune-beleid wordt alleen gemeld. |

De agent onthoudt elke waarde die hij vervangt (in
`HKLM\SOFTWARE\FleetWarden`, waarde `WindowsUpdateSettings`) en zet die terug
als een instelling uit gaat, het beleid wordt weggehaald of de module Windows
Update uit gaat. Hij past de instellingen opnieuw toe voor elke scan, omdat
Groepsbeleid zijn eigen waarden kan terugschrijven.

### Tabblad Apparaten

**Updates > Apparaten** toont elk apparaat met Windows-versie en build, de
updatebron, conflicten, het aantal ontbrekende kritieke, beveiligings- en
overige updates, de status en de laatste scan. Klap een rij open om per
update te zien of hij goedgekeurd is, goedgekeurd vanaf een datum, wacht op
goedkeuring of is afgewezen, en om opnieuw te scannen.

### Noodstop

**Noodstop** bovenaan de Updates-pagina stopt alle update-installaties voor 1
tot 35 dagen (standaard 7), bijvoorbeeld als een cumulatieve update problemen
geeft:

- er starten geen updatetaken, niet in het venster, niet met de hand, niet
  via self-service en niet via het oplossen van kwetsbaarheden; een taak die
  op de gebruiker wacht installeert niet;
- de eigen updates van Windows worden ook gepauzeerd (dezelfde pauze als in
  Instellingen), ook op apparaten die FleetWarden niet overneemt;
- scans gaan door.

**Updates hervatten** beëindigt hem eerder; hij stopt vanzelf op de gekozen datum.

### Servercache

Standaard downloadt elk apparaat zijn updatebestanden bij Microsoft. Onder
**Updates > Servercache** kun je in plaats daarvan **Servercache** kiezen: de
beheerserver downloadt elke goedgekeurde update één keer en apparaten (en
distributieservers) halen de bestanden daar op.

- Apparaten melden bij elke scan de downloadlinks van hun ontbrekende
  updates. De server haalt alleen bestanden van goedgekeurde updates op, en
  alleen van downloadservers van Microsoft; elk bestand wordt gecontroleerd
  tegen zijn SHA-1 van Microsoft.
- **Vooraf ophalen** (0-72 uur, standaard 24) zet updates die binnen die tijd
  goedgekeurd worden alvast in de cache, zodat ze klaarstaan als het
  onderhoudsvenster opent.
- Een mislukte download wordt 3 keer opnieuw geprobeerd en daarna als
  mislukt gemarkeerd; **Mislukte opnieuw** zet ze weer in de wachtrij.
- **Maximale grootte** (standaard 200 GB) en **Verwijderen na** (standaard
  30 dagen) houden de cache in toom; bestanden die een apparaat nog nodig
  heeft, worden nooit verwijderd. **Downloadlimiet** begrenst de bandbreedte
  naar Microsoft.
- Op het apparaat downloadt de agent de bestanden (van zijn distributieserver
  als hij die heeft, anders van de beheerserver), controleert de SHA-256 en
  geeft ze met `CopyToCache` aan Windows Update; Windows installeert daarna
  zoals gewoonlijk. Updates waarvan de bestanden niet (allemaal) in de cache
  staan, komen van Microsoft, tenzij **Alleen uit de cache** aan staat: dan
  wachten ze en meldt de taak ze als mislukt met "nog niet in de cache".
- De cache staat in de datamap (`wucache`) en zit niet in de back-ups.

Sommige updates (bijvoorbeeld delen van checkpoint-cumulatieve updates)
publiceren geen downloadlinks; die komen altijd van Microsoft, of wachten als
**Alleen uit de cache** aan staat.

### Offline scannen (wsusscn2.cab)

Apparaten zonder internet kunnen Microsoft niet vragen welke updates ze
missen. Onder **Updates > Servercache > Offline scannen** scannen ze in plaats
daarvan met Microsofts offline scancatalogus, *wsusscn2.cab*:

- **Als terugval**: apparaten scannen online, en met de catalogus als
  Microsoft niet antwoordt.
- **Altijd offline**: elk apparaat scant alleen met de catalogus.
- **Altijd offline voor deze groepen**: alleen apparaten in de gekozen groepen
  (bijvoorbeeld een productienetwerk zonder internet).

Apparaten die altijd offline scannen hebben de servercache als updatebron
nodig, omdat ze ook niet bij Microsoft kunnen downloaden: anders kun je de
instellingen niet opslaan. De server haalt de catalogus (ongeveer 700 MB) bij
Microsoft op zodra je het aanzet, kijkt elke 12 uur of er een nieuwe is (**Nu
controleren** doet dat direct) en bewaart hem in de updatecache;
distributieservers kopiëren hem. De agent haalt een nieuwe catalogus één keer
op, bij een distributieserver of de server, en meldt hem aan bij Windows
Update, dat voor het scannen de handtekening van Microsoft controleert. Het
tabblad **Apparaten** toont *Offline catalogus* als bron van zulke scans.

De catalogus bevat alleen beveiligingsupdates en cumulatieve updates: geen
functie-updates, drivers, Defender-definities of andere Microsoft-producten.
Gaat offline scannen uit, dan verwijderen de server en de agents de catalogus.

Cumulatieve updates voor Windows en .NET zijn bundels. De catalogus beschrijft
hun bestanden niet, dus Windows Update kan ze niet uit de cache nemen
(`CopyToCache` geeft 0x80248007). Op apparaten die niet bij Microsoft mogen
downloaden (alleen cache, of altijd offline) voegt de agent de gecachte
`.cab`- en `.msu`-pakketten van die update dan zelf toe met
`dism /Online /Add-Package` en vraagt om een herstart als DISM die wil.
Apparaten met internet halen zulke updates nog steeds bij Microsoft.

## Debian, Ubuntu en Proxmox VE

De agent draait `apt-get update` en simuleert `apt-get dist-upgrade` om
ontbrekende updates te vinden, zodat de lijst klopt met wat Proxmox aanraadt
(nooit een kale `apt upgrade`). Een taak werkt precies de goedgekeurde
pakketten bij; apt haalt nieuwe afhankelijkheden zelf op. De eigen pakketten
van FleetWarden laat hij over aan de agent- en serverupdater. Een herstart is
nodig als `/run/reboot-required` bestaat of als er een nieuwere kernel
geïnstalleerd is dan de draaiende.

**Proxmox VE-clusters** worden node voor node gepatcht: de volgende node van
hetzelfde cluster start pas als de taak van de vorige node (inclusief de
herstart) klaar is. Geef Proxmox-nodes een eigen groep en beleid, bijvoorbeeld
met een nachtvenster en *Automatisch herstarten*, en zorg dat HA of een
migratieplan de VM's opvangt tijdens de herstart.

## Rechten

- **Patchbeleid beheren**: beheerders.
- **Updates goedkeuren of weigeren**: beheerders en technici.
- **Nu scannen / Nu installeren** op een apparaat: iedereen die apparaten mag
  beheren.
