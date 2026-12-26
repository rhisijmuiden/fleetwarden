# Endherd

**Zelf-gehoste, agent-based endpoint management voor Windows en Linux.**

[English](README.md)

> **Nieuwe naam:** FleetWarden heet nu **Endherd** ("Herd your endpoints"). De
> repository, pakketten, installatiepaden en schermafbeeldingen gebruiken nog
> `fleetwarden` totdat de hernoeming klaar is.

Endherd is een gratis, source-available alternatief voor tools als Action1
en ManageEngine Endpoint Central. Het draait volledig op je eigen Debian 13
server en beheert Windows-werkplekken, Windows-servers, Debian-machines en
Proxmox VE-nodes via een lichte agent.

**Website:** [rhisijmuiden.github.io/fleetwarden/nl](https://rhisijmuiden.github.io/fleetwarden/nl/), een overzicht met schermafbeeldingen, status en roadmap.

<p align="center"><img src="site/assets/img/hero-nl.webp" alt="Endherd-dashboard in het nieuwe Pulse-thema" width="900"></p>

> **Status:** versie **1.0.0** staat sinds 9 november 2026 op het productiekanaal,
> getest met 2.000 gesimuleerde agents ([loadtest](docs/load-test.nl.md),
> [securityreview](docs/hardening.nl.md)). Nieuw werk komt eerst op het
> **testkanaal** als `1.1.0-test.N`-builds; zie [CHANGELOG.nl.md](CHANGELOG.nl.md).

## Functies

- **Inventaris**: hardware, software, schijven, ingelogde gebruikers, garantie
  en eigenaar; apparaatgroepen en rollen die tot groepen beperkt zijn
- **Patchbeheer**: Windows Update en Debian/Proxmox (apt) met beleid,
  goedkeuringen, onderhoudsvensters en meldingen aan gebruikers met uitstel
- **Drivers en firmware** van Windows Update, Dell, HP, Lenovo en fwupd, via je
  eigen goedgekeurde repository
- **Software uitrollen** uit winget en je eigen MSI/EXE/DEB-pakketten,
  verwijderen en browsers geforceerd bijwerken
- **Configuratiebeheer**: browserbeleid, schijf- en printerkoppelingen,
  register, firewall, energie en andere Windows-instellingen, scripts
- **Overnemen op afstand** in de browser, een terminal op afstand en beheer
  zonder overname (processen, services, logboeken, bestanden)
- **Beveiligingsstatus** (BitLocker-sleutels, Defender, firewall, lokale
  beheerders) en **kwetsbaarheden** (CVE's uit NVD, CISA KEV, Microsoft en
  Debian) met uitrol van de oplossing
- **Energiebeheer**: Wake-on-LAN, geplande herstarts en afsluiten
- **Selfservice** vanuit de tray-app: softwarecatalogus, updates, hulpvragen
- **Rapporten, meldingen en assetbeheer** (licenties, garantie)
- **Secure gateway** voor agents op internet, inloggen met **Entra ID**,
  **backups** (FTP, FTPS, SCP, OneDrive; volledig en incrementeel) met herstel
- Server en agents **bijwerken vanuit de UI** met een productie- en een
  testkanaal
- Engelse en Nederlandse interface, volledig white-label (logo, kleuren)

### Laatste wijzigingen (testkanaal)

- AI-assistenten via de ingebouwde MCP-server (tokens, OAuth voor claude.ai, auditlog)
- Installatie in één regel voor Debian 13, een Proxmox LXC-template en een appliance-installer-ISO (Debian 13 met FleetWarden, instellingen gevraagd tijdens de installatie)
- Agentupdates door een van de vijf nieuwste versies goed te keuren
- Chatten met de aangemelde gebruiker en onbeheerde overname
- Tickets vanuit de tray-app en koppelingen met servicedesks
- Locaties met subnets en satellietservers voor nevenvestigingen (doorsturen, cache, roaming)
- Directe WebRTC-verbinding voor overnamesessies

### Schermafbeeldingen

| | | |
|---|---|---|
| <img src="site/assets/img/terminal.webp" alt="Terminal op afstand" width="400"> | <img src="site/assets/img/manage.webp" alt="Beheren zonder overname" width="400"> | <img src="site/assets/img/vulnerabilities.webp" alt="Kwetsbaarheden (CVE's)" width="400"> |
| Terminal op afstand | Beheren zonder overname | Kwetsbaarheden (CVE's) |
| <img src="site/assets/img/drivers.webp" alt="Drivers en firmware" width="400"> | <img src="site/assets/img/power.webp" alt="Energieschema's" width="400"> | <img src="site/assets/img/assets.webp" alt="Assetbeheer" width="400"> |
| Drivers en firmware | Energieschema's | Assetbeheer |
| <img src="site/assets/img/integrations.webp" alt="Servicedeskkoppelingen" width="400"> | <img src="site/assets/img/mcp.webp" alt="AI-assistenten (MCP)" width="400"> | <img src="site/assets/img/agent-updates.webp" alt="Agentupdates via goedkeuring" width="400"> |
| Servicedeskkoppelingen | AI-assistenten (MCP) | Agentupdates via goedkeuring |

## Roadmap

In aanbouw of ontworpen. Elk onderdeel wordt een module die je aan of uit kunt
zetten.

| Status | Wat |
|---|---|
| In aanbouw | **Modulair Endherd**: zet elk onderdeel aan of uit; menu's, agenttaken en achtergrondtaken volgen |
| In aanbouw | **Beveiliging**: tweede securityreview, optionele tweestapsverificatie die een beheerder kan verplichten |
| In aanbouw | **Browserbeheer**: beleid, extensies en instellingen voor Edge en Chrome |
| In aanbouw | **Apparaatbeheer**: BIOS-wachtwoorden per groep (geen, uniek, gedeeld) op Dell, HP en Lenovo, vergrendelen/openen, BIOS-instellingen en flashen |
| In aanbouw | **Endpoint Management-beleid**: wizards die doelen zoals BitLocker of hardening omzetten in beleid |
| In aanbouw | **OS-installatie**: Windows en Windows Server vanaf een WinPE-ISO met profielen en goedkeuring |
| Ontworpen | **Windows Update overnemen** van WSUS/Intune, pauzeren per groep, servercache per locatie |
| Ontworpen | **Softwaresjablonen en Microsoft 365** Apps via de Office Deployment Tool |
| Ontworpen | **macOS**: eerst een ondertekende agent, later ingebouwde MDM |
| Ontworpen | **Windows Server**: rollen en onderdelen, bewaakte services, serverbeleid, onderhoudsvensters |
| In aanbouw | **Pulse**: een fris standaardthema (de afbeelding hierboven); IJmond360 blijft beschikbaar |


## Vereisten

- Debian 13 (amd64) met 4 vCPU en 8 GB RAM voor tot 1.000 endpoints (zie
  [dimensionering](docs/load-test.nl.md#dimensionering))
- Een reverse proxy met TLS (Zoraxy, nginx, Caddy, Traefik, ...)
- Agents: Windows 10/11 en Windows Server 2016 of nieuwer; Debian,
  Ubuntu en Proxmox VE

## Installatie

Op een kale Debian 13 (amd64) virtuele machine of fysieke server:

```sh
curl -fsSL https://raw.githubusercontent.com/rhisijmuiden/fleetwarden/main/installer/install.sh | sudo bash
```

Met `-s -- --channel test` installeer je de nieuwste testversie. Op Proxmox kun
je ook het kant-en-klare LXC-containertemplate downloaden via **CT Templates >
Download from URL**. Beide staan beschreven in [docs/install.nl.md](docs/install.nl.md). Zet de server
daarna achter je reverse proxy, zie [docs/reverse-proxy.nl.md](docs/reverse-proxy.nl.md).

De installer toont een eenmalig wachtwoord voor het account `admin`; bij de
eerste login kies je je eigen wachtwoord. Kwijt? Voer
`sudo fleetwarden-server reset-admin` uit.

## Documentatie

- Installatie (appliance-ISO, install.sh en Proxmox LXC-template): [docs/install.nl.md](docs/install.nl.md)
- Modules (onderdelen van FleetWarden aan of uit zetten): [docs/modules.nl.md](docs/modules.nl.md)
- Reverse proxy: [docs/reverse-proxy.nl.md](docs/reverse-proxy.nl.md)
- Beveiliging en checklist voor hardening: [docs/hardening.nl.md](docs/hardening.nl.md)
- Optioneel inloggen met Microsoft Entra ID: [docs/entra-sso.nl.md](docs/entra-sso.nl.md)
- Updates en kanalen: [docs/updates.nl.md](docs/updates.nl.md)
- Appliance (OS-updates en CVE's van de server zelf): [docs/appliance.nl.md](docs/appliance.nl.md)
- Backup en herstel: [docs/backup.nl.md](docs/backup.nl.md)
- Agents, Add client en inschrijven: [docs/agents.nl.md](docs/agents.nl.md)
- Apparaatgroepen (vast en dynamisch), filters in de lijst met endpoints en bulkacties: [docs/groups.nl.md](docs/groups.nl.md)
- Patchbeheer: [docs/patching.nl.md](docs/patching.nl.md)
- Drivers en firmware (eigen repository): [docs/drivers.nl.md](docs/drivers.nl.md)
- Configuraties (beleid, koppelingen, Windows-instellingen, scripts): [docs/configurations.nl.md](docs/configurations.nl.md)
- Browsers (Edge- en Chrome-policies): [docs/browsers.nl.md](docs/browsers.nl.md)
- Beveiligingsstatus en BitLocker-herstelsleutels: [docs/security.nl.md](docs/security.nl.md)
- Apparaatbeheer (BIOS-wachtwoorden): [docs/device-management.nl.md](docs/device-management.nl.md)
- Kwetsbaarheden (CVE's): [docs/vulnerabilities.nl.md](docs/vulnerabilities.nl.md)
- Software uitrollen: [docs/software.nl.md](docs/software.nl.md)
- Selfservice vanuit de tray-app: [docs/selfservice.nl.md](docs/selfservice.nl.md)
- Overnemen op afstand en terminal: [docs/remote.nl.md](docs/remote.nl.md)
- Energiebeheer (Wake-on-LAN, geplande herstarts en afsluiten): [docs/power.nl.md](docs/power.nl.md)
- Beheer zonder overname (processen, services, logboeken, bestanden): [docs/manage.nl.md](docs/manage.nl.md)
- Rapporten en geplande rapportmails: [docs/reports.nl.md](docs/reports.nl.md)
- Meldingen: [docs/alerts.nl.md](docs/alerts.nl.md)
- Assetbeheer (eigenaar, locatie, garantie, softwarelicenties): [docs/assets.nl.md](docs/assets.nl.md)
- Secure gateway in de DMZ voor agents buiten het netwerk: [docs/gateway.nl.md](docs/gateway.nl.md)
- Koppelingen met servicedesks (TOPdesk, Freshservice, Jira Service Management, ServiceNow, Zendesk, HaloITSM, Zammad, GLPI) en eigen API's: [docs/integrations.nl.md](docs/integrations.nl.md)
- AI-assistenten zoals Claude via de ingebouwde MCP-server: [docs/mcp.nl.md](docs/mcp.nl.md)
- Locaties en satellietservers op vestigingen (aanspreekpunt en cache voor installatiebestanden, drivers en agent-updates): [docs/distribution.nl.md](docs/distribution.nl.md)
- Belastingtest en dimensionering: [docs/load-test.nl.md](docs/load-test.nl.md)
- Wat is er veranderd: [CHANGELOG.nl.md](CHANGELOG.nl.md)

## Ontwikkeling

Zie [CONTRIBUTING.md](CONTRIBUTING.md) (Engels) voor het branchmodel (`test`
en `main`), CI en lokale ontwikkeling.

## Licentie

Endherd valt onder de **GNU AGPL v3.0 met de Commons Clause**. Je mag het
gratis gebruiken, aanpassen en zelf hosten, ook binnen je bedrijf. Wijzigingen
moeten onder dezelfde voorwaarden open blijven. Je mag Endherd **niet**
verkopen of er een betaald product of betaalde dienst mee aanbieden. Zie
[LICENSE](LICENSE).
