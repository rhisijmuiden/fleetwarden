# Agents en inschrijven

*English: [agents.md](agents.md)*

De FleetWarden-agent draait op elke beheerde machine: als Windows-service
(`FleetWardenAgent`, draait als SYSTEM) of als systemd-service
`fleetwarden-agent` op Debian, Ubuntu en Proxmox VE. Domeinleden en standalone
machines worden op dezelfde manier beheerd; domein en OU staan alleen in de
inventaris.

## Een client toevoegen

Open **Apparaten > Add client** (of **Groepen > Add client** voor een
specifieke groep), kies het platform en de groep en klik op **Installer
maken**. De wizard toont:

- **Windows**, in PowerShell als administrator:
  `iwr 'https://em.voorbeeld.nl/agent/install.ps1?t=TOKEN' -UseBasicParsing | iex`
- **Debian / Proxmox VE**, als root:
  `curl -fsSL https://em.voorbeeld.nl/agent/install.sh | sudo bash -s -- TOKEN`
- Een **download** van de MSI of .deb met het serveradres en het token erin,
  dus dubbelklikken (of `apt install ./bestand.deb`) is genoeg.
- De **msiexec**-regel voor GPO, Intune of een RMM:
  `msiexec /i fleetwarden-agent.msi /qn SERVER=https://em.voorbeeld.nl TOKEN=TOKEN [GROUP=Werkplekken]`

Het nieuwe apparaat verschijnt in de wizard zodra het zich heeft ingeschreven.

Zonder de wizard werken de generieke installers ook interactief: de
MSI-wizard vraagt om het serveradres en het token, en `apt install` vraagt
hetzelfde via debconf. Unattended op Linux:
`sudo FW_SERVER=https://em.voorbeeld.nl FW_TOKEN=TOKEN apt install ./fleetwarden-agent_X_amd64.deb`,
of achteraf `sudo fleetwarden-agent configure --server ... --token ...`.

## Windows-installer (MSI)

De MSI installeert `C:\Program Files\FleetWarden Agent\fleetwarden-agent.exe`
en de service `FleetWardenAgent` (start automatisch, herstart na een crash).
Start je hem zonder instellingen, dan vraagt de wizard om het serveradres, het
enrollment-token en eventueel een apparaatgroep; **Test connection** controleert
of er een FleetWarden-server antwoordt en toont het TLS-certificaat. Een
download via **Add client** bevat het serveradres en het token al (de server
zet ze erin met `msitools`, dat het serverpakket aanbeveelt).

| Property | Betekenis |
| --- | --- |
| `SERVER` | Serveradres, bijvoorbeeld `https://em.voorbeeld.nl` |
| `TOKEN` | Enrollment-token; komt niet in het installatielog |
| `GROUP` | Naam van de apparaatgroep (optioneel, gaat voor de groep van het token, binnen de groepen van de maker van het token) |
| `FORCEENROLL=1` | Een bestaande inschrijving op deze machine vervangen |

Zonder `SERVER` en `TOKEN` blijft een bestaande configuratie staan, dus
bijwerken is gewoon `msiexec /i fleetwarden-agent_X_x64.msi /qn`. Verwijderen
wist de lokale inschrijving; het apparaat blijft in FleetWarden staan tot je het
verwijdert. De wizard is voorlopig alleen in het Engels.

`SERVER`, `TOKEN`, `GROUP` en `FORCEENROLL` gelden alleen bij een **nieuwe
installatie** (of een major upgrade naar een nieuwere versie). Een reparatie,
of dezelfde MSI-versie opnieuw draaien met andere waarden, verandert de
inschrijving niet meer: anders kon een gewone gebruiker een reparatie starten
en de SYSTEM-agent naar zijn eigen server laten wijzen. Een geïnstalleerde
agent naar een andere server of token verhuizen: als administrator
`"C:\Program Files\FleetWarden Agent\fleetwarden-agent.exe" configure --force
--server URL --token TOKEN`, of verwijderen en opnieuw installeren.

## Enrollment-tokens

Een token hoort bij één apparaatgroep. Het kan verlopen en is in te trekken
onder **Groepen > Enrollment-tokens**; intrekken stopt alleen nieuwe
inschrijvingen. Met `GROUP=` (msiexec) of `--group` kies je een andere
bestaande groep op naam, maar alleen een groep die de maker van het token mag
beheren: een token van een technicus die beperkt is tot enkele groepen kan
geen apparaat in een andere groep zetten (dan geldt de groep van het token en
staat de poging in het auditlog). Op de serverconsole maak je ook een token aan met
`sudo fleetwarden-server enrollment-token --group Default`.

