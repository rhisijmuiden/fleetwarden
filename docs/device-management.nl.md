# Apparaatbeheer (BIOS)

*English: [device-management.md](device-management.md)*

Open **Apparaatbeheer** in het menu om per apparaat te zien of het BIOS vanuit
Windows te beheren is, of er een BIOS-beheerderswachtwoord op staat en of
FleetWarden dat wachtwoord kent. Elk apparaat heeft ook een tabblad **BIOS** met
de wachtwoordstatus, de bewaarde wachtwoorden en de BIOS-instellingen die de
firmware meldt.

FleetWarden gebruikt de beheerkoppeling die de fabrikant in de firmware inbouwt.
Er hoeft geen tool van de fabrikant geïnstalleerd te zijn.

| Merk | Koppeling | Ondersteunde modellen | Eerste wachtwoord vanuit Windows |
|---|---|---|---|
| Dell | WMI `root\dcim\sysman` | zakelijke modellen vanaf 2018 (Latitude, OptiPlex, Precision, Pro) | ja |
| HP | WMI `root\HP\InstrumentedBIOS` | zakelijke modellen (EliteBook, ProBook, EliteDesk, Z) | ja, tenzij HP Sure Admin aan staat |
| Lenovo | WMI `root\wmi` (`Lenovo_*`) | ThinkPad, ThinkCentre, ThinkStation | **nee**: alleen wijzigen en verwijderen |

Op **Linux** gebruikt de agent `/sys/class/firmware-attributes`, dat de
kerneldrivers `dell-wmi-sysman` (Dell), `thinklmi` (Lenovo) en `hp-bioscfg` (HP)
leveren op dezelfde zakelijke modellen (Dell vanaf kernel 5.11, Lenovo 5.14, HP 6.6).
De koppeling heet dan *Linux firmware-attributes*. Ook vanuit Linux kan Lenovo
geen eerste wachtwoord zetten.

Virtuele machines, consumentenmodellen en andere merken tonen **Niet
ondersteund**.

De agent leest het BIOS na elke inventarisatie en als je op **Nu lezen** klikt.

## Statussen

- **Op slot**: er staat een beheerderswachtwoord op en FleetWarden kent het.
- **Open**: geen beheerderswachtwoord.
- **Onbekend wachtwoord**: er staat een wachtwoord op dat FleetWarden niet
  heeft (met de hand in de BIOS-setup gezet, of al voordat FleetWarden het
  apparaat beheerde).
- **Niet ondersteund**: geen beheerkoppeling gevonden.

## Acties

Hiervoor is het recht **bios.manage** nodig (beheerders).

- **Op slot zetten**: zet een BIOS-beheerderswachtwoord.
- **Wachtwoord wijzigen**: vervangt het wachtwoord in gebruik.
- **Open zetten**: verwijdert het wachtwoord.
- **Wachtwoord overnemen**: je vult eenmalig het wachtwoord in dat nu op het
  apparaat staat. FleetWarden gebruikt het om het te vervangen door een
  wachtwoord dat het zelf beheert. Gebruik dit voor apparaten met een onbekend
  wachtwoord en voor Lenovo: Lenovo staat het eerste supervisorwachtwoord alleen
  in de BIOS-setup toe (F1 bij het opstarten).

Het nieuwe wachtwoord volgt het beleid van de groep: het groepswachtwoord als de
groep er een heeft, anders een uniek willekeurig wachtwoord. Een actie voor een
offline apparaat wacht tot het verbinding maakt (maximaal 7 dagen).

## Wachtwoordbeleid per apparaatgroep

Onder **Apparaatbeheer > Wachtwoordbeleid** krijgt elke apparaatgroep een van:

| Beleid | Wat FleetWarden doet |
|---|---|
| Niet beheerd | Niets. Je kunt apparaten nog steeds met de hand op slot en open zetten. |
| Uniek per apparaat | Elk apparaat krijgt een eigen willekeurig wachtwoord van 12 tekens (letters en cijfers die je zonder twijfel leest en typt op QWERTY, QWERTZ en AZERTY). Eventueel elke N dagen gewijzigd. |
| Gedeeld groepswachtwoord | Alle apparaten krijgen het wachtwoord dat je invult (8 tot 32 tekens). Wijzig je het, dan komt het nieuwe op elk apparaat. |
| Open | De wachtwoorden die FleetWarden kent worden verwijderd. |

FleetWarden controleert elke minuut en past online apparaten aan die niet
voldoen, 50 tegelijk. Apparaten met een onbekend wachtwoord en Lenovo's zonder
eerste wachtwoord laat het met rust: die neem je met de hand over. Na een
mislukte wijziging wacht het een dag voor het dat apparaat opnieuw probeert.

## Wachtwoorden

