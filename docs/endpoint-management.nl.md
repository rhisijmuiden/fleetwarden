# Endpointbeheer

Engelse versie: [endpoint-management.md](endpoint-management.md).

Endpointbeheer bouwt **policies** met een wizard. Een policy beantwoordt per
bouwsteen (apparaatbeheer, een standaardwerkplek, een beveiligingsbasis, ...)
een paar vragen, en FleetWarden zet de antwoorden om in gewone
[configuraties](configurations.nl.md) plus één configuratieprofiel die bij de
policy horen. Agents passen ze toe zoals elke andere configuratie: ze
controleren ze elke 30 minuten, zetten terug wat gewijzigd is en melden de
status.

Menu: **Beheer > Endpointbeheer**. Bekijken vraagt `devices.view`, policies
maken en wijzigen `config.manage` (beheerders).

## De wizard

1. **Start**: Windows of Linux, het soort apparaat (*Alle apparaten*,
   *Werkplekken* of *Servers*) en een startpunt: *Apparaatbeheer*,
   *Standaardwerkplek*, *Beveiligingsbasis*, *Windows Server-baseline* of
   *Leeg beginnen*.
2. **Bouwstenen**: wat de policy regelt. Een bouwsteen waarvan de module uit
   staat kun je niet kiezen (de beveiligingsbasis vraagt bijvoorbeeld de module
   Beveiliging).
3. Eén pagina per bouwsteen. *Volgende* laat de server de pagina eerst
   controleren.
4. **Naam en groepen**: de apparaatgroepen waarvoor de policy geldt.
5. **Controleren**: een samenvatting en de configuraties die FleetWarden maakt.

Een policy wijzigen opent dezelfde wizard. Het platform kan niet veranderen.

Een policy voor *Werkplekken* of *Servers* bereikt alleen apparaten van dat
soort in zijn groepen (het soort dat de agent meldt: Windows Server is een
server, Windows 10 en 11 zijn werkplekken). De configuraties krijgen dat soort
ook mee, dus een serverpolicy op een gemengde groep laat de werkplekken met
rust. Sommige bouwstenen, zoals serverhardening, zijn er alleen voor
serverpolicies.

## Bouwstenen

| Bouwsteen | Module | Platforms | Maakt |
| --- | --- | --- | --- |
| Apparaatbeheer | Endpointbeheer | Windows, Linux | `devicecontrol` |
| Beveiligingsbasis | Beveiliging | Windows | `registry` |
| BitLocker | Beveiliging | Windows | `bitlocker` |
| Serverhardening (alleen servers) | Windows Server | Windows | `registry` |
| Bureaublad en taakbalk | Endpointbeheer | Windows | `desktop`, `workstation` |
| Energie | Endpointbeheer | Windows | `power` |
| Browser | Browserbeheer | Windows, Linux | `browser` |
| Netwerkschijven | Endpointbeheer | Windows | `drives` |
| Printers | Endpointbeheer | Windows | `printers` |
| Lokale beheerders | Endpointbeheer | Windows | `admins` |

### Apparaatbeheer

Per soort apparaat: toegestaan, alleen-lezen, geblokkeerd, of (USB-opslag op
Windows) **alleen BitLocker**. Alleen opslag wordt geraakt: muizen,
toetsenborden, headsets, webcams en docks blijven altijd werken.

Windows:

- USB-sticks, externe schijven en kaartlezers: de policies *Toegang tot
  verwisselbare opslag* (`HKLM\SOFTWARE\Policies\Microsoft\Windows\RemovableStorageDevices`,
  klasse `{53f5630d-...}`). *Geblokkeerd* zet ook het starttype van de
  stuurprogramma's `USBSTOR` en `UASPStor` op 4 (uitgeschakeld), zodat de
  blokkade blijft staan ook als die policy niet werkt; als de policy weggaat
  gaat het starttype terug naar 3, het wordt nooit verwijderd.
- *Alleen BitLocker*: "Schrijftoegang weigeren tot verwisselbare stations die
  niet door BitLocker zijn beveiligd" (`RDVDenyWriteAccess`). Gebruikers kunnen
  elke stick lezen en een stick zelf versleutelen via Verkenner.
- Telefoons en camera's (MTP/PTP, beide WPD-klassen) en cd/dvd.
- Optioneel: programma's op verwisselbare opslag blokkeren (`Deny_Execute`)
  en Automatisch afspelen uit (`NoDriveTypeAutoRun = 255`, `NoAutorun = 1`).

Een apparaat dat al in de pc zit blijft werken tot het eruit gaat of de pc
herstart.

