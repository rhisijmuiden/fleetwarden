# Installatie

Engelse versie: [install.md](install.md).

FleetWarden draait op Debian 13 (trixie, amd64). Je kunt het op drie manieren
opzetten:

| | Appliance-ISO | `install.sh` | Proxmox LXC-template |
|---|---|---|---|
| Waar | Lege virtuele machine of fysieke server | Elke Debian 13: virtuele machine, fysieke server of bestaande container | Proxmox VE |
| Wat je doet | ISO opstarten, vragen beantwoorden | Eén commando uitvoeren | Template downloaden, container aanmaken |
| Luistert op | `0.0.0.0:8080` of `127.0.0.1:8080` (wordt gevraagd) | `127.0.0.1:8080` (te kiezen met `--listen`) | `0.0.0.0:8080` |

Alle drie installeren hetzelfde serverpakket, PostgreSQL en de updater, dus
updates, back-ups en wisselen van kanaal onder **Over** werken hetzelfde.

Afmetingen (uit [load-test.nl.md](load-test.nl.md#dimensionering)): tot 250
apparaten 2 vCPU, 4 GB geheugen, 40 GB schijf; tot 1.000 apparaten 4 vCPU,
8 GB geheugen, 80 GB schijf. Schijfruimte gaat vooral naar geüploade software,
driverpakketten en lokale back-ups. De installer waarschuwt onder 2 GB geheugen
of 10 GB vrije schijfruimte.

## Appliance-ISO: Debian 13 met FleetWarden

Een opstartbare installer (ongeveer 1 GB) die Debian 13 en FleetWarden in één
keer installeert. Hij stelt de Debian-vragen en de FleetWarden-instellingen,
heeft tijdens de installatie geen internet nodig, en na de eerste start is de
machine een kant-en-klare FleetWarden-server. Start op BIOS en UEFI, vanaf een
virtuele cd (Proxmox, Hyper-V, VMware) of een USB-stick (schrijf hem met Rufus
in DD-modus, balenaEtcher of `dd`).

### Downloaden

| Kanaal | ISO |
|---|---|
| Productie | `https://github.com/rhisijmuiden/fleetwarden/releases/latest/download/fleetwarden-debian-13-appliance_amd64.iso` (vanaf de volgende productierelease) |
| Test | `https://github.com/rhisijmuiden/fleetwarden/releases/download/appliance-test/fleetwarden-debian-13-appliance_amd64.iso` |

De SHA256-controlesom staat in `SHA256SUMS` van de release (productie) of in
`fleetwarden-debian-13-appliance_amd64.iso.sha256` (test). In Proxmox:
**local > ISO Images > Download from URL**, plak de URL en de controlesom
(SHA-256).

### Installeren

1. Maak een virtuele machine (2 vCPU, 4 GB geheugen, 40 GB schijf of meer; in
   Proxmox: OS-type Linux 6.x, VirtIO-schijf en -netwerk, vink **QEMU Agent**
   aan) en start hem vanaf de ISO.
2. Kies **Install FleetWarden appliance** (grafisch of tekstmodus), of
   **... with a static IP address** als het netwerk geen DHCP heeft.
3. De Debian-installer vraagt: taal, land, toetsenbord, hostnaam, domein,
   rootwachtwoord, een persoonlijk account, tijdzone en de schijf. Kies je
   Nederlands als taal, dan zijn ook de FleetWarden-vragen in het Nederlands.
4. Daarna vraagt het scherm **FleetWarden-instellingen**:

   | Vraag | Standaard |
   |---|---|
   | Wachtwoord voor `admin` (twee keer) | leeg: er wordt een eenmalig wachtwoord gemaakt |
   | E-mailadres van de beheerder | leeg |
   | Hoe de webinterface bereikbaar is | direct op poort 8080 |
   | IP-adres van de reverse proxy | leeg |
   | Publiek adres, bijv. `https://fleet.example.com` | leeg |
   | Updatekanaal | het kanaal van de ISO |
   | SMTP nu instellen? (server, beveiliging, poort, gebruiker, wachtwoord, afzender) | nee |

   Ongeldige antwoorden worden opnieuw gevraagd; met **Terug** ga je naar de
   vorige vraag.
5. Bevestig **Wijzigingen naar schijf schrijven?**. De gekozen schijf wordt
   gewist.
6. De installatie kopieert Debian en alle FleetWarden-pakketten van de ISO en
   herstart. De eerste start duurt ongeveer een minuut (database, sleutels,
   beheerdersaccount, jouw instellingen). Daarna staat op de console alleen:

   ```
     URL:       http://192.168.1.50:8080
     Username:  admin
   ```

   Zonder zelf gekozen wachtwoord zegt een derde regel waar het eenmalige
   wachtwoord staat (`cat /var/lib/fleetwarden/initial-admin-password` als root).

Goed om te weten:

- De antwoorden staan tot de eerste geslaagde start in een bestand dat alleen
  root kan lezen en worden na het toepassen gewist (shred); wachtwoorden blijven niet
  achter in de installerlogs. Het SMTP-wachtwoord wordt versleuteld opgeslagen,
  net als via de webinterface.
- Debian-updates komen van `deb.debian.org` en `security.debian.org` via
  HTTPS. De eerste start installeert de Debian-updates die sinds het bouwen
  van de ISO zijn verschenen, als internet bereikbaar is. unattended-upgrades
  is niet geïnstalleerd, omdat twee apt-processen elkaar blokkeren: houd het
  systeem bij onder **Beheer > Serversysteem** ([appliance.nl.md](appliance.nl.md)) of met
  `apt update && apt full-upgrade`.
- Het geïnstalleerde systeem is een gewone Debian 13: SSH met het persoonlijke
  account (`su -` voor root), en alles onder [Eerste aanmelding](#eerste-aanmelding)
  geldt ook hier.
- Log van de eerste start: `/var/log/fleetwarden-firstboot.log` (alleen root).
  Lukt het toepassen van een instelling niet, dan start de server toch, met
  een eenmalig wachtwoord; stel het dan in via de webinterface.
- **Expert install** onder **Advanced options** stelt alle Debian-vragen
  (partitioneren, LVM, mirror, ...). Bij een geautomatiseerde installatie kun
  je de FleetWarden-vragen in een preseed-bestand beantwoorden
  (`fleetwarden/admin_password`, `fleetwarden/public_url`, ..., zie
  `packaging/appliance/fleetwarden.templates`).

## Debian 13 VM of fysieke server: install.sh

Begin met een schone Debian 13 (de "standaard systeemhulpmiddelen" zijn genoeg,
geen desktop). Als root of met sudo:

```sh
curl -fsSL https://raw.githubusercontent.com/rhisijmuiden/fleetwarden/main/installer/install.sh | sudo bash
```

Testkanaal in plaats van productie:

```sh
curl -fsSL https://raw.githubusercontent.com/rhisijmuiden/fleetwarden/test/installer/install.sh | sudo bash -s -- --channel test
```

De installer meldt of hij op een virtuele machine, een fysieke machine of een
container draait, waarschuwt als geheugen of schijf onder het advies zit,
installeert PostgreSQL en het nieuwste serverpakket van het kanaal, en toont
aan het eind de URL, de gebruikersnaam `admin` en een gegenereerd eenmalig
wachtwoord (zie [Eerste aanmelding](#eerste-aanmelding)).

Opties:

| Optie | Betekenis |
|---|---|
| `--channel production\|test` | Releasekanaal (standaard `production`) |
| `--listen 0.0.0.0:8080` | Luister op alle netwerkkaarten. Gebruik dit als de reverse proxy op een andere machine draait (standaard `127.0.0.1:8080`) |
| `--trusted-proxies 192.168.1.10` | IP's of CIDR's van je reverse proxy, gescheiden door komma's, zodat het echte IP van de gebruiker gelogd wordt |
| `--deb PAD` | Een gedownload pakket installeren in plaats van de nieuwste release |
| `--yes` | Niet om bevestiging vragen |

De installer nogmaals draaien op een geïnstalleerde server kan geen kwaad: de
database en configuratie blijven staan, alleen `--listen` / `--trusted-proxies`
worden toegepast.

Voorbeeld met Zoraxy op 192.168.1.10:

```sh
curl -fsSL https://raw.githubusercontent.com/rhisijmuiden/fleetwarden/main/installer/install.sh \
  | sudo bash -s -- --listen 0.0.0.0:8080 --trusted-proxies 192.168.1.10 --yes
```

Zet de server daarna achter je reverse proxy: [reverse-proxy.nl.md](reverse-proxy.nl.md).

## Proxmox: LXC-containertemplate

Het template is een Debian 13-container met PostgreSQL en FleetWarden klaar
voor gebruik. Er zit niets unieks in: SSH-sleutels, de database, het
databasewachtwoord en het admin-account worden bij de eerste start van elke
container aangemaakt.

### Download-URL

| Kanaal | URL |
|---|---|
| Test | `https://github.com/rhisijmuiden/fleetwarden/releases/download/lxc-test/fleetwarden-debian-13-lxc_amd64.tar.zst` |
| Productie | `https://github.com/rhisijmuiden/fleetwarden/releases/latest/download/fleetwarden-debian-13-lxc_amd64.tar.zst` |

Deze URL's wijzen altijd naar de nieuwste build. Elke release bevat het
template ook onder zijn eigen versie (`releases/download/v<versie>/...`).

### 1. Template in Proxmox downloaden

1. Kies in de Proxmox-webinterface je node en daarna een opslag voor
   containertemplates (meestal **local**).
2. Open **CT Templates** en klik op **Download from URL**.
3. Plak de URL uit de tabel en klik op **Query URL**.
4. Geef het bestand eventueel een naam met de versie, bijvoorbeeld
   `fleetwarden-1.1.0-debian-13_amd64.tar.zst` (moet eindigen op `.tar.zst`).
5. Klik op **Download**.

Of vanuit de Proxmox-shell:

```sh
wget -O /var/lib/vz/template/cache/fleetwarden-debian-13-lxc_amd64.tar.zst \
  https://github.com/rhisijmuiden/fleetwarden/releases/download/lxc-test/fleetwarden-debian-13-lxc_amd64.tar.zst
```

### 2. Container aanmaken

Klik op **Create CT** (rechtsboven):

- **General**: hostnaam (bijvoorbeeld `fleetwarden`), een rootwachtwoord en/of
  SSH-sleutel. Laat **Unprivileged container** en **Nesting** aangevinkt (standaard).
- **Template**: de opslag uit stap 1 en het FleetWarden-template.
- **Disks**: 40 GB (80 GB voor 1.000 apparaten).
- **CPU**: 2 cores (4 voor 1.000 apparaten). **Memory**: 4096 MB (8192 MB voor
  1.000 apparaten), swap 512 MB.
- **Network**: je bridge, IPv4 DHCP of een vast adres. Een vast adres (of een
  DHCP-reservering) is het makkelijkst voor de reverse proxy.
- **DNS**: instellingen van de host gebruiken, of je DNS-server invullen.
- **Confirm**: vink **Start after created** aan.

Of vanuit de Proxmox-shell:

```sh
pct create 120 local:vztmpl/fleetwarden-debian-13-lxc_amd64.tar.zst \
  --hostname fleetwarden --cores 2 --memory 4096 --swap 512 \
  --rootfs local-lvm:40 --net0 name=eth0,bridge=vmbr0,ip=dhcp \
  --unprivileged 1 --features nesting=1 --onboot 1 --password 'kies-een-rootwachtwoord' --start 1
```

### 3. Eerste start

De eerste start duurt ongeveer een minuut. Daarna toont de **Console** van de
container alleen:

```
  URL:       http://192.168.1.50:8080
  Username:  admin
  Password:  log in as root and run: cat /var/lib/fleetwarden/initial-admin-password
```

Het wachtwoord zelf staat niet op de console, omdat elk lokaal account het
daar kan lezen. Log in als root (of voer op de Proxmox-host `pct exec <id> --
cat /var/lib/fleetwarden/initial-admin-password` uit), open de URL, log in en
kies je eigen wachtwoord; de hint verdwijnt dan van de console. Zet de container daarna achter je reverse proxy
([reverse-proxy.nl.md](reverse-proxy.nl.md)) en voeg het IP van de proxy toe
onder **Administratie > Reverse proxy > Vertrouwde proxy's**.

## Eerste aanmelding

Alle installatiemanieren werken hetzelfde:

1. Log in met `admin` en het eenmalige wachtwoord (of het wachtwoord dat je in
   de appliance-installer koos; dan sla je het wijzigen over). Je moet meteen je eigen
   wachtwoord kiezen; het eenmalige wachtwoord werkt daarna niet meer.
2. Daarna krijg je tweestapsverificatie (een authenticator-app) aangeboden.
   Kies **Tweestapsverificatie instellen** of **Nu niet**. Het staat standaard
   uit, zodat het de eerste inrichting niet in de weg zit, maar het wordt sterk
   aangeraden: zolang het uit staat, zie je op elke pagina een waarschuwing met
   een knop **Nu instellen**.
3. Is de inrichting klaar, dan kan een beheerder het verplichten voor alle
   lokale accounts onder **Administratie > Authenticatie > Tweestapsverificatie**.
   Accounts zonder moeten het bij hun volgende aanmelding instellen en kunnen het
   daarna niet meer uitzetten. Microsoft Entra ID-accounts gebruiken de MFA van
   je tenant.

Wachtwoord of authenticator van `admin` kwijt? Draai
`sudo fleetwarden-server reset-admin` voor een nieuw eenmalig wachtwoord.

De container luistert op poort 8080 op alle netwerkkaarten, omdat de reverse
proxy meestal ergens anders draait. Sta poort 8080 alleen toe vanaf de proxy
(Proxmox-firewall op de container, of `FW_LISTEN` in `/etc/fleetwarden/server.env`).

Goed om te weten:

- Updates, wisselen van kanaal en back-ups werken via **Over** en
  **Administratie > Backup & herstel**, net als op een VM.
- Log van de eerste start: `journalctl -u fleetwarden-firstboot` of
  `/var/log/fleetwarden-firstboot.log` (alleen root).
- Admin-wachtwoord kwijt: `pct enter <id>` en dan
  `fleetwarden-server reset-admin`.
- Privileged containers werken ook. Zonder **Nesting** kunnen de beveiligde
  service-units niet starten; zet het aan onder **Options > Features**.
- Maak naast de eigen back-ups van FleetWarden (FTP/FTPS/SCP) ook een
  Proxmox-back-up (vzdump): de FleetWarden-back-up zet je terug op een nieuwe server.

## Het template zelf bouwen

CI bouwt het template bij elke build (job "Proxmox LXC template"), start het
op met systemd en controleert de eerste start. Lokaal, als root op Debian 13:

```sh
packaging/lxc/build-template.sh dist/fleetwarden-server_<versie>_amd64.deb out/fleetwarden-debian-13-lxc_amd64.tar.zst
sudo tests/lxc-template-test.sh out/fleetwarden-debian-13-lxc_amd64.tar.zst
```

## De appliance-ISO zelf bouwen

CI bouwt de ISO bij elke build (job "Appliance ISO"), installeert een
onbemande variant in een virtuele machine en controleert de eerste start.
Lokaal, als root op Debian 13 (downloadt de actuele netinst-ISO tenzij
`NETINST` is gezet; ongeveer 2 minuten):

```sh
packaging/appliance/build-iso.sh dist/fleetwarden-server_<versie>_amd64.deb out/fleetwarden-debian-13-appliance_amd64.iso
EXTRA_PRESEED=tests/appliance-answers.preseed BOOT_TIMEOUT=10 EXTRA_KERNEL_ARGS="auto=true priority=critical" \
  packaging/appliance/build-iso.sh dist/fleetwarden-server_<versie>_amd64.deb out/unattended.iso
sudo tests/appliance-iso-test.sh out/unattended.iso        # voeg "uefi" toe voor UEFI (vereist ovmf)
```

Het bootmenu en de installer-artwork komen uit `packaging/appliance/artwork/`
(gemaakt door `generate.py` uit de huisstijl Kudde).
