# FlowShelf

Selbst gehostetes, sparsames Archiv für Inhalte aller Art – Builds, Blueprints, Schematics, 3D-Modelle, Medien und Dateien – mit verschachtelten Kategorien, eigenen Feldern je Kategorie, Tags, Volltextsuche, Repo-Sync und Community-Funktionen. Ein Container, eine SQLite-Datenbank, kein JavaScript-Framework.

## Was es kann

- **Einträge** mit Dateien (fortsetzbare Uploads bis zu mehreren GB), Bildern (Vorschauen als AVIF/WebP), Text-Inhalten mit Kopier-Knopf (z. B. Factorio-Blueprints), YouTube-Links, Versionen mit Changelog, Lizenz, Quelle und Original-Autor.
- **Kategorien** beliebig tief, mit eigenen Feldern (Text, Zahl, Auswahl, Maße …), Filtern, eigenen Upload-Regeln und Sichtbarkeit.
- **Finden:** Volltextsuche (FTS5), Tags, Facetten, „Featured“ nach Beliebtheit, ähnliche Einträge, Zufall.
- **Community:** Kommentare, Favoriten, Sammlungen, Melden + Moderations-Warteschlange, Kategorie-Vorschläge, Profile, Statistiken.
- **Konten:** Rollen (Betrachter, Uploader, Moderator, Admin), Einladungslinks, Freigabe neuer Konten, Kontingente, Rate-Limits.
- **Import/Export:** Eintrag, Kategorie oder ganze Instanz als ZIP; „Smart Import“ aus eingefügtem Text oder einer Webseite; Repo-Sync von GitHub, GitLab, Forgejo/Gitea.
- **Betrieb:** automatische Backups, Hell/Dunkel, alles außer dem Hochladen von Dateien funktioniert auch ohne JavaScript, keine externen Anfragen beim Seitenaufruf, < 100 MB RAM im Leerlauf.

Bewusst **nicht** enthalten: Video- oder Musik-Player (Medien nur als Download mit Vorschaubild), Rendern von Blueprints, externe Dienste wie Redis oder Postgres.

## Installation mit Docker

Voraussetzung: Docker mit Compose. Ein fertiges Image wird nicht veröffentlicht; es wird aus dem Repo gebaut.

```sh
git clone https://github.com/xypep/FlowShelf.git flowshelf
cd flowshelf
# Adresse, unter der die Instanz erreichbar ist, und weitere Werte anpassen:
$EDITOR deploy/docker-compose.yml
docker compose -f deploy/docker-compose.yml up -d --build
```

Dann `http://<server>:8080/setup` öffnen und das erste Admin-Konto anlegen (die Seite gibt es nur, solange kein Konto existiert). Alternativ dort ein Instanz-Export einspielen („Restore from an export“).

Was der Container mitbringt: ein Dienst, läuft als Nicht-Root (UID 10001) mit schreibgeschütztem Root-Dateisystem und ohne Linux-Capabilities, Health-Check eingebaut. Daten liegen im Volume `flowshelf-data` (`/data`): Datenbank, Dateien, Vorschauen, Backups und – falls nicht gesetzt – der geheime Schlüssel.

**HTTPS:** FlowShelf spricht selbst nur HTTP. Für HTTPS einen Reverse-Proxy davor (z. B. Caddy, nginx, Traefik), `base_url` auf die `https://`-Adresse und `trust_proxy = true` setzen. Ohne vertrauenswürdigen Proxy `trust_proxy` aus lassen – sonst könnte jeder seine Adresse für die Rate-Limits selbst angeben.

Ohne Docker: `make build` erzeugt `bin/flowshelf` (Go 1.26). Für Bilder werden die libvips-Kommandozeilenwerkzeuge (`vips`, `vipsheader`, mit AVIF über libheif) im `PATH` gebraucht; ohne sie funktionieren Uploads von Bildern nicht, alles andere schon.

## Konfiguration

Jede Einstellung geht als TOML-Datei (`/config/flowshelf.toml`, im Compose-Setup `deploy/config/flowshelf.toml`) oder als Umgebungsvariable `FLOWSHELF_<NAME>`; die Umgebung gewinnt. Alle Einstellungen mit Erklärung: [`deploy/flowshelf.example.toml`](deploy/flowshelf.example.toml).