## Beveiliging

- Bij het inschrijven maakt de agent een Ed25519-sleutelpaar; de privésleutel
  blijft op de machine (`C:\ProgramData\FleetWarden\agent.json`, alleen
  leesbaar voor SYSTEM en Administrators, of
  `/etc/fleetwarden-agent/agent.json`, modus 600).
- De agent pint de eigen Ed25519-sleutel van de server. Elk bericht in beide
  richtingen is ondertekend en genummerd, dus de verbinding blijft echt, ook
  als de reverse proxy TLS afhandelt.
- Agents bouwen zelf de verbinding op via HTTPS/WebSocket op poort 443
  (`/agent/v1/ws`); op de endpoints luistert niets. Zie
  [reverse-proxy.md](reverse-proxy.md) voor de proxy-instellingen.
- Verwijder je een apparaat in de webinterface, dan vergeet een verbonden
  agent zijn inschrijving en stopt hij.
- Opnieuw inschrijven neemt een bestaand apparaat niet over op alleen de
  machine-ID (die kan elke lokale gebruiker lezen). Het bestaande apparaat
  (met zijn geschiedenis) wordt hergebruikt als de agent bewijst dat hij de
  huidige sleutel van het apparaat heeft (`configure --force` doet dat), of als
  het apparaat offline is en in de groep van het token zit of met hetzelfde
  token is ingeschreven. Anders, ook als het bestaande apparaat online is
  (bijvoorbeeld een gekloonde image), komt er een nieuw apparaat bij.

## Apparaatgroepen en rollen

Groepen bepalen een
updatevenster voor agent-updates. Technici en alleen-lezen-gebruikers kun je beperken tot
apparaatgroepen (**Gebruikers & rollen**, of per Entra-rolkoppeling);
beheerders zien altijd alle groepen.

## Scanintervallen

**Instellingen > Agentscans** bepaalt hoe vaak agents hun inventaris sturen
(hardware, geïnstalleerde software, aangemelde gebruiker; standaard elke 6 uur,
15 minuten tot 7 dagen) en hoe vaak apparaten met een patchbeleid scannen op
ontbrekende Windows- of apt-updates (standaard elke 6 uur, 1 uur tot 7 dagen).
Bewerk een groep onder **Groepen** om die eigen intervallen te geven. Online
agents krijgen een gewijzigd inventarisinterval binnen een minuut; updatescans
start de server zelf, dus een nieuw updatescaninterval geldt meteen.

## Agent-updates

De agentversie hoort bij de serverversie: er valt niets goed te keuren.
**Administratie > Agent-updates** laat zien hoe ver de agents zijn.

- Kort nadat de server start (dus na een serverupdate) en daarna elk uur
  zorgt de server dat de agentpakketten van zijn eigen versie er zijn:
  meegeleverd met de server, of gedownload van de GitHub-release van die
  versie en gecontroleerd tegen de `SHA256SUMS`. **Nu controleren** doet
  hetzelfde direct.
- Elke agent met een oudere versie werkt zich daarna bij naar de
  serverversie, binnen het updatevenster van zijn groep; offline apparaten
  volgen zodra ze weer online zijn. Mislukken meer apparaten dan **Pauzeren na
  mislukte** toestaat (standaard 2), dan pauzeert de update; **Hervatten** en
  **Mislukte opnieuw** starten hem weer.
- Agents gaan nooit terug naar een oudere versie.
- De agent downloadt het pakket met een ondertekend verzoek, controleert de
  SHA-256 en geeft het over aan een hulpproces (een kopie van zichzelf) dat
  `msiexec` of `dpkg` uitvoert. Mislukt de installatie of maakt de nieuwe
  versie binnen 5 minuten geen verbinding met de server, dan zet het
  hulpproces de vorige versie terug en staat het apparaat onder **Apparaten
  die niet konden bijwerken**.
- Oudere agentversies worden niet bewaard, behalve de versie die een apparaat
  nog draait (dat pakket is de weg terug als een update mislukt). Nieuwe
  installaties krijgen altijd de serverversie.

## Opdrachtregel

```
fleetwarden-agent status
fleetwarden-agent inventory          # toont wat de agent rapporteert
fleetwarden-agent test-connection --server https://em.voorbeeld.nl
fleetwarden-agent configure --server URL --token TOKEN [--group NAAM] [--force]
```
