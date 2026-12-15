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

FleetWarden **leest alleen**. Er verandert niets in Intune of Autopilot. (Latere
versies voegen het registreren van Autopilot-apparaten en apparaatacties toe;
die hebben extra rechten nodig die hieronder genoemd worden, maar nu nog niet
nodig zijn.)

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

Voeg deze **nog niet** toe; latere versies van de koppeling gebruiken ze en de
test in FleetWarden toont ze als "niet gecontroleerd":
`DeviceManagementServiceConfig.ReadWrite.All` (Autopilot-apparaten registreren)
en `DeviceManagementManagedDevices.PrivilegedOperations.All` (apparaatacties).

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
- Apparaten die uit Intune en Autopilot verdwijnen, verdwijnen bij de volgende
  synchronisatie uit de lijst. Er wordt niets uit FleetWarden verwijderd.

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

Wijzigingen in de instellingen en elke handmatige synchronisatie komen in het
auditlogboek (`intune.settings`, `intune.sync`).