Wachtwoorden worden versleuteld met de geheime sleutel van de server bewaard
(net als BitLocker-herstelsleutels) en gaan alleen binnen een actie naar een
apparaat, over de ondertekende agentverbinding. Op Windows geeft de agent ze via
standaardinvoer aan PowerShell, zodat ze nooit op een opdrachtregel staan.
Agents sturen nooit een wachtwoord terug.

**Apparaatbeheer > Wachtwoorden** toont de bewaarde wachtwoorden. Tonen vraagt
het recht **bios.passwords** (beheerders en technici) en een reden, en komt in
het auditlogboek. Een gedeeld groepswachtwoord is alleen zichtbaar voor
gebruikers van de groep waar het bij hoort, ook nadat het apparaat is verhuisd.

Een nieuw wachtwoord wordt bewaard *voordat* het naar het apparaat gaat, als
**Wordt ingesteld**. Bevestigt het apparaat, dan wordt het **In gebruik** en het
vorige **Vervangen**. Komt de uitkomst nooit binnen (het apparaat herstartte
tijdens de wijziging), dan toont de actie **Uitkomst onbekend** en blijven beide
wachtwoorden beschikbaar: probeer eerst het wachtwoord in gebruik, dan het
wachtwoord dat werd ingesteld, en neem het apparaat over met het wachtwoord dat
werkt.

## BIOS-instellingen per groep

Onder **Apparaatbeheer > BIOS-instellingen** geef je per apparaatgroep aan
welke BIOS-instellingen de apparaten moeten hebben. Namen en waarden verschillen
per merk, dus elke instelling hoort bij Dell, HP of Lenovo; de editor stelt de
namen en waarden voor die de apparaten van de groep melden, en je kunt ook
andere typen.

FleetWarden vergelijkt elk apparaat met zijn groep: *In orde*, *Wijkt af*,
*Niet op dit apparaat*, *Alleen-lezen* of *Waarde niet beschikbaar*. Namen
worden vergeleken zonder op hoofdletters, spaties en underscores te letten,
zodat de Windows- en Linux-schrijfwijze allebei werken.

- **Instellingen toepassen** op het BIOS-tabblad van een apparaat wijzigt de
  instellingen die afwijken.
- Met **Apparaten die afwijken automatisch aanpassen** aan doet FleetWarden
  dat zelf bij online apparaten, hooguit één keer per dag per apparaat.

Bij een apparaat met BIOS-wachtwoord moet FleetWarden dat wachtwoord kennen
(neem het eerst over). De uitkomst staat per instelling in de geschiedenis van
het apparaat. De meeste merken passen wijzigingen toe bij de volgende herstart.
Waarden met komma's, puntkomma's of dubbele punten (zoals een opstartvolgorde)
kun je niet instellen.

## BIOS-updates op vergrendelde apparaten

BIOS-updates (Drivers > fabrikantcatalogi) installeren ook op apparaten met een
BIOS-wachtwoord als FleetWarden het wachtwoord kent:

- **Dell**: het updatepakket krijgt het wachtwoord mee (`/p=`).
- **HP**: de agent maakt met de `HpqPswd`-tool uit de SoftPaq HP's versleutelde
  wachtwoordbestand en geeft dat aan de flashtool (`-p`). Een SoftPaq zonder die
  tool mislukt met een duidelijke melding.
- **Lenovo**: de flashtool neemt geen wachtwoord aan. Zet `BIOSUpdateByEndUsers`
  als groepsinstelling op `Enable`, dan installeren updates terwijl het
  supervisorwachtwoord blijft staan.

Het wachtwoord gaat alleen in de patchopdracht naar dat apparaat; de agent
bewaart of logt het nooit. De tools van Dell en HP nemen het alleen op hun
opdrachtregel aan, dus het kan in procesauditing verschijnen (event 4688 met
opdrachtregels, Sysmon, EDR). Elke overdracht staat in het auditlog
(*bios.password.update*); wijzig het wachtwoord daarna als je EDR
opdrachtregels bewaart.

Een instellingenwijziging stopt bij het eerste geweigerde wachtwoord, en
automatisch herstel wacht tot het wachtwoord gewijzigd is (neem het over),
zodat een fout wachtwoord niet steeds opnieuw geprobeerd wordt.

## Beperkingen

- HP Sure Admin (Enhanced BIOS Authentication) blokkeert wachtwoordwijzigingen
  vanuit Windows; de actie mislukt met *toegang geweigerd*.
- Lenovo geeft *System busy* als eerdere BIOS-wijzigingen op een herstart
  wachten.
- Alleen Dell, HP en Lenovo; echte BIOS-wijzigingen zijn niet in CI te testen
  (de Windows-testrunner is een virtuele machine zonder fabrikantkoppeling).
