# Browserbeheer

*English: [browsers.md](browsers.md)*

De module **Browsers** neemt het beheer van Microsoft Edge en Google Chrome
over op Windows- en Linux-apparaten. Elke policy uit de Group
Policy-templates van de leveranciers is in te stellen: startpagina's,
startknop, de favorieten- (bladwijzer)balk met een beheerde map,
snelkoppelingen op de nieuwe-tabbladpagina, cookies van derden, extensies,
zoekmachine, beveiliging en alles wat je anders met een GPO instelt. Het werkt
ook op pc's die niet in een domein zitten. Open **Browsers** in het menu.

## Profielen

Een **browserprofiel** bevat de policies van één browser en wordt toegewezen
aan apparaatgroepen. Windows- en Linux-apparaten in die groepen krijgen het.

1. **Browsers > Nieuw browserprofiel**: kies Edge of Chrome en begin met de
   *zakelijke basis* of een leeg profiel.
2. **Snel instellen** toont de instellingen die de meeste organisaties nodig
   hebben, met editors voor startpagina's, favorieten en snelkoppelingen.
3. **Alle policies** toont de hele templateboom (ongeveer 640 Edge- en 520
   Chrome-policies) met zoeken, in het Engels en Nederlands. De ⓘ-knop toont
   de uitleg van de leverancier en een link naar de documentatie.
4. **Instellingen & toewijzing**: naam, volgorde en apparaatgroepen.

Elke policy is **verplicht** (vergrendeld voor gebruikers) of, waar de
browser dat ondersteunt, **aanbevolen** (een standaard die gebruikers mogen
wijzigen). Zetten twee profielen dezelfde policy, dan wint het profiel met de
hoogste *volgorde*. Browserprofielen winnen van de oudere
browserbeleid-configuraties (zie [configurations.nl.md](configurations.nl.md)).

**Importeren** accepteert JSON als `{"PolicyNaam": waarde}`, een export van
`edge://policy` of `chrome://policy`, of een bestand gemaakt met **JSON
exporteren**. Policies die de templates van deze versie nog niet kennen,
worden ongewijzigd verstuurd.

## Op het apparaat

De agent schrijft de policies waar de browser ze leest en controleert ze elke
30 minuten; wat iemand heeft veranderd wordt teruggezet en geteld.

| | Verplicht | Aanbevolen |
|---|---|---|
| Windows Edge | `HKLM\SOFTWARE\Policies\Microsoft\Edge` | `...\Edge\Recommended` |
| Windows Chrome | `HKLM\SOFTWARE\Policies\Google\Chrome` | `...\Chrome\Recommended` |
| Linux Edge | `/etc/opt/edge/policies/managed/fleetwarden.json` | `/etc/opt/edge/policies/recommended/fleetwarden.json` |
| Linux Chrome | `/etc/opt/chrome/policies/managed/` (en `/etc/chromium/...`) | `.../recommended/` |

Lijsten zijn genummerde waarden in een subsleutel, woordenboeken een
JSON-tekst, zoals in de templates. Controleer het resultaat via
`edge://policy` of `chrome://policy`.

**Pc's zonder domein.** Sommige policies (startpagina, opstartpagina's,
nieuwe-tabbladpagina en enkele andere) worden alleen toegepast op
Windows-pc's die lid zijn van Active Directory of Entra ID, of zijn
aangemeld bij apparaatbeheer. Ze zijn gemarkeerd met *Alleen beheerde pc's*.
Voor Chrome werkt ook aanmelden bij het gratis Chrome Enterprise Core (policy
`CloudManagementEnrollmentToken`).

Aanbevolen policies hebben agentversie 1.1 of later nodig; oudere agents
passen alleen de verplichte toe.

## Rechten en moduleschakelaar

Bekijken vraagt *devices.view*; profielen maken en wijzigen vraagt
*config.manage* (beheerders). De modulesleutel is `browsers`; staat de module
uit, dan antwoordt de API `module_disabled` en halen apparaten de policies
weg.

## Catalogus bijwerken

De catalogus wordt gemaakt uit de officiële templates en zit in FleetWarden.
Werk hem bij met `scripts/update-browser-catalog.sh` (vraagt curl, unzip,
cabextract, python3 en Go).
