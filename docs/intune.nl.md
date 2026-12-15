# Microsoft Intune

[English](intune.md)

De Intune-koppeling is **optioneel** en staat **standaard uit**. Zet je hem
aan, dan leest FleetWarden via Microsoft Graph de Windows-apparaten die
Microsoft Intune beheert en de Windows Autopilot-records van je tenant, en
koppelt elk ervan aan het FleetWarden-apparaat met hetzelfde serienummer. Je
ziet dan op één plek:

- welke apparaten in Intune, in Autopilot, in FleetWarden of in meerdere staan;
- de compliancestatus in Intune, de laatste Intune-synchronisatie, de primaire
  gebruiker en de Autopilot-groepstag, als kolom in de apparatenlijst en als
  tabblad bij het apparaat;
- apparaten die wel in Intune of Autopilot staan maar nog geen FleetWarden-agent
  hebben.

Standaard **leest FleetWarden alleen**: er verandert niets in Intune of
Autopilot. Autopilot-registratie, inschrijven in Intune en Intune-acties zijn
aparte schakelaars die uit staan tot je ze aanzet; ze hebben de extra rechten
nodig die hieronder genoemd worden.

Je hebt nodig: de rol Globale beheerder, Toepassingsbeheerder of
Cloudtoepassingsbeheerder in Entra ID om de app te registreren, en een Globale
beheerder of Beheerder voor bevoorrechte rollen om beheerderstoestemming te
geven.

## 1. Zet de module aan

Open in FleetWarden **Beheer > Modules** en zet **Microsoft Intune** aan. De
pagina **Intune** verschijnt in het menu. Alleen beheerders kunnen de
instellingen wijzigen; technici en alleen-lezen-gebruikers kunnen meekijken. Een gebruiker die beperkt
is tot bepaalde apparaatgroepen ziet alleen de Intune-apparaten die gekoppeld
zijn aan een FleetWarden-apparaat in die groepen; apparaten die alleen in Intune
of Autopilot staan, ziet alleen wie toegang heeft tot alle groepen.

## 2. Registreer de applicatie in Entra

Gebruik een aparte app-registratie voor Intune; hergebruik niet die voor het
aanmelden.

1. Ga naar <https://entra.microsoft.com> > **Toepassingen > App-registraties > Nieuwe registratie**.
2. Naam: `FleetWarden Intune`.
3. Ondersteunde accounttypen: **Alleen accounts in deze organisatiemap (één tenant)**.
4. Omleidings-URI: laat leeg (de app meldt zich aan als zichzelf, niet als gebruiker).
5. Klik op **Registreren**.
6. Kopieer op de overzichtspagina de **Toepassings-id (client)** en de
   **Map-id (tenant)**.

## 3. Geef de rechten

1. **API-machtigingen > Een machtiging toevoegen > Microsoft Graph > Toepassingsmachtigingen**.
2. Voeg toe:

   | Machtiging | Nodig voor |
   | --- | --- |
   | `DeviceManagementManagedDevices.Read.All` | Lezen van de door Intune beheerde apparaten (verplicht). |
   | `DeviceManagementServiceConfig.Read.All` | Lezen van de Windows Autopilot-records (aanbevolen). |

3. Klik op **Beheerderstoestemming verlenen voor <jouw organisatie>** en
   bevestig. De statuskolom moet bij beide rechten een groen vinkje tonen.
4. De standaard gedelegeerde machtiging `User.Read` mag je verwijderen; die
   wordt niet gebruikt.

