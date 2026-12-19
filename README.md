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

Download het bestand voor jouw computer van de [laatste release](../../releases/latest).

- **Mac:** `ScanDrop-<versie>-Mac.zip`. Open `ScanDrop.app` en kies **Installeren**. ScanDrop zet zichzelf in de map Apps in je thuismap en zoekt de printer. macOS kan eenmalig vragen of ScanDrop het lokale netwerk mag gebruiken: kies Sta toe. De app is ondertekend en door Apple gecontroleerd, dus macOS opent hem zonder waarschuwing.
- **Windows:** `ScanDrop-<versie>-Windows.zip`. Pak de zip uit (rechtermuisknop > Alles uitpakken) en dubbelklik op `Installeer op Windows.cmd`. De Windows-versie is niet ondertekend: toont Windows een SmartScreen-waarschuwing, kies dan Meer informatie > Toch uitvoeren.

De installatie zoekt de printer zelf op het netwerk. Alleen als dat niet lukt, of als er meer dan een geschikte printer is, vraagt hij om het IP-adres. ScanDrop start daarna vanzelf als je inlogt.

**Verwijderen:** open op de Mac `ScanDrop.app` (in de map Apps in je thuismap) en kies Verwijderen. Op Windows dubbelklik je op `Verwijder van Windows.cmd`. Je scans en instellingen blijven bewaard.

Het IP-adres staat op het printerscherm onder Netwerk. Krijgt de printer later een ander adres van de router, dan zoekt ScanDrop hem zelf terug (via mDNS, op basis van de vaste herkenning van de printer). Een vast adres in de router blijft het betrouwbaarst.

## Updates

ScanDrop op de Mac en op Windows werkt zichzelf bij. Kort na het starten en daarna eens per dag kijkt hij op GitHub of er een nieuwe versie is. Is die er, dan wacht hij tot een lopende scan klaar is, installeert de nieuwe versie en start opnieuw.

Een update wordt alleen geinstalleerd als:

- `manifest.json` van de release klopt met de handtekening van de ontwikkelaar (ed25519; de openbare sleutel zit in ScanDrop zelf);
- het gedownloade bestand dezelfde controlesom (SHA-256) heeft als in dat manifest;
- op de Mac de nieuwe app bovendien is ondertekend door hetzelfde Apple-ontwikkelaarsteam.

Nu meteen bijwerken kan met `scandrop bijwerken`. Uitzetten kan met `"automatisch_bijwerken": false` in `config.json`. In Docker staat bijwerken uit; daar werk je de container bij.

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
| `SCANDROP_BIJWERKEN` | `true` of `false` (container: `false`) |

Zonder Docker kan ook: bij elke release staan `scandrop-linux-amd64` en `scandrop-linux-arm64`.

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
| `automatisch_bijwerken` | `true` of `false` (standaard aan op Mac en Windows) |

Na een wijziging ScanDrop herstarten: op de Mac `launchctl kickstart -k gui/$(id -u)/nl.farcon.scandrop`, op Windows de taak ScanDrop opnieuw starten (of uit- en weer inloggen).

## Handige opdrachten

```
scandrop init                printer zoeken en instellen
scandrop init 192.168.1.50   printer instellen met een vast adres
scandrop zoek                laat alle scanners op het netwerk zien
scandrop test                controleert printer, instellingen en map
scandrop scan PDF            scant meteen, zonder het printerscherm
scandrop afmelden            haalt deze computer van het printerscherm
scandrop bijwerken           installeert nu de nieuwste versie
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

## Bouwen en uitbrengen

Go 1.24 of nieuwer, geen externe bibliotheken.

```
go test ./...
./build.sh          # alle programma's en de Windows-zip in dist/upload
```

Een nieuwe versie uitbrengen:

1. Zet `version` in `main.go` en push een tag, zoals `v1.4.1`. GitHub Actions test en bouwt alles en maakt een concept-release.
2. Draai op de Mac met het Developer ID-certificaat `scripts/release-mac.sh 1.4.1`. Dat bouwt een universal `ScanDrop.app`, ondertekent en notariseert die, ondertekent `manifest.json` voor de updates en publiceert de release.

Het script verwacht het notarisatieprofiel `scandrop` (`xcrun notarytool store-credentials scandrop ...`) en de sleutel voor updates in `~/.config/scandrop-release/update-signing-key.pem`. Bewaar een reservekopie van die sleutel: zonder de sleutel kunnen bestaande installaties zichzelf niet meer bijwerken.

## Licentie

MIT, zie [LICENSE](LICENSE).
