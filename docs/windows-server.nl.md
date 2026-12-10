# Windows Server

English version: [windows-server.md](windows-server.md).

De module **Windows Server** (Beheer > Modules) voegt een pagina **Servers**
toe en een tabblad **Server** bij elk apparaat dat Windows Server als
besturingssysteem meldt (Windows Server 2016, 2019, 2022 en 2025, ook Server
Core). Hij gebruikt de gewone Windows-agent; er wordt niets extra
geïnstalleerd.

## Wat je ziet

- **Servers** toont elke Windows Server met editie en build, de
  geïnstalleerde rollen, of Windows op een herstart wacht, de status van de
  bewaakte services en wanneer hij voor het laatst is gestart. De tegels
  filteren op servers die wachten op een herstart, servers waarvan een
  bewaakte service eruit ligt en servers zonder status. Zoeken werkt op naam,
  domein en rol.
- Het tabblad **Server** toont hetzelfde voor één server, de volledige lijst
  rollen, rolservices en onderdelen (wat `Get-WindowsFeature` teruggeeft), de
  bewaakte services en de wijzigingen vanuit FleetWarden.

De agent stuurt de status na elke inventarisatie, na elke wijziging en als je
op **Vernieuwen** drukt. Een herstart staat open als Component Based
Servicing of Windows Update erom vraagt, als bestanden bij de volgende start
worden vervangen of als de computer een nieuwe naam heeft.

## Rollen en onderdelen installeren en verwijderen

Selecteer rollen of onderdelen op het tabblad Server en kies **Installeren**
of **Verwijderen**. De agent voert `Install-WindowsFeature` of
`Uninstall-WindowsFeature` uit:

- **Beheerhulpprogramma's meenemen** voegt de consoles en PowerShell-modules
  van een rol toe (`-IncludeManagementTools`). Standaard aan.
- **Herstarten als het nodig is** laat Windows de server direct herstarten
  (`-Restart`). Standaard uit: de server staat dan op *Herstart nodig* tot jij
  hem herstart, bijvoorbeeld met een energieschema in het onderhoudsvenster.

Per server loopt één wijziging tegelijk. Een server die offline is krijgt de
wijziging zodra hij verbinding maakt; een wijziging die langer dan een dag
wacht of langer dan drie uur loopt, wordt als mislukt gemarkeerd. Elke
wijziging staat in het auditlogboek (`server.features.install`,
`server.features.remove`).

Benodigd recht: *devices.manage* (beheerder, technicus).

## Bewaakte services

Voeg services toe met hun servicenaam (`NTDS`, `DNS`, `DHCPServer`, `W3SVC`,
`Spooler`, `vmms`; `sc query` toont de namen). De agent controleert ze elke
minuut:

- Met **Automatisch herstarten** aan wordt een gestopte service opnieuw
  gestart. Na drie mislukte starts op rij wacht de agent tot de service weer
  draait.
- Staat het uit, dan wordt een stop alleen gemeld.
- Een uitgeschakelde service wordt nooit gestart; de stop wordt één keer
  gemeld.

De ingebouwde meldingsregel **Watched service down** (Meldingen > Regels) opent
één melding per service die gestopt is, niet kon starten of niet
geïnstalleerd is, en sluit die zodra de service weer draait. Starts, stops en
fouten staan in het auditlogboek (`server.service.*`).

## Serverpolicies

Serverinstellingen zijn policies in Endpoint Management: kies *Servers* als
soort apparaat, of begin met *Windows Server-baseline*. De bouwsteen
*Serverhardening* (SMB-ondertekening, alleen NTLMv2, geen anonieme toegang,
geen oude TLS, Extern bureaublad met NLA, Print Spooler uit) staat alleen
daar en vraagt deze module. Zie docs/endpoint-management.nl.md.

## OS-installatie

Zodra de OS-installatiemodule beschikbaar is, kan die rollen op een nieuwe
server zetten: zodra de
agent is ingeschreven en zijn eerste inventarisatie heeft gestuurd, zet de
server de rollen uit het installatieprofiel klaar als gewone wijziging
(aangevraagd door *system*, met beheerhulpprogramma's).

## De module uitzetten

De pagina Servers en het tabblad Server verdwijnen, de API antwoordt 404 en
agents bewaken geen services meer. Rapporten, bewaakte services en de
wijzigingsgeschiedenis blijven bewaard en komen terug als de module weer aan
gaat.