| Einstellung | Standard | Bedeutung |
|---|---|---|
| `access_mode` | `private` | `private`: alles nur mit Anmeldung; `public`: öffentliche Einträge ohne Anmeldung sichtbar |
| `registration` | `invite+approval` | `invite`, `approval`, `invite+approval` oder `closed` |
| `base_url` | `http://localhost:8080` | öffentliche Adresse (Links, sichere Cookies bei `https://`) |
| `upload_max_bytes` | `5GB` | größte Datei; Kategorien können weniger erlauben |
| `secret_key` | leer | leer = wird erzeugt und in `data_dir/secret.key` gespeichert |
| `trust_proxy` | `false` | nur hinter einem eigenen Reverse-Proxy auf `true` |
| `session_ttl` | `30d` | wie lange eine Anmeldung ohne Aktivität gilt |
| `backup_interval` / `backup_keep` | `24h` / `7` | automatische Backups, `0` schaltet sie ab |
| `sync_enabled` | `true` | Repo-Sync instanzweit (auch in den Einstellungen umschaltbar) |
| `youtube_thumbnails` | `true` | Vorschaubilder von YouTube einmal serverseitig holen; aus = keine ausgehende Anfrage |
| `memory_limit` | `80MB` | weiches Speicherlimit des Go-Prozesses; `off` hebt es auf |

Upload-Regeln je Kategorie, erlaubte Dateitypen, Kontingente je Rolle, Repo-Quellen und Rollen-Namen werden in der Oberfläche unter *Settings* eingestellt.

**Der geheime Schlüssel** verschlüsselt gespeicherte Zugangstokens für den Repo-Sync. Nicht nachträglich ändern und bei einem Umzug mitnehmen – sonst müssen die Tokens neu eingegeben werden.

## Backup und Wiederherstellung

FlowShelf macht selbst Backups der Datenbank nach `data_dir/backups` (Standard: täglich, die letzten 7). Übersicht und „Back up now“ unter *Settings › Backups*. Wiederherstellen bei gestopptem Server:

```sh
cd deploy
docker compose stop flowshelf
docker compose run --rm flowshelf backups                  # Namen nachsehen
docker compose run --rm flowshelf restore-backup <name>
docker compose start flowshelf
```

Diese Backups liegen auf derselben Platte. Für eine Kopie außer Haus den ganzen Datenordner (Volume) bei gestopptem Server kopieren oder unter *Settings › Export* den Instanz-Export herunterladen. Alles Weitere – was ein Backup enthält, der geheime Schlüssel, Umzug – steht in [`docs/backup.md`](docs/backup.md).

## Update

```sh
cd flowshelf
docker compose -f deploy/docker-compose.yml exec flowshelf flowshelf backup   # vorher sichern
git pull
docker compose -f deploy/docker-compose.yml up -d --build
```

Die Datenbank wird beim Start automatisch auf das neue Schema gebracht (`database migrated` im Log). Zurück auf eine ältere Version geht nur mit einem Backup von vor dem Update: eine ältere Version startet nicht mit einer Datenbank, die eine neuere schon migriert hat.

## Befehle

| Befehl | Zweck |
|---|---|
| `flowshelf` / `flowshelf serve` | Server starten |
| `flowshelf backup` | sofort ein Backup machen (Server darf laufen) |
| `flowshelf backups` | aufbewahrte Backups auflisten |
| `flowshelf restore-backup <name>` | Backup wiederherstellen (Server gestoppt) |
| `flowshelf restore <datei.zip>` | leeren Datenordner aus einem Instanz-Export füllen |
| `flowshelf healthcheck` | prüft einen laufenden Server (für den Container-Health-Check) |
| `flowshelf -version` | Version ausgeben |

Alle Befehle lesen dieselbe Konfiguration (`-config <datei>` oder Umgebung). `restore` und `restore-backup` verweigern die Arbeit, solange ein Server denselben Datenordner nutzt.

## Entwicklung

```sh
make build            # bin/flowshelf
scripts/check.sh      # templ + sqlc generieren, gofmt, go vet, go test
scripts/smoke.sh      # gebautes Binary: Setup, Upload, Download, Export, Import in zweite Instanz
make help             # weitere Ziele
```

Stack: Go, chi, templ, HTMX (lokal), SQLite (WAL, FTS5), libvips. Aufbau und Paketgrenzen: [`docs/architecture.md`](docs/architecture.md). Arbeitsweise und Stand: [`ROADMAP.md`](ROADMAP.md), [`docs/PROGRESS.md`](docs/PROGRESS.md), Entscheidungen in [`docs/decisions.md`](docs/decisions.md), Anforderungen in [`docs/zwischenstand.md`](docs/zwischenstand.md), Design in [`docs/design-guide.md`](docs/design-guide.md).