Linux: *Geblokkeerd* schrijft `/etc/modprobe.d/fleetwarden-devicecontrol.conf`
(`usb_storage`, `uas`, en `sr_mod` voor cd/dvd) en haalt de modules weg als ze
niet in gebruik zijn. *Alleen-lezen* voor USB-opslag is een udev-regel
(`/etc/udev/rules.d/80-fleetwarden-devicecontrol.rules`) die nieuwe
USB-blokapparaten alleen-lezen maakt voordat de desktop ze koppelt. Telefoons
kun je op Linux niet beperken.

### Beveiligingsbasis

Windows-policies die gebruikers niet uit kunnen zetten: realtimebeveiliging
van Defender, mogelijk ongewenste apps blokkeren, cloudbeveiliging,
SmartScreen, de firewall op elk profiel, LLMNR uit en SMBv1-delen uit (na een
herstart).

### BitLocker

Versleutelt de systeemschijf met de TPM (gebruikers merken niets bij het
opstarten) en eventueel de andere interne schijven, die automatisch ontgrendelen
zodra Windows gestart is. Kies XTS-AES 256 (standaard) of 128, en of alleen de
gebruikte ruimte versleuteld wordt (veel sneller; prima op nieuwe pc's). De
agent zet ook de policies voor de versleutelingsmethode
(`EncryptionMethodWithXtsOs`/`Fdv`).

Iedere schijf krijgt een herstelwachtwoord; de agent stuurt direct na een
wijziging een beveiligingsrapport, zodat de sleutel binnen een minuut in
FleetWarden staat (Beveiliging). Een schijf die Windows al zonder beveiliging
versleutelde ("wacht op activering") krijgt de TPM en een herstelwachtwoord en
wordt aangezet. Een pc zonder gebruiksklare TPM meldt een fout op de
configuratie. Andere schijven volgen zodra de systeemschijf versleuteld is.

FleetWarden ontsleutelt nooit: de bouwsteen weghalen stopt alleen het
afdwingen.

### Bureaublad en taakbalk

Achtergrond en schermvergrendeling (policies), en het uiterlijk van het
bureaublad voor elke gebruiker: licht of donker thema, taakbalk links of in het
midden, het zoekvak, Taakweergave, Widgets, Copilot, bestandsextensies en de
bureaubladiconen (Deze pc, Prullenbak, bestanden van de gebruiker, Netwerk,
Configuratiescherm). Thema, taakbalk en iconen zijn gebruikersvoorkeuren: de
agent zet ze terug als een gebruiker ze wijzigt. Taakbalkwijzigingen zie je bij
de volgende aanmelding. *Copilot uitzetten* zet ook
`RemoveMicrosoftCopilotApp`, die de app verwijdert waar Windows dat toestaat.

Snelkoppelingen komen op het openbare bureaublad (iedere gebruiker): een
`.url`-bestand voor een webadres, een `.lnk` voor een programma (volledig pad,
`%ProgramFiles%\...` werkt, met optionele parameters en pictogram). De agent
markeert zijn snelkoppelingen en verwijdert alleen die van hemzelf als ze uit
de policy gaan; een gewijzigde snelkoppeling wordt teruggezet.

### Serverhardening

Protocolinstellingen uit de beveiligingsbaselines van Microsoft voor Windows
Server, als registerwaarden die de agent op hun plek houdt: SMB-ondertekening
verplicht (server en client), alleen NTLMv2 zonder LM-hashes, geen anonieme
toegang, SSL 3.0, TLS 1.0 en 1.1 uit (werkt na een herstart), Extern
bureaublad alleen met NLA via TLS, en Print Spooler uit voor servers die geen
printers delen (werkt na een herstart). Heel oude NAS-apparaten kunnen na
SMB-ondertekening niet meer verbinden: probeer een hardeningpolicy eerst op
één testserver.

## Configuraties van een policy

De configuraties van een policy heten `<policy> · <bouwsteen>` en zitten in
een profiel met de naam en groepen van de policy. Ze en dat profiel kun je
alleen via de policy wijzigen (de API antwoordt `409 managed_by_policy`), ze
kunnen niet in andere profielen, en ze gaan weg met de policy. Blijft een
bouwsteen staan, dan houdt de configuratie haar geschiedenis en krijgt ze
alleen een nieuwe revisie als de instellingen veranderen.

Stellen twee policies hetzelfde in voor een apparaat, dan gaat de policy met
het lagere prioriteitsnummer eerst en wint de latere, net als bij configuraties.

## API

Zie de Engelse versie voor de tabel met endpoints onder
`/api/v1/endpoint/...`. Fouten over één stap hebben de stap in `detail`, bijvoorbeeld
`{"error": "invalid_wallpaper", "detail": "workstation"}`. Een bouwsteen die
niet past bij het soort apparaat van de policy geeft `step_wrong_kind`.
