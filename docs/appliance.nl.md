# Appliance: updates van de server zelf

**Administratie > Appliance** houdt het Debian-systeem waarop FleetWarden draait
up-to-date en laat zien welke bekende CVE's de eigen pakketten raken. Het gaat
om het besturingssysteem van de server, niet om beheerde apparaten. Engelse
versie: [appliance.md](appliance.md).

De pagina werkt op Debian (12 of 13) met het pakket `fleetwarden-server`, dat de
hulpdienst installeert. Op andere systemen zie je waarom hij niet beschikbaar is.

## Wat je ziet

- **Updates**: de pakketten die apt kan bijwerken; die uit het
  Debian-securityarchief zijn gemarkeerd. **Nu controleren** ververst de
  pakketlijsten (`apt-get update`).
- **CVE's**: bekende kwetsbaarheden van de geïnstalleerde pakketten, uit de
  Debian security tracker, met CVSS en "actief misbruikt" (CISA KEV) als de
  bronnen NVD en KEV aanstaan (**Kwetsbaarheden > Bronnen en
  instellingen**). "Oplossing beschikbaar" betekent dat een aangeboden update
  het verhelpt. De trackergegevens worden ververst met de dagelijkse
  CVE-synchronisatie; de pagina toont hoe oud ze zijn.
- **Herstart nodig**: na een update van de kernel of een kernbibliotheek.
- **Geschiedenis**: de laatste 20 runs met hun apt-logboek.

## Updates installeren

- **Alle updates installeren** installeert alle updates, ook nieuwe
  afhankelijkheden. Er worden nooit pakketten verwijderd.
- **Alleen security-updates** installeert alleen updates uit het
  Debian-securityarchief.
- **Herstarten** start de server opnieuw op (niet in een container: herstart
  de container dan vanaf de host).

FleetWarden zelf blijft tijdens de update draaien. Wordt PostgreSQL bijgewerkt,
dan herstart die, en kan de webinterface een paar seconden onbereikbaar zijn.
Het pakket `fleetwarden-server` wordt hier nooit aangeraakt; dat werk je bij
onder **Administratie > Instellingen > Updates** (zie
[updates.nl.md](updates.nl.md)).

## Automatische security-updates

Zet **Automatische security-updates** aan en kies een tijd (servertijd).
Eén keer per dag op dat tijdstip installeert FleetWarden de security-updates,
als er niet al iets loopt. Met **Automatisch herstarten** aan herstart de
server daarna ook als een update dat nodig heeft (nooit in een container). Een
mislukte run wordt naar de beheerders gemaild.

## Hoe het werkt

De webserver draait als de gebruiker `fleetwarden` zonder extra rechten. Hij
schrijft een verzoek naar `/var/lib/fleetwarden/os-update/request.json`;
`fleetwarden-os-update.path` start dan `fleetwarden-os-update.service` (root),
dat apt uitvoert. Het verzoek kiest alleen uit een vaste set acties
(controleren, alles of security bijwerken, herstarten). Voortgang, de laatste
controle, de geschiedenis en de logboeken staan in
`/var/lib/fleetwarden-os-update/`, en in `journalctl -u fleetwarden-os-update`.

Alleen beheerders (recht `system.update`) kunnen de pagina gebruiken; elke actie
komt in het auditlog.