Alleen als je vanuit FleetWarden apparaten in Autopilot wilt registreren (zie
[Autopilot-registratie](#autopilot-registratie)), voeg je ook
`DeviceManagementServiceConfig.ReadWrite.All` toe. De test in FleetWarden toont
die als "niet gecontroleerd": hij kan niet gecontroleerd worden zonder te
schrijven. Alleen als je vanuit FleetWarden Intune-acties wilt uitvoeren (zie
[Intune-acties](#intune-acties)), voeg je
`DeviceManagementManagedDevices.PrivilegedOperations.All` toe.

Zonder `DeviceManagementServiceConfig.Read.All` importeert de synchronisatie
nog steeds de Intune-apparaten en toont een waarschuwing; Autopilot-records
blijven dan weg.

## 4. Kies een referentie: certificaat of clientgeheim

Een **certificaat** wordt aanbevolen: de privésleutel verlaat de
FleetWarden-server nooit en kan niet van een scherm of uit een
wachtwoordmanager gekopieerd worden.

### Optie A (aanbevolen): certificaat gemaakt door FleetWarden

1. Open in FleetWarden de instellingen op de pagina **Intune**, kies
   **Certificaat** en klik op **Certificaat genereren**. FleetWarden maakt een
   certificaat dat twee jaar geldig is en bewaart de privésleutel versleuteld op
   de server. Download het certificaat (`.cer`).
2. In Entra: **Certificaten en geheimen > Certificaten > Certificaat uploaden**,
   kies het gedownloade bestand, beschrijving `FleetWarden`, **Toevoegen**.
3. Controleer dat de **Vingerafdruk** in Entra gelijk is aan die in FleetWarden.

Je kunt in FleetWarden ook je eigen certificaat met RSA-privésleutel (PEM)
uploaden in plaats van er een te genereren. Zet een herinnering in je agenda om
het certificaat te vernieuwen voor de vervaldatum die FleetWarden toont.

### Optie B: clientgeheim

1. **Certificaten en geheimen > Clientgeheimen > Nieuw clientgeheim**.
2. Beschrijving `FleetWarden Intune`, verloopt bijvoorbeeld na 24 maanden. Zet
   een herinnering in je agenda om het te vernieuwen voordat het verloopt.
3. Kopieer meteen de **Waarde** (niet de geheim-id); die wordt maar één keer getoond.

FleetWarden bewaart het geheim en de privésleutel versleuteld en toont ze nooit
meer; de instellingen laten alleen zien óf er een is ingesteld.

## 5. Stel FleetWarden in

1. Vul in de instellingen op de pagina **Intune** de tenant-id en client-id in,
   en het clientgeheim of het certificaat uit stap 4.
2. Kies hoe vaak er gesynchroniseerd wordt: elke 5 minuten tot eens per dag
   (standaard 15 minuten).
3. Klik op **Verbinding testen**. FleetWarden haalt een token op en controleert
   elk leesrecht met een kleine Graph-aanvraag. Een recht dat als ontbrekend
   wordt getoond betekent meestal dat de beheerderstoestemming uit stap 3 ontbreekt.
4. Zet **Inschakelen** aan en klik op **Opslaan**. De eerste synchronisatie start
   binnen een minuut; **Nu synchroniseren** start er meteen een.

## Hoe apparaten gekoppeld worden

- Intune-apparaten en Autopilot-records met hetzelfde serienummer worden één
  regel. Uit Intune worden alleen Windows-apparaten gelezen.
- Een regel wordt gekoppeld aan het FleetWarden-apparaat met hetzelfde
  serienummer (hoofdletters en spaties maken niet uit). Plaatshouders zoals
  `Default string`, `To be filled by O.E.M.`, `System Serial Number` en `0`
  koppelen nooit (gebruikelijk bij virtuele machines en zelfbouw-pc's).
- Hebben meerdere FleetWarden-apparaten hetzelfde serienummer, dan wint het
  apparaat dat het laatst gezien is.
- Heeft geen enkel FleetWarden-apparaat het serienummer, dan wordt de regel
  gekoppeld aan het apparaat waarvan de Entra-apparaat-ID (door de agent gemeld
  zolang de module aan staat) gelijk is aan de Entra-apparaat-ID in Intune.
- Apparaten die uit Intune en Autopilot verdwijnen, verdwijnen bij de volgende
  synchronisatie uit de lijst. Er wordt niets uit FleetWarden verwijderd.

## Autopilot-registratie

FleetWarden kan Windows 10/11-apparaten in Windows Autopilot registreren met de
hardwarehash die de agent uitleest, zonder op elk apparaat een script te
draaien.

1. Voeg de toepassingsmachtiging `DeviceManagementServiceConfig.ReadWrite.All`
   toe en verleen opnieuw beheerderstoestemming (zie stap 3).
2. Zet **Autopilot-registratie** aan in de Intune-instellingen. Zolang die uit
   staat, kan niets geregistreerd, gewijzigd, verwijderd of geëxporteerd worden
   en doet automatische registratie niets.
3. Zolang de Intune-module aan staat, leest de agent eenmaal per dag de
   hardwarehash, de Windows-product-ID en de Entra-apparaat-ID uit (als SYSTEM,
   via de MDM-WMI-bridge) en stuurt die mee met de inventarisatie. De
   apparaatpagina toont of er een hash is, of waarom niet (bijvoorbeeld "not
   available on a virtual machine" of "MDM bridge unavailable"). Vanaf de
   apparaatpagina kun je de agent om een nieuwe meting vragen, hoogstens eens
   per minuut per apparaat.
4. Selecteer apparaten en kies **Registreren in Autopilot**, met eventueel een
   groepstag (hoogstens 128 tekens) en een toegewezen gebruiker (UPN).
   Hoogstens 500 apparaten per keer. Apparaten zonder hash, die geen Windows
   zijn, die al in Autopilot staan of een lopende registratie hebben, of die
   buiten jouw apparaatgroepen vallen, worden met de reden overgeslagen.
5. FleetWarden stuurt de hash naar Microsoft en controleert de import elke
   minuut. Zodra Microsoft *complete* of *error* meldt, wordt het tijdelijke
   importrecord verwijderd (zoals Microsoft aanraadt) en wordt de Intune-lijst
   gesynchroniseerd. Een import die na 24 uur niet klaar is, eindigt met de
   fout `timeout`. Bekende fouten worden in gewone woorden getoond,
   bijvoorbeeld `ZtdDeviceAssignedToOtherTenant`: het apparaat is door een
   andere organisatie geregistreerd, die (of de leverancier) het eerst moet
   vrijgeven.

Van een geregistreerd apparaat kun je de groepstag en de toegewezen gebruiker
wijzigen, of het uit Autopilot verwijderen. Een veld dat je weglaat blijft
ongewijzigd; een lege waarde wist het. Microsoft verwijdert een apparaat niet
uit Autopilot zolang het nog in Intune is ingeschreven; verwijder het eerst uit
Intune.

**Groepstag per apparaatgroep.** Bij de Autopilot-groepsregels stelt een
beheerder per FleetWarden-apparaatgroep een groepstag in en kan hij
*automatisch registreren* aanzetten. Na elke synchronisatie worden
Windows-apparaten van zo'n groep die een hash hebben, niet in Autopilot staan
en nooit eerder geïmporteerd zijn, met die tag geregistreerd. Een apparaat
waarvan de import mislukte, wordt niet automatisch opnieuw geprobeerd;
registreer het met de hand zodra de oorzaak is opgelost.

> **Let op:** zet automatisch registreren niet aan voor een apparaatgroep
> waarvan de apparaten worden ingeschreven met een *self-deploying*- of
> *pre-provisioning*-Autopilot-profiel (white glove). Elk apparaat dat zich met
> de FleetWarden-agent in die groep aanmeldt, wordt dan automatisch in
> Autopilot geregistreerd, zonder dat iemand het eerst controleert. Gebruik
> automatisch registreren alleen voor groepen waarvan je de inschrijving zelf
> in de hand hebt, en registreer andere apparaten met de hand.

**Beperkt bereik en door de agent gemelde gegevens.** Een Intune- of
Autopilot-regel wordt aan een FleetWarden-apparaat gekoppeld via het
serienummer en de Entra-apparaat-ID die de agent meldt. Voor een gebruiker die
tot een deel van de apparaatgroepen beperkt is, weigert FleetWarden daarom een
apparaat of Autopilot-identiteit te registreren, te exporteren, te wijzigen of
te verwijderen als een apparaat buiten die groepen hetzelfde serienummer of
dezelfde Entra-apparaat-ID meldt (`identifier_conflict`): een apparaat binnen
het bereik mag geen apparaat van een andere groep kunnen overnemen. Gebruikers
met toegang tot alle apparaatgroepen merken hier niets van; vraag een van hen
het dubbele apparaat na te kijken.

**CSV-export.** Voor een handmatige upload in het Intune-portaal (Apparaten >
Windows > Inschrijving > Apparaten > Importeren) exporteer je de geselecteerde
apparaten naar een CSV-bestand in het formaat van Microsoft (`Device Serial
Number, Windows Product ID, Hardware Hash, Group Tag, Assigned User`). Alleen
apparaten met een hash komen erin.

**Privacy en rechten.** De hardwarehash identificeert de hardware. Hij wordt
nooit getoond in de webinterface, de API, de logboeken of het auditlogboek; hij
verlaat de server alleen in de import naar Microsoft en in de CSV-export.
Registreren, wijzigen, verwijderen en exporteren vragen het recht
`intune.register` (beheerders en technici) en zijn beperkt tot de
apparaatgroepen van de gebruiker; de groepsregels vragen `intune.manage`
(beheerders). Alles komt in het auditlogboek (`intune.autopilot.register`,
`.properties`, `.delete`, `.export` met het aantal apparaten, `.rules`,
`.collect`).

## Apparaten inschrijven in Intune

Zet onder **Intune > Instellingen** **Inschrijven** aan. Selecteer daarna
apparaten en kies **Inschrijven in Intune** met een van drie methoden. Alleen
beheerders kunnen dit (recht `intune.actions`), alleen voor apparaten in hun
apparaatgroepen. Hoogstens 100 apparaten per keer.

| Methode | Voor | Wat er gebeurt |
| --- | --- | --- |
| **MDM-inschrijving** | Een Windows-pc die aan Microsoft Entra ID gekoppeld is en nog niet in Intune staat | De agent zet het beleid voor automatische MDM-inschrijving (`HKLM\SOFTWARE\Policies\Microsoft\Windows\CurrentVersion\MDM`, `AutoEnrollMDM=1`, `UseAADCredentialType=1`: gebruikersreferentie), zoals het groepsbeleid *Automatische MDM-inschrijving inschakelen met standaard Microsoft Entra-referenties* doet, en maakt een geplande taak `FleetWarden\Intune MDM enrollment` die als SYSTEM elke vijf minuten `deviceenroller.exe /c /AutoEnrollMDM` start. Inschrijven vraagt een **aangemelde gebruiker met een Intune-licentie** en een MDM-gebruikersbereik in Entra dat die gebruiker omvat. De agent volgt het register Enrollments en gebeurtenis 76 in het logboek *DeviceManagement-Enterprise-Diagnostics-Provider/Admin*, en verwijdert de taak zodra de pc ingeschreven is. Eindigt de taak met een fout (of na 24 uur), of vindt de agent de geplande taak ouder dan 24 uur zonder lopende inschrijving (bijvoorbeeld na een herstart van de agent), dan verwijdert hij de taak **en** de twee beleidswaarden. |
| **Autopilot-reset** | Een pc die in Autopilot geregistreerd is maar niet in Intune staat | De agent zet Windows terug via de MDM-WMI-bridge (`MDM_RemoteWipe.doWipeMethod`, er blijft niets bewaard). De pc start in OOBE en Autopilot neemt het over. **De reset wist alle gegevens en ook de FleetWarden-agent.** Bevestig met de hostnaam van het apparaat, of met "*n* devices" (*n* = het aantal geselecteerde apparaten). |
| **Herinstallatie** | Een pc die in Autopilot geregistreerd is | FleetWarden registreert een OS-uitrol voor de pc met een profiel waarin **Overdragen aan Windows Autopilot** aan staat. Dat unattend-bestand slaat OOBE niet over en maakt geen lokaal account; de agent wordt tijdens de installatie nog steeds geïnstalleerd, dus die blijft en Autopilot draait in OOBE. De pc moet daarna zoals gewoonlijk van de FleetWarden-opstartmedia of via het netwerk opstarten. Vraagt de module OS-uitrol. |

Een apparaat wordt met een reden overgeslagen: `not_windows`,
`already_enrolled` (staat al in Intune of meldt een MDM-inschrijving),
`not_entra_joined`, `not_in_autopilot`, `offline` (voor MDM-inschrijving en
Autopilot-reset moet de agent online zijn), `out_of_scope`,
`identifier_conflict`, `job_running`.

Elke inschrijving is een taak (in de wachtrij, bezig, ingeschreven, fout) met
haar stap. Een taak is **ingeschreven** zodra het apparaat bij de volgende
synchronisatie in Intune verschijnt of de agent de MDM-inschrijving meldt; na 24
uur zonder dat eindigt ze met fout `timeout`. Alles komt in het auditlogboek
(`intune.enroll`, `intune.enroll.result`).

## Intune-acties

Zet onder **Intune > Instellingen** **Intune-acties** aan. Op een apparaat dat in
Intune staat kunnen beheerders dan uitvoeren:

| Actie | Graph-aanroep |
| --- | --- |
| Synchroniseren | `syncDevice` |
| Opnieuw opstarten | `rebootNow` |
| Autopilot-reset | `wipe` met `keepEnrollmentData: true`, `keepUserData: false` (verwijdert apps, instellingen en gebruikersgegevens, houdt de Entra- en Intune-inschrijving) |
| Buiten gebruik stellen | `retire` (verwijdert bedrijfsgegevens en het Intune-beheer) |
| Wissen | `wipe` zonder iets te bewaren (fabrieksinstellingen) |

Autopilot-reset, buiten gebruik stellen en wissen moeten bevestigd worden met
de exacte hostnaam. De acties vragen
`DeviceManagementManagedDevices.PrivilegedOperations.All`; zonder dat recht
antwoordt FleetWarden "graph_forbidden". Elke actie, ook een geweigerde, komt in
het auditlogboek (`intune.action`).

## Wie beheert wat

Staat een pc in Intune én in FleetWarden, dan kunnen beide dezelfde instellingen
afdwingen. Onder **Intune > Instellingen > Wie beheert wat** kies je per
gebied: **Windows Update**, **BitLocker**, **Defender**, **Firewall**,
**Configuraties** (alle andere configuratietypen: register, scripts, schijven,
printers, energie, lokale groepen, bureaublad, apparaatbeheer) en
**Browserbeleid**.

| Keuze | Gevolg |
| --- | --- |
| **Rapporteren** (standaard) | FleetWarden dwingt af zoals altijd. Dwingt het een gebied af waarvoor de pc ook MDM-beleid heeft, dan staat dat gebied als **conflict** op de Intune-pagina en het apparaattabblad. |
| **FleetWarden** | FleetWarden dwingt af zoals altijd. |
| **Intune** | Op pc's die een MDM-inschrijving melden **én** die Intune als beheerd apparaat kent (zie hieronder) **pauzeert** de agent dat gebied: hij zet of verwijdert die instellingen niet meer (wat hij zette blijft staan tot Intune het wijzigt) en blijft rapporteren. Gepauzeerde configuraties staan op *wachtend* met "paused: Microsoft Intune manages …". Bij Windows Update geeft de agent Windows Update terug aan Windows, zoals zonder patchbeleid, en installeert hij geen updates; scans gaan door. |

De agent meldt de MDM-status met zijn inventaris (alleen als de module aan
staat): ingeschreven of niet, de provider, de gebruiker en de gebieden met
MDM-beleid (de subsleutels van
`HKLM\SOFTWARE\Microsoft\PolicyManager\current\device` en het MDM-deel van de
firewall). Een gewijzigd gebied geldt meteen voor online agents.

Een MDM-inschrijving die de pc meldt is niet genoeg om een gebied te pauzeren:
een lokale beheerder kan er een in het register nabootsen, zodat de agent
Defender, de firewall of BitLocker niet meer afdwingt. De agent pauzeert alleen
op een pc die de Intune-synchronisatie ook aan een **beheerd apparaat** koppelt
(een Intune-rij met een managed-device-ID, gekoppeld zoals onder *Hoe apparaten
gekoppeld worden*; alleen een Autopilot-identiteit telt niet). Een pc die MDM
meldt maar niet in Intune staat, wordt verder afgedwongen zoals bij
**FleetWarden**, en zijn apparaattabblad toont een waarschuwing: *meldt een
MDM-inschrijving, maar Intune kent hem niet als beheerd apparaat* (API:
`mdm.inIntune: false`). Na elke synchronisatie controleert FleetWarden de
MDM-ingeschreven pc's opnieuw en stuurt het de nieuwe instelling naar online
agents waarvan de status veranderde; een net ingeschreven pc wordt dus
gepauzeerd na de eerste synchronisatie die hem vindt.

## Uitzetten

Zet **Microsoft Intune** uit onder **Beheer > Modules**: de synchronisatie stopt
en de Intune-pagina, -kolom en het apparaattabblad verdwijnen. De instellingen
en de geïmporteerde lijst blijven bewaard, dus aanzetten brengt alles terug.
Verwijder de app-registratie in Entra om de toegang helemaal in te trekken.

## Problemen oplossen

| Melding | Oorzaak |
| --- | --- |
| `invalid_client` / AADSTS7000215 | Verkeerd of verlopen clientgeheim, of je hebt de geheim-id gekopieerd in plaats van de waarde. |
| `invalid_client` / AADSTS700027 | Het certificaat in Entra past niet bij dat in FleetWarden; upload het certificaat opnieuw en vergelijk de vingerafdrukken. |
| AADSTS700016 | De client-id klopt niet of de app staat in een andere tenant. |
| AADSTS90002 | De tenant-id klopt niet. |
| Een recht wordt als ontbrekend getoond | Er is geen beheerderstoestemming gegeven, of het recht is als *Gedelegeerd* in plaats van *Toepassing* toegevoegd. Wijzigingen kunnen een paar minuten duren. |
| Apparaten worden niet gekoppeld | Het serienummer in Intune verschilt van wat de FleetWarden-agent meldt, of het is een plaatshouder. Vergelijk beide op de Intune-pagina. |
| Registratie mislukt met `forbidden` | `DeviceManagementServiceConfig.ReadWrite.All` ontbreekt of heeft geen beheerderstoestemming. |
| Geen hardwarehash: "MDM bridge unavailable" | De Windows-editie of -versie heeft geen MDM-WMI-bridge (bijvoorbeeld Windows Home of Windows Server). |
| Geen hardwarehash: "the agent must run as SYSTEM" | De agent draait als gewone gebruiker (bijvoorbeeld met de hand gestart); laat hem als service draaien. |
| `identifier_conflict` | Een apparaat buiten jouw apparaatgroepen meldt hetzelfde serienummer of dezelfde Entra-apparaat-ID. Een gebruiker met toegang tot alle groepen kan het wel. |
| `too_soon` | De agent is minder dan een minuut geleden al om de hash gevraagd; wacht een minuut. |
| MDM-inschrijving blijft op "enrolling" met "Auto MDM Enroll: Failed" | Er heeft zich geen gebruiker met een Intune-licentie aangemeld, het MDM-gebruikersbereik in Entra omvat de gebruiker niet, of MDM-inschrijving is door beleid geblokkeerd (0x80180026). De taak probeert het een dag lang elke vijf minuten. |
| Autopilot-reset: "MDM bridge unavailable" | De Windows-editie kent geen reset op afstand (Windows Home). |
| Actie mislukt met `graph_forbidden` | `DeviceManagementManagedDevices.PrivilegedOperations.All` ontbreekt of heeft geen beheerderstoestemming. |
| `confirm_required` | De bevestiging moet de exacte hostnaam zijn, of "*n* devices" bij meerdere apparaten. |

Wijzigingen in de instellingen en elke handmatige synchronisatie komen in het
auditlogboek (`intune.settings`, `intune.sync`).
