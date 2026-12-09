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

Virtuele machines, consumentenmodellen en andere merken tonen **Niet
ondersteund**. Linux wordt nog niet ondersteund.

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

## Beperkingen

- HP Sure Admin (Enhanced BIOS Authentication) blokkeert wachtwoordwijzigingen
  vanuit Windows; de actie mislukt met *toegang geweigerd*.
- Lenovo geeft *System busy* als eerdere BIOS-wijzigingen op een herstart
  wachten.
- BIOS-instellingen worden alleen getoond. Instellingen per groep afdwingen en
  een BIOS met wachtwoord flashen komen hierna.
