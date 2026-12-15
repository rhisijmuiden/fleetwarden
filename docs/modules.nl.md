# Modules

*English: [modules.md](modules.md)*

FleetWarden bestaat uit modules. Onder **Administratie > Modules** zet je elke
module aan of uit, zodat de interface alleen laat zien wat je gebruikt. Een
server die alleen voor ondersteuning op afstand is, kan bijvoorbeeld draaien met
alleen *Overname op afstand* en *Beheer zonder overname*.

## Wat er gebeurt als een module uit staat

- De pagina's verdwijnen uit het menu, apparaattabbladen, knoppen en
  dashboardtegels.
- De API antwoordt `404 module_disabled`; MCP-tools van de module worden niet
  meer aan AI-assistenten aangeboden.
- De server stopt het achtergrondwerk (scans, schema's, catalogussynchronisatie)
  en stuurt agents er geen taken meer voor. Agents krijgen ook de lijst met
  modules die aan staan en negeren taken voor de rest.
- **De gegevens blijven bewaard**: beleid, geschiedenis, pakketten, sleutels en
  instellingen. Zet de module weer aan en alles is terug.

Specifieke gevolgen:

| Module | Als je hem uitzet |
| --- | --- |
| Windows Update | Windows-apparaten krijgen Windows Update weer in eigen hand (zoals zonder patchbeleid). |
| Linux-updates | Linux-apparaten worden niet meer gescand of bijgewerkt. |
| Software-uitrol | Geen nieuwe installaties of verwijderingen; open uitrollen wachten. De lijst met geïnstalleerde software blijft (dat is inventaris). |
| Overname op afstand | Open overnamesessies en terminals stoppen direct; chat stopt. |
| Beheer zonder overname | Processen, services, logboeken en bestanden zijn niet te openen. |
| Configuratiebeheer | Agents pauzeren het afdwingen; wat is toegepast blijft staan. |
| Endpoint Management | De policywizards verdwijnen; configuraties van bestaande policies blijven staan en worden afgedwongen (dat vraagt Configuratiebeheer). |
| Browserbeheer | Browserprofielen worden niet meer verstuurd; agents halen de Edge- en Chrome-policies weg die FleetWarden had gezet. Profielen blijven bewaard. |
| Drivers en firmware | Geen driver- of BIOS-installaties in patchvensters; catalogussynchronisatie stopt. |
| Beveiliging | CVE-matching, oplossingen en beveiligingsscans stoppen; BitLocker-sleutels blijven bewaard maar verborgen. |
| OS-installatie | Opstartmedia krijgen geen antwoord meer (lopende installaties mislukken), de pagina verdwijnt; bronnen, profielen en registraties blijven bewaard. |
| Energiebeheer | Energieschema's stoppen; knoppen voor wekken en herstarten verdwijnen. |
| Assetbeheer | Assetregister, licenties en garantiewaarschuwingen verdwijnen. |
| Self-service en tickets | De tray-app biedt geen catalogus of hulpvragen meer; ticketsynchronisatie stopt. |
| AI-assistenten (MCP) | Assistenten verliezen direct hun toegang; tokens blijven bewaard. |
| Microsoft Intune | Staat standaard uit. De Intune-synchronisatie stopt; Intune-kolommen en de apparaattab verdwijnen. Instellingen en geïmporteerde gegevens blijven bewaard. |

Na installatie staan alle modules aan behalve *Microsoft Intune*; die zet je zelf aan.

Patchbeheer blijft in het menu zolang *Windows Update* of *Linux-updates* aan
staat.

## De modulebalk

Elke module die aan staat heeft een tab in de balk bovenaan het scherm. Een tab
opent een menu met de **startpagina** van de module en de pagina's ervan. De
startpagina legt het proces stap voor stap uit (bijvoorbeeld *maak een
patchbeleid*, *koppel het aan groepen*, *laat apparaten scannen*, *keur updates
goed*, *volg de resultaten*); elke stap linkt naar de plek waar je hem doet.
Stappen die een andere rol nodig hebben, melden dat een beheerder ze doet. Tabs
die niet passen staan onder **Meer**.

Het menu links houdt het dashboard, apparaten, groepen, rapporten, meldingen en
administratie.

## Altijd aan

Apparaten en inventaris, groepen, agents en agent-updates, gebruikers en
aanmelden, rapporten en meldingen, mailserver, back-up, gateways,
distributieservers, reverse proxy en het auditlog vormen de basis en kunnen niet
uit.

## Profielen

Bovenaan de Modules-pagina zet een profiel alle schakelaars in één keer:
*Alles*, *Alleen overname*, *Patchen en beveiliging* of *Aangepast* (je eigen
keuze). Uitzetten vraagt altijd om bevestiging en somt op wat er gebeurt. Elke
wijziging staat in het auditlog (`settings.modules`). Alleen beheerders (recht
*instellingen*) kunnen modules wijzigen; elke aangemelde gebruiker ziet welke
aan staan.

Na een upgrade staat elke module aan, dus er verandert niets tot je iets uitzet.

## Voor ontwikkelaars

Een module heeft één key die overal wordt gebruikt:

- **Server**: `internal/modules` bevat de keys. Controleer met
  `s.mods.On(key)`; scherm nieuwe routes af met `s.module(key, handler)`;
  routes van vóór het moduleframework staan centraal in
  `internal/server/modules.go` (`moduleRules`). Achtergrondwerk stopt meteen
  als de module uit staat. De stand staat in de instelling `modules` (alleen
  modules die uit staan worden opgeslagen).
- **Modulebalk**: gebieden, hun pagina's en de stappen van de startpagina staan
  in `web/src/moduleNav.ts`; teksten onder `areas.<id>` in de vertalingen.
- **Web**: `web/src/modules.tsx` exporteert `useModules()` met `on(key)`;
  menu-items (`nav.ts`) en routes (`App.tsx`) hebben een veld `module`. Namen en
  omschrijvingen staan onder `modules.names.<key>` en
  `modules.descriptions.<key>` in de vertalingen.
- **Agent**: het bericht `agent.config` bevat `modules`; de agent controleert
  `moduleOn(key)` (`AgentConfig.ModuleOn` in `agentproto`) voordat hij een taak
  uitvoert. Zonder lijst (oudere server) staat elke module aan.

Een module waarvan de code nog niet is gemerged staat als `Planned` in
`internal/modules/modules.go`: code kan al `On(key)` vragen (altijd waar), maar
hij verschijnt pas op de Modules-pagina als hij gebouwd is.
