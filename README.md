# ScanDrop

Scan from the panel of an HP printer straight into a folder on your Mac or Windows PC. No HP software, no shared folders, no passwords.

Tested with the HP Color LaserJet Pro MFP 4302fdw. It may work with other HP printers that support eSCL walkup scanning (check with `scandrop test`). The rest of this README is in Dutch.

---

Scannen vanaf het scherm van de HP-printer naar een map op je Mac of Windows-pc, zonder HP-software.

## Zo werkt het

1. Leg het papier in de documentinvoer (of op de glasplaat).
2. Kies op de printer **Scannen > Scannen naar computer**.
3. Kies je computer en een snelkoppeling (PDF, PDF zwart-wit of Foto (JPEG)) en druk op Start.
4. De scan staat in de map `Scans` in je thuismap. Je krijgt een melding en de map gaat open.

Biedt de printer bij de glasplaat aan om nog een pagina te scannen, dan komen alle pagina's samen in een PDF.

## Installeren

Download de zip van de [laatste release](../../releases/latest) en pak hem uit.

- **Mac:** dubbelklik op `Installeer op Mac.command`. macOS kan eenmalig vragen of ScanDrop het lokale netwerk mag gebruiken: kies Sta toe.
- **Windows:** pak de zip eerst uit (rechtermuisknop > Alles uitpakken) en dubbelklik dan op `Installeer op Windows.cmd`.

De installatie zoekt de printer zelf op het netwerk. Alleen als dat niet lukt, of als er meer dan een geschikte printer is, vraagt hij om het IP-adres.

ScanDrop is niet ondertekend door Apple of Microsoft. Blokkeert macOS het installatiebestand, open het dan via Systeeminstellingen > Privacy en beveiliging > Toch openen. Toont Windows een SmartScreen-waarschuwing, kies dan Meer informatie > Toch uitvoeren.

ScanDrop start daarna vanzelf als je inlogt. Verwijderen kan met `Verwijder van Mac.command` of `Verwijder van Windows.cmd`. Je scans en instellingen blijven dan bewaard.

Het IP-adres staat op het printerscherm onder Netwerk. Krijgt de printer later een ander adres van de router, dan zoekt ScanDrop hem zelf terug (via mDNS, op basis van de vaste herkenning van de printer). Een vast adres in de router blijft het betrouwbaarst.

## Meer doelen: bijvoorbeeld iCloud voor je iPhone

Een computer kan meerdere doelen op het printerscherm zetten, elk met een eigen map. Handig voor iCloud Drive: kies je dat doel op de printer, dan staat de scan binnen een paar seconden in de Bestanden-app op je iPhone.

```
scandrop doel toevoegen iCloud icloud           iCloud Drive/Scans
scandrop doel toevoegen Facturen ~/Facturen     een gewone map
scandrop doel                                   laat alle doelen zien
scandrop doel verwijderen Facturen
```

Een draaiende ScanDrop neemt de wijziging binnen een paar seconden over; herstarten is niet nodig. Je kunt de doelen ook in `config.json` zetten, onder `extra_doelen` (maximaal 4). Velden die je weglaat, zoals de snelkoppelingen, nemen de hoofdinstellingen over:

```json
"extra_doelen": [
  { "naam_op_printer": "iCloud", "map": "/Users/jij/Library/Mobile Documents/com~apple~CloudDocs/Scans", "na_scan": "niets" }
]
```

Op Windows werkt `icloud` met iCloud voor Windows (map `iCloudDrive`).

## Op een server of in Docker

ScanDrop draait ook op Linux, bijvoorbeeld naast Paperless-ngx. Op het printerscherm verschijnt dan een extra doel (zoals "Paperless") en de scans gaan direct naar de consume-map. Zie [docker-compose.example.yml](docker-compose.example.yml):

```
git clone https://github.com/DennisSiersma/scandrop.git
cd scandrop
cp docker-compose.example.yml docker-compose.yml   # adres, naam en map aanpassen
mkdir scandrop-config
docker compose up -d --build
docker compose logs -f scandrop
```

In een container stel je ScanDrop in met omgevingsvariabelen. Ze gaan voor op `config.json`:

| Variabele | Betekenis |
|---|---|
| `SCANDROP_PRINTER` | IP-adres van de printer (verplicht bij de eerste start) |
| `SCANDROP_NAME` | Naam op het printerscherm |
| `SCANDROP_FOLDER` | Map voor de scans (in de container standaard `/scans`) |
| `SCANDROP_PAPIER` | `A4` of `Letter` |
| `SCANDROP_NA_SCAN` | `toon_in_map`, `open` of `niets` (container: `niets`) |
| `SCANDROP_MELDING` | `true` of `false` (container: `false`) |
| `SCANDROP_CONFIG_DIR` | Map voor `config.json` en het logboek (container: `/config`) |

Zonder Docker kan ook: de zip bevat `scandrop-linux-amd64` en `scandrop-linux-arm64`.

## Instellingen

Het bestand `config.json` staat op:

- Mac: `~/Library/Application Support/ScanDrop/config.json`
- Windows: `%APPDATA%\ScanDrop\config.json`

| Veld | Betekenis |
|---|---|
| `printer` | IP-adres of naam van de printer |
| `printer_uuid` | Vaste herkenning van jouw printer, zodat ScanDrop op een ander netwerk nooit met een ander apparaat praat |
| `naam_op_printer` | Naam van deze computer op het printerscherm |
| `map` | Waar de scans komen (standaard `Scans` in je thuismap) |
| `papier` | `A4` of `Letter` |
| `na_scan` | `toon_in_map`, `open` of `niets` |
| `melding` | `true` of `false` |
| `snelkoppelingen` | Maximaal 5. Per stuk: `naam`, `formaat` (`pdf`/`jpeg`), `kleur` (`kleur`/`grijs`), `resolutie` (75 tot 600) |
| `extra_doelen` | Extra doelen op het printerscherm, zie hierboven |

Na een wijziging ScanDrop herstarten: op de Mac `launchctl kickstart -k gui/$(id -u)/nl.farcon.scandrop`, op Windows de taak ScanDrop opnieuw starten (of uit- en weer inloggen).

## Handige opdrachten

```
scandrop init                printer zoeken en instellen
scandrop init 192.168.1.50   printer instellen met een vast adres
scandrop zoek                laat alle scanners op het netwerk zien
scandrop test                controleert printer, instellingen en map
scandrop scan PDF            scant meteen, zonder het printerscherm
scandrop afmelden            haalt deze computer van het printerscherm
```

Het programma staat op de Mac in `~/Applications/ScanDrop.app/Contents/MacOS/scandrop` en op Windows in `%LOCALAPPDATA%\ScanDrop\scandrop.exe`. Het logboek `scandrop.log` staat naast `config.json`.

## Goed om te weten

- ScanDrop praat zelf met de printer. De printer hoeft de computer niet te kunnen bereiken, dus geen gedeelde mappen, wachtwoorden of firewallregels.
- Een computer die slaapt of niet thuis is, kan nog een tijdje op het printerscherm blijven staan; kies je hem dan, dan gebeurt er niets. Zodra hij weer verbinding heeft, meldt ScanDrop hem opnieuw aan.
- Staat de printer ingesteld om papier in de documentinvoer automatisch naar een netwerkmap te scannen, zet dat dan uit. Anders start die scan zodra je papier neerlegt.

## Hoe het werkt

ScanDrop gebruikt eSCL (AirScan) met de uitbreiding voor scannen naar computer:

1. `POST /eSCL/WalkupSubscriptions` meldt de computer en de snelkoppelingen aan; ze verschijnen op het printerscherm.
2. `GET /eSCL/WalkupSubscriptions/{id}/Event` wacht op een keuze op het scherm (long poll).
3. Bij `ScanRequested` start ScanDrop een gewone eSCL-scan (`POST /eSCL/ScanJobs`) en haalt de pagina's op met `NextDocument`.
4. De JPEG-pagina's worden zonder kwaliteitsverlies samengevoegd tot een PDF.

Met dank aan [node-hp-scan-to](https://github.com/manuc66/node-hp-scan-to), waar dit protocol is uitgezocht.

## Bouwen

Go 1.24 of nieuwer, geen externe bibliotheken.

```
go test ./...
./build.sh          # maakt dist/ScanDrop-<versie>.zip met alle installers en programma's
```

Een nieuwe versie uitbrengen: zet `version` in `main.go`, en push een tag zoals `v1.0.1`. GitHub Actions bouwt dan de zip en maakt de release.

## Licentie

MIT, zie [LICENSE](LICENSE).
