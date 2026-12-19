# Übergabe – Endstand nach Phase 8 (2026-12-17)

Dieses Dokument ist für die Person oder das Modell, das die Arbeit an FlowShelf fortsetzt. Es ergänzt die Quellen der Wahrheit (`CLAUDE.md`, `ROADMAP.md`, `docs/zwischenstand.md`, `docs/design-guide.md`, `docs/PROGRESS.md`, `docs/decisions.md`) – es ersetzt sie nicht. Wo es ihnen widerspricht, gelten sie.

---

## 1. Kurzfassung

**Die Roadmap ist vollständig umgesetzt.** Alle Checkboxen in `ROADMAP.md` sind abgehakt (`grep -c -- '- \[ \]' ROADMAP.md` → 0), Tests, Smoke-Test und Lint sind grün, alles liegt auf `dev`.

| | |
|---|---|
| **Branch** | `dev` (alles committet und gepusht; `main` ist unberührt, kein Pull Request) |
| **Erledigt** | Phasen 0–8 vollständig |
| **Offen in der Roadmap** | nichts; Wünsche für später stehen in `docs/backlog.md` (dort am Ende auch die beim Abschluss gesammelten Grenzen) |
| **Zustand des Baums** | `go vet ./...`, `go test ./...` (40 Pakete), `go test -race ./...`, `make lint`, `scripts/smoke.sh` grün |
| **Blockiert** | nichts |
| **Entscheidungen** | D-1 bis D-57 in `docs/decisions.md` (nächste freie: **D-58**); 50 davon sind als Annahme markiert (Abschnitt 10) |
| **Migrationen** | `0001`–`0024`; die nächste ist **`0025_…`** (bestehende nie ändern) |
| **Betrieb** | Docker Compose (`deploy/docker-compose.yml`), Start und Update in Abschnitt 4; Bedienung und Konfiguration in `README.md`, Backups in `docs/backup.md` |
| **Gemessen (8.3)** | Container im Leerlauf 40 MiB RSS (27 MiB cgroup); 2-GiB-Upload mit 56 MiB Spitze; libvips-Unterprozess bis 107 MiB; Home 57 KiB |

---

## 2. Auftrag und Regeln

### 2.1 Die Ziele des Nutzers (wörtlich, per `/goal`)

Ursprüngliches Gesamtziel:

> Arbeite ROADMAP.md nach den Regeln in CLAUDE.md ab, Aufgabe für Aufgabe in Reihenfolge, ohne auf mich zu warten. Das Ziel ist erst erfüllt, wenn du im Verlauf zeigst: (1) `grep -c -- '- \[ \]' ROADMAP.md` gibt 0 aus, (2) `go vet ./...` und `go test ./...` laufen fehlerfrei, (3) `scripts/smoke.sh` endet mit Exit-Code 0, (4) `git status` ist sauber und alles ist gepusht. Keine Checkbox darf abgehakt werden, bevor ihre Definition of Done erfüllt und nachgewiesen ist. Tests dürfen nicht gelöscht, abgeschwächt oder übersprungen werden. Aufgaben aus docs/backlog.md werden nicht angefangen.

Phase 7 lief unter einem engeren Ziel („nur Phase 7 … danach stoppen“). Phase 8 unter diesem:

> Arbeite jetzt Phase 8 ab (8.1 bis 8.6, in Reihenfolge) – wie bei Phase 7 nach CLAUDE.md, auf dev, ohne PR, nicht nach main. Für 8.1 zuerst die Hinweise in docs/HANDOVER.md Abschnitt 10 lesen. Erfüllt, wenn du im Verlauf zeigst: (1) `grep -c -- '- \[ \]' ROADMAP.md` gibt 0 aus, (2) `go vet ./...` und `go test ./...` laufen fehlerfrei, (3) `scripts/smoke.sh` endet mit Exit-Code 0 (Ausgabe zeigen), (4) die Messwerte aus 8.3 stehen in docs/PROGRESS.md, (5) docs/HANDOVER.md beschreibt den Endstand (fertig, bekannte Grenzen, offene Annahmen, Start und Update per Docker), (6) `git status` ist sauber und alles auf dev gepusht. Keine Checkbox abhaken ohne erfüllte und nachgewiesene DoD. Tests nicht abschwächen. Nichts aus docs/backlog.md anfangen.

Alle Bedingungen beider Ziele sind erfüllt (Nachweis im Abschluss-Eintrag 8.6 in `PROGRESS.md`). Weitere Arbeit braucht eine neue Anweisung des Nutzers – etwa, Punkte aus `docs/backlog.md` in die Roadmap zu holen.

### 2.2 Zusätzliche Anweisungen des Nutzers aus der Sitzung (stehen nicht in `CLAUDE.md`)

- **Gearbeitet wird auf `dev`.** Nicht auf `main`, kein Force-Push, keine History-Änderung. **Kein Pull Request**, solange der Nutzer nicht ausdrücklich einen verlangt.
- **Design:** Der Nutzer war mit dem Aussehen der Verwaltungsseiten („User und Managen“) unzufrieden und hat den Skill **design-pass** mitgegeben. Er gilt seitdem für **jede neue Oberfläche** (siehe Abschnitt 8). Eine Kopie liegt unter [`docs/skills/design-pass.md`](skills/design-pass.md), damit sie eine neue Sitzung nicht verliert. Wo der Skill dem Design-Guide oder den Mockups widerspricht, gewinnen Guide und Mockups.
- **Sprache mit dem Nutzer:** Deutsch, knapp, strukturiert (Überschriften, Listen, Codeblöcke). UI-Texte, Bezeichner und Fachbegriffe bleiben Englisch.
- **„Nova“** (ein anderes Projekt/Agent des Nutzers) war am Anfang noch nicht fertig; der Nutzer hat trotzdem den Start freigegeben. Für FlowShelf hat das keine Folgen gehabt.
- Der Nutzer ist meist nicht anwesend. Nicht nachfragen, sondern entscheiden und in `docs/decisions.md` begründen (Regel aus `CLAUDE.md`).

### 2.3 Die Regeln aus `CLAUDE.md` in einem Satz je Punkt

- Pro Aufgabe: `PROGRESS.md` lesen → vollständig umsetzen (keine Platzhalter, keine `TODO`-Stubs) → Tests schreiben und zeigen (`go vet ./...`, `go test ./...`, plus DoD) → erst dann `- [x]` → `PROGRESS.md`-Eintrag (oben, Format in der Datei) → Conventional Commit → Push → nächste Aufgabe.
- Unklar? Vernünftigste Lösung wählen, in `decisions.md` eintragen (Format der vorhandenen Einträge: Kontext, Entscheidung, Alternativen, Folgen, „Annahme? ja/nein“).
- Nie Tests löschen, abschwächen oder überspringen. Muss ein bestehender Test geändert werden, weil sich die *gewollte* Funktion geändert hat, steht das mit Begründung in `PROGRESS.md` und `decisions.md` (Beispiele: D-41, D-43).
- Rangfolge bei Widerspruch: **ROADMAP-Annahmen > zwischenstand.md > design-guide.md > eigene Einschätzung.**
- `docs/zwischenstand.md` und `docs/design-guide.md` werden inhaltlich nicht geändert. `docs/backlog.md` wird nicht angefangen.
- Leitplanken: Go, `chi`, `templ`, HTMX (lokal), SQLite (WAL, FTS5), libvips; ein Container; < 100 MB RAM im Leerlauf; große Dateien streamen; kein SPA, keine UI-/Animations-Bibliotheken, keine externen Requests beim Seitenaufruf; JS nur für Theme-Snippet, Smart Import, Dropzone, Copy-Link, Galerie; kein Video-/Musik-Player; argon2id, CSRF auf allen schreibenden Requests, Rechteprüfung zentral, Markdown sanitisiert, keine Geheimnisse in Log oder Repo; Code/UI Englisch, Doku Deutsch.

---

## 3. Stand der Roadmap

| Phase | Inhalt | Stand |
|---|---|---|
| 0 | Fundament (Gerüst, Config, DB, Web-Basis, Docker, CI) | ✅ |
| 1 | Konten, Sessions, CSRF, Rechte, Registrierung, Zugriffsmodus, Spam-Schutz | ✅ |
| 2 | Kategorien, Felder, Tags, Einträge, Suche | ✅ |
| 3 | Dateispeicher, Uploads (tus), Limits, Bilder (libvips), Downloads, Versionen | ✅ |
| 4 | Oberfläche: Navbar, Home, Kategorie, Detailseite, Formular, Library/Profil, Settings, Zustände | ✅ |
| 5 | Community: Kommentare, Favoriten/Collections, Verified, Pins/Trending, Moderation, Vorschläge, Similar, Stats | ✅ |
| 6 | Repo-Sync: Hosts, Sync-Logik, Einstellungen/Token, Scheduler, UI, Review | ✅ |
| 7 | Nachbesserungen aus dem Review (7.0a–7.0g), Export & Import (7.1 ZIP-Format, 7.2 Smart Import, 7.3 URL-Import, 7.4 Review) | ✅ |
| 8 | Betrieb & Abschluss (8.1 Backups, 8.2 Sicherheits-Review, 8.3 Performance, 8.4 Smoke-Test, 8.5 Doku, 8.6 Abschluss) | ✅ |

Jede erledigte Aufgabe hat einen Eintrag in `docs/PROGRESS.md` (was gemacht, wie geprüft, Auffälligkeiten). Der einzige „⚠ teilweise“-Eintrag (4.6, auf Wunsch des Nutzers angehalten) ist im Eintrag direkt darüber abgeschlossen.

---

## 4. Start, Update und Umgebung

### 4.1 Start per Docker (Betrieb)

```sh
git clone https://github.com/xypep/FlowShelf.git flowshelf && cd flowshelf
$EDITOR deploy/docker-compose.yml          # FLOWSHELF_BASE_URL, Zugangsmodus, Registrierung …
docker compose -f deploy/docker-compose.yml up -d --build
# dann http://<server>:8080/setup → erstes Admin-Konto (oder dort einen Instanz-Export einspielen)
```

- Ein Dienst, Nicht-Root (UID 10001), schreibgeschütztes Root-Dateisystem, `cap_drop: ALL`, Health-Check `flowshelf healthcheck`. Daten im Volume `deploy_flowshelf-data` (`/data`): `flowshelf.db`, `blobs/`, `cache/`, `backups/`, `secret.key`, `flowshelf.lock`.
- Konfiguration über `FLOWSHELF_*` in der Compose-Datei oder `deploy/config/flowshelf.toml` (Vorlage `deploy/flowshelf.example.toml`); Tabelle in `README.md`.
- HTTPS über einen Reverse-Proxy davor, dann `base_url` auf `https://…` und `trust_proxy = true`.
- Automatische Backups laufen ab dem ersten Konto (täglich, 7 aufbewahrt); Wiederherstellen: `cd deploy && docker compose stop flowshelf && docker compose run --rm flowshelf restore-backup <name> && docker compose start flowshelf` (Details `docs/backup.md`; `secret.key` separat sichern).

### 4.2 Update per Docker

```sh
docker compose -f deploy/docker-compose.yml exec flowshelf flowshelf backup   # vorher sichern
git pull
docker compose -f deploy/docker-compose.yml up -d --build
```

Migrationen laufen beim Start (`database migrated` im Log). Eine ältere Version startet nicht mit einer Datenbank einer neueren – zurück nur über ein Backup von vor dem Update. Alle Befehle aus README und `docs/backup.md` wurden in 8.5 mit Compose real durchgespielt.

**Image bauen in dieser Cloud-Umgebung** (nicht für Nutzer nötig): Docker-Daemon von Hand starten (`dockerd &`). Docker Hub antwortet anonym oft mit 429 → Basis-Images von `mirror.gcr.io/library/…` ziehen und lokal als `golang:1.26-alpine` / `ubuntu:24.04` taggen. Für den Build hinter dem Proxy eine **lokale Kopie** des Dockerfiles mit `COPY --from=ccrca ca-bundle.crt …`, `SSL_CERT_FILE`/`HTTPS_PROXY` in der Go-Stage und HTTPS-Paketquellen + `Acquire::https::CAInfo` in den Ubuntu-Stages benutzen, gebaut mit `docker buildx build --network host --build-context ccrca=/root/.ccr -f <kopie> .` – **nie einchecken** (PROGRESS 0.5 und 8.3).

### 4.3 Entwicklungsumgebung

Die Cloud-Umgebung ist flüchtig: Nachinstalliertes ist in einer neuen Sitzung weg.

| Werkzeug | Stand in der letzten Sitzung | Wie man es bekommt |
|---|---|---|
| Go | 1.26.0 (`go.mod` verlangt `go 1.26.0`) | vorinstalliert |
| `templ` | als Go-Tool in `go.mod` | `go tool templ generate` – nichts zu installieren |
| `sqlc` | 1.29.0 unter `/usr/local/bin/sqlc` | Release-Archiv `sqlc_1.29.0_linux_amd64.tar.gz` von `github.com/sqlc-dev/sqlc/releases` laden und entpacken (GitHub ist erreichbar). CI nutzt dieselbe Version. |
| libvips | `vips` 8.15.1 (Ubuntu-Paket) | `apt-get install -y --no-install-recommends libvips-tools libheif-plugin-aomenc libheif-plugin-dav1d` (wie in `.github/workflows/ci.yml`). Ohne `vips` schlagen die Bild-Tests fehl. |
| Docker | 29.x vorhanden; der Daemon muss von Hand gestartet werden | für Image-Builds und Container-Messungen, siehe 4.2 |
| Playwright + Chromium | vorinstalliert (`require('playwright')`, `chromium.launch()` ohne Optionen) | **nicht** neu installieren |
| `sqlite3`-CLI | nicht vorhanden | Python: `import sqlite3` |
| `shellcheck` | nicht vorhanden | `pip install shellcheck-py` (für `scripts/*.sh`) |

Netz: Nur eine Liste erlaubter Hosts (GitHub, Paket-Register …). `i.ytimg.com` ist gesperrt – den Server für lokale Läufe mit `FLOWSHELF_YOUTUBE_THUMBNAILS=false` starten, sonst versucht er, Vorschaubilder zu holen (harmlos, aber laut). `dl-cdn.alpinelinux.org` ist gesperrt (deshalb Ubuntu-Basis im Dockerfile, D-5).

Server lokal starten:

```bash
make build
FLOWSHELF_DATA_DIR=/pfad/zu/leerem/ordner \
FLOWSHELF_LISTEN_ADDR=127.0.0.1:18080 \
FLOWSHELF_YOUTUBE_THUMBNAILS=false \
./bin/flowshelf serve
# erster Aufruf im Browser führt durch /setup (Admin anlegen)
```

Alle Einstellungen: `deploy/flowshelf.example.toml` (jede auch als `FLOWSHELF_<NAME>`).

---

## 5. Arbeitsablauf, der sich bewährt hat

### 5.1 Der Prüf-Befehl

```bash
scripts/check.sh        # templ generate, sqlc generate, gofmt -w, go vet ./..., go test ./...
scripts/smoke.sh        # gebautes Binary von außen (curl), zwei frische Instanzen; auch in CI
make lint               # go vet + gofmt -l (wie CI)
go test -race -count=1 ./...   # bei Reviews und bei allem mit Goroutinen
```

`scripts/check.sh` gibt nur Fehlschläge und eine Zeile `tests: N packages ok, exit=X` aus. Ein voller Lauf dauert **4–5 Minuten** (`internal/web` allein ≈ 100 s; unter `-race` mehrere Minuten). In dieser Umgebung endet ein Vordergrund-Befehl nach 120 s – lange Läufe also im Hintergrund starten, in eine Logdatei schreiben und pollen.

### 5.2 Reihenfolge am Ende einer Aufgabe

1. `scripts/check.sh` grün, `make lint` grün.
2. Bei neuer Oberfläche: Durchlauf im echten Prozess (Abschnitt 8.3) und Screenshots ansehen.
3. Entscheidung(en) in `docs/decisions.md` anhängen.
4. Checkbox in `ROADMAP.md` auf `- [x]`.
5. Eintrag oben in `docs/PROGRESS.md` (unter dem Format-Kommentar).
6. `git add -A`, Commit (Conventional Commits, englisch, z. B. `feat(export): …`), `git push origin dev`.

Der Commit-Trailer (Co-Authored-By / Session-Link) richtet sich nach den Vorgaben der jeweiligen Sitzung. **Kein Modellname** in Commit-Texten, Code oder Doku.

### 5.3 Stolperfallen im Ablauf

- **Nicht in Dateien schreiben, während ein Skript `git add -A` ausführt** – sonst landet Halbfertiges im Commit.
- **Für Mutationsproben an uncommitteten Dateien nie `git checkout <datei>`** (hat einmal uncommittete Arbeit verworfen). Stattdessen Datei mit `cp` sichern und zurückkopieren.
- Erzeugter Code ist eingecheckt (`*_templ.go`, `internal/store/*.sql.go`). CI prüft mit `make generate && git diff --exit-code`, dass er aktuell ist.
- `gofmt` läuft nicht über `*_templ.go` (templ formatiert selbst).

### 5.4 Mutationsproben

Bei sicherheitsrelevanten Tests wurde regelmäßig geprüft, dass der Test wirklich greift: die geprüfte Stelle absichtlich kaputt machen (z. B. Rechteprüfung auf `true`), Test muss rot werden, Datei zurückkopieren. Das Ergebnis steht jeweils unter „Geprüft“ in `PROGRESS.md`. Bitte beibehalten.

---

## 6. Architektur

Überblick, Paketliste und Regeln stehen in `docs/architecture.md` (seit 8.5 auf dem Endstand). Hier die Karte mit Hinweisen für die Arbeit am Code:

### 6.1 Pakete unter `internal/`

| Paket | Aufgabe |
|---|---|
| `config` | Defaults → TOML → `FLOWSHELF_*`; Validierung |
| `db` | SQLite öffnen (WAL, Foreign Keys, Busy-Timeout), Migrationen, Transaktions-Helfer |
| `store` | Von `sqlc` erzeugte Abfragen (`queries/*.sql` ist die Quelle) und die gemeinsamen Typen (`store.EntryPrivate`, `store.EntryDraft`, `store.RoleUploader` …) |
| `auth` | argon2id, Sessions, CSRF-Token |
| `authz` | **Die eine Stelle für Rechte:** Aktion → Mindeststufe (`Can`), besitzabhängig (`CanOn`), Sichtbarkeit (`CanSee`, `CanViewEntry`). `Subject{UserID, RoleKey, Level}`. |
| `users`, `registration` | Konten, Rollen, Einladungen, Freigabe |
| `ratelimit` | Token-Bucket im Speicher |
| `validation` | `validation.Errors` (Feld → Meldung) – der Fehlertyp aller Formulare |
| `categories` | Baum, Slug-Pfade, vererbte Sichtbarkeit und Upload-Regeln |
| `fields` | Felder je Kategorie (vererbt), Werte prüfen/speichern, Filter |
| `tags` | Normalisierte Tags, Vorschläge |
| `markdown` | goldmark + bluemonday; reiner Text/Auszüge |
| `youtube` | Video-ID, Vorschaubilder serverseitig |
| `storage` | Inhaltsadressierter Dateispeicher (`DATA_DIR/blobs`, SHA-256, Referenzzähler, Aufräumen): `Put`, `Import`, `Adopt`, `Open`, `Path`, `Stat`, `Totals`, `Cleanup` |
| `limits` | Vokabular der Upload-Regeln |
| `uploads` | tus-Uploads, Regeln/Kontingente: `Create`, `CreateIn`, `Append`, `Get`, `Cancel`, `Cleanup`, `CreatePicture` |
| `images` | libvips als Unterprozess (AVIF/WebP, 16:10) |
| `search` | FTS5 |
| `entries` | Einträge, Versionen (`AddVersion`, `VersionInput` mit `Keep`), Bilder, Listen, Home, Verified/Pin/Hide, Downloads |
| `comments`, `favorites`, `collections`, `reports`, `suggestions` | Community-Funktionen (Phase 5) |
| `stats`, `visits` | Statistik; „ein Mensch zählt einmal“ (Bots, Duplikate) |
| `repohost` | **Phase 6:** `Host`-Schnittstelle für GitHub, Forgejo/Gitea, GitLab; sortierte Fehler; SSRF-Schutz über `netguard` |
| `netguard` | **Phase 7:** SSRF-Schutz für alles, was nach außen geht: Dial-Guard (nur öffentliche Adressen + vertraute Hosts, Proxy nur mit seinem Port), `CheckURL` für Adresse und jede Weiterleitung |
| `blueprint` | **7.0b:** Factorio-Blueprint-Strings prüfen, Metadaten lesen (Grenzen gegen Zip-Bomben) |
| `transfer` | **7.1:** natives ZIP-Format: `Service` (Eintrag/Kategorie exportieren und importieren, über die Dienste), `Instance` (Instanz-Export per `VACUUM INTO`, `Restore` auf neuer Instanz), `WritePlain` (Versions-ZIP der Download-Box) |
| `smartimport` | **7.2:** Parser für eingefügten Text (EN/DE), ohne HTTP; liefert Werte je Ziel, Restbeschreibung, Markierungen |
| `urlimport` | **7.3:** Seite abrufen (geschützt, 20 s, 2 MB, nur HTML) und JSON-LD/OpenGraph/Meta/Haupttext lesen; `SourceText` für den Smart Import |
| `reposync` | **Phase 6:** Sync je Eintrag, Check (`Run`), Quellen, Schalter, Scheduler |
| `secretbox` | **Phase 6:** AES-256-GCM mit aus `SECRET_KEY` abgeleitetem Schlüssel (HKDF, Zweck + Kontext) |
| `backup` | **8.1:** Backups unter `DATA_DIR/backups/<UTC-Zeit>` (Datenbank-Kopie + `files.json` + `backup.json`), `Create`, `List`, `Due`, `Run` (holt Verpasstes nach, nicht ohne Konten), `Protect` (Tabelle `backup_files` aus den Indizes), `Restore` (prüft Dateien, Backup „before restore“, Tabellen-Ersatz) |
| `datadir` | **8.1:** `flock` auf `DATA_DIR/flowshelf.lock`: Server hält sie, `restore`/`restore-backup` brauchen sie |
| `web` | HTTP-Schicht (Router, Middleware, Handler) |
| `testutil` | frisch migrierte Test-Datenbank u. Ä. |
| `version` | Versionsnummer per `-ldflags` |

### 6.2 Daten

- `DATA_DIR/flowshelf.db` (+ WAL), `DATA_DIR/blobs/` (Dateiinhalte), `DATA_DIR/cache/` (gerechnete Bildvarianten, YouTube-Bilder), `DATA_DIR/tmp/` (laufende Uploads), `DATA_DIR/backups/` (8.1), `DATA_DIR/flowshelf.lock` (Sperre), `DATA_DIR/secret.key` (falls `secret_key` leer ist).
- Backups: Tabelle `backup_files` (Hashes, die aufbewahrte Backups brauchen; der Speicher löscht sie nicht) – wird aus den Ordnern neu aufgebaut, nie von Hand pflegen.
- Einträge: `entries` (mit `visibility` private/unlisted/public **und** `status` draft/published, `published_at`, `hidden_at`), `entry_versions`, `entry_files`, `entry_images`, `entry_videos`, Feldwerte, Tags.
- Sync: `sync_hosts`, `entry_sync` (Token als versiegelter BLOB).
- Einstellungen: Tabelle `settings` (Schlüssel/Wert), z. B. `sync.enabled`.

### 6.3 Web-Schicht (`internal/web`, `web/templates`, `web/static`)

- **Routen** stehen alle in `internal/web/server.go`. Gruppen mit `requirePermission(authz.X)`; besitzabhängige Prüfungen im Handler über `s.allow(w, r, erlaubt)`: angemeldet → 403; anonymer GET → 303 auf `/login?next=…`; anonymer Nicht-GET → 401.
- **CSRF** global per Middleware; jedes Formular enthält `@CSRFField(p)`.
- **Seiten** rendert `s.render(w, r, status, templates.XPage(s.page(...)/s.pageWithFlash(...), daten))`. Abgelehnte Formulare kommen mit **422** und den getippten Werten zurück.
- **Meldungen nach Redirect:** `s.redirectWithFlash(w, r, ziel, "schlüssel")`; die Texte stehen zentral in `internal/web/flash.go`.
- **HTMX:** `hx-boost` auf Formularen/Links als Zusatz – alles funktioniert ohne JavaScript (Test `TestPagesWorkWithoutJavaScript`). `hx-disabled-elt` gegen Doppel-Absenden. Bei HTMX-Requests antwortet der Server statt mit 303 mit **204 + `HX-Redirect`** (`redirect` in `server.go`).
- **CSP** `default-src 'none'` mit engen Ausnahmen, **keine Inline-Styles/-Skripte**. Neue Stile gehören in `web/static/css/components.css` (Tokens in `base.css`).
- **JavaScript:** `web/static/js/app.js` (Copy-Link/Copy-Text, Galerie, Theme, Toasts …), `upload.js` (Dropzone/tus, Einfügen von Screenshots), `smart.js` (nur im Reiter „Smart import“: Auswahl → Feld), `htmx.min.js` (2.0.x, lokal). Die Liste erlaubter Skripte steht im Test `TestPagesWorkWithoutJavaScript`.
- **Gestreamte Formulare:** Die ZIP-Importe (`/entries/new/zip`, `/settings/categories/import`, `/setup/restore`) lesen das CSRF-Token als **erstes** Multipart-Feld und schreiben die Datei direkt in den Temp-Ordner (`streamedPaths` in `internal/web/transfer.go`, Grenze `upload_max_bytes`).
- **Rate-Limits:** `internal/web/limits.go` (`s.limits.*`), Middleware `s.rateLimit(limiter, key)`; 429 mit `Retry-After`; geboostete Formulare zeigen einen Toast.
- **Hintergrundarbeit:** `Server.RunBackground` (stündliches Aufräumen, Sync-Scheduler, Backups: erst `Protect`, dann `backups.Run`). `cmd/flowshelf/main.go` wartet beim Beenden darauf.
- **Logs** nennen nie den rohen Pfad, nur das Routen-Muster (`routeOf`), weil Pfade Einladungscodes tragen können (D-57; Test `TestLogsHoldNoSecrets`).

---

## 7. Tests: Aufbau und was bei Neuem zu ergänzen ist

### 7.1 Helfer in `internal/web/*_test.go`

| Helfer | Datei | Zweck |
|---|---|---|
| `newTestServer(t, mutate...)` | `server_test.go` | Server mit frischer DB; `mutate` ändert die Config |
| `adminClient(t, srv)`, `signedIn(t, srv, name)` | `registration_test.go`, `entries_test.go` | angemeldete Test-Clients |
| `cast(t, srv)` | `entries_test.go` | Konten `vera` (Viewer), `ulli`, `olga` (Uploader), `mona` (Moderator); `root` ist Admin |
| `addCategory`, `addEntry`, `subjectOf`, `sqlExec`, `lastEntryID`, `countEntries` | diverse | Daten anlegen |
| `client.get/post/postRaw/request` | `client_test.go` | `post` hängt das CSRF-Token an, `postRaw` nicht |
| `useFakeRepoHost`, `follow`, `syncStatus`, `runSync`, `syncSetup`, `repoForm`, `lacks`, `shows` | `sync_test.go`, `sync_entry_test.go` | Sync ohne Netz |

### 7.2 Die routenweiten Prüfungen – **bei jeder neuen Route/Seite betroffen**

| Test | Datei | Was er verlangt |
|---|---|---|
| `TestEveryWritingRouteNeedsTheCSRFToken`, `TestWritingRoutesAreClosedToVisitors` | `review3_test.go` | läuft über **alle** Nicht-GET-Routen des Routers; neue Routen sind automatisch drin |
| `TestEveryPageIsInThePageMatrix`, `TestEveryPageByRole` | `review4_test.go` | **jede GET-Seite** braucht eine Zeile in `pageMatrix`: `{route, pfad, [6]int{visitor, vera, olga, ulli, mona, root}, statusFürBesucherImPublicMode, "<h1>-Text"}` (Kürzel `ok, login, home, denied, gone`); GETs, die keine Seiten sind, kommen in `notPages` |
| `TestPagesLoadNothingFromOtherSites`, `TestPagesWorkWithoutJavaScript` | `review4_test.go` | keine externen Adressen im HTML; Formulare ohne JS bedienbar |
| `TestCommunityWritesByRole`, `TestCommunityWritesCoverTheirRoutes` | `review5_test.go` | Matrix der Community-Schreibrouten (Muster im Test) |
| Navigation der Settings | `settings_test.go`, `categories_test.go`, `admin_design_test.go` | Liste der Abschnitte `/settings`, `/settings/users`, `/settings/categories`, `/settings/storage`, `/settings/sync` – ein **neuer Settings-Abschnitt (z. B. Backups, Export/Import)** muss dort ergänzt werden |
| Navigation der Settings (Fortsetzung) | `settings_test.go` | seit 7.1 auch `/settings/export` („Export“), seit 8.1 `/settings/backups` („Backups“) |
| `TestStaffWritesAreClosedToOthers`, `TestEveryResponseCarriesTheSecurityHeaders`, `TestLogsHoldNoSecrets` | `security_test.go` | per Router-Walk: Schreibrouten unter `/settings/` u. a. nur für Admins, Moderations-Routen nur ab Moderator; Sicherheits-Header auf jeder GET-Antwort; keine Geheimnisse im Log |
| `TestLibraryTable` | `library_test.go` | verbietet weiterhin **„Export as ZIP“** in der Library: der Library-Export ist keine der drei Ebenen aus 7.1 (D-50) und wurde nicht gebaut |

### 7.3 Grundsätze

- Tests sprechen nie mit dem Netz. Für Phase 6 nachgewiesen in einem Netzwerk-Namespace nur mit Loopback (D-44). Der URL-Import (7.3) wird nur gegen `httptest` geprüft; der echte Fetcher wird in Tests nur benutzt, um zu zeigen, dass er Loopback/Metadaten-Adressen **ablehnt**.
- **Proxy der Umgebung:** In der Cloud-Umgebung ist `HTTPS_PROXY` auf einen Proxy an `127.0.0.1` gesetzt. `netguard` vertraut ihm nur auf seinem Port (D-53) – Tests, die Loopback-Zugriffe erwarten, müssen den Host ausdrücklich vertrauen (`netguard.Client(host)`) oder einen Test-Client übergeben.
- Tests prüfen HTML über markante Zeichenketten des gerenderten Templates; ändert man ein Template, schlägt der passende Test gezielt fehl.
- Zeit wird in den Diensten über ein `now func() time.Time` gesteuert.

---

## 8. Design

### 8.1 Quellen

`docs/design-guide.md` (Tokens, Komponenten, Regeln), `docs/design/mockups/` (Referenz-Screens, kein Code zum Kopieren), dazu die abgeleiteten Entscheidungen in `decisions.md` (z. B. D-27 Library, D-41 Sync sources, D-43 Sync-UI).

### 8.2 design-pass (Skill des Nutzers, Kopie in `docs/skills/design-pass.md`)

Für jede neue Oberfläche: prüfen, Funde nach Schwere ordnen (🔴 Security & Legal, 🟠 UX-Fehler, 🟡 Unslop & Visual, 🟢 Polish), in dieser Reihenfolge beheben, erneut prüfen. Die Regeln, die hier immer wieder griffen:

- kein Doppel-Absenden (`hx-disabled-elt`), Tap-Ziele ≥ 44 px (auch per `::after`-Fläche), sichtbarer Fokus
- Leerzustände: Überschrift, **ein** Satz warum, **ein** Hauptknopf (Verb + Nomen)
- Knöpfe heißen Verb + Nomen; Zerstörerisches steht abseits vom Hauptknopf (`btn-ghost-danger`, `.actions-apart`)
- Labels über den Feldern, ein Button-System, Zahlen mit `tabular-nums`
- Status immer als Text **und** Farbe; Icons brauchen Beschriftung
- Hover nur in `@media (hover: hover) and (pointer: fine)`
- Dark Mode über hellere Flächen, nicht über Schatten

### 8.3 Durchlauf im echten Prozess (so wurde jede UI-Aufgabe abgenommen)

Binary bauen, mit einem Datenordner starten, mit Playwright durchklicken – in **vier Größen**: 1280×900 hell, 768×1024 dunkel, 390×844 dunkel, 320×640 hell. Auf jeder Seite automatisch prüfen und danach die Screenshots **ansehen**:

```js
// Kern der Prüfungen (Playwright, Node)
page.on('console', m => { if (m.type() === 'error') problems.push(m.text()); });   // auch CSP-Verstöße
page.on('pageerror', e => problems.push(e.message));
page.on('request', r => { if (!r.url().startsWith(base)) problems.push('external: ' + r.url()); });
// Tap-Ziele: alle a, button, summary, input, select in <main> mit Breite/Höhe < 44 px
//   (eine absolut positionierte ::after-Fläche zählt mit)
// Überlauf: document.documentElement.scrollWidth > window.innerWidth
```

Hinweise: Der Browser-Kontext braucht einen echten `userAgent` (HeadlessChrome gilt als Bot und zählt z. B. keine Views). Geboostete Navigation ist für Playwright keine „Navigation“ – `waitForURL` oder `waitForLoadState('networkidle')` nutzen, sonst bricht ein direkt folgendes `goto` den Request ab. Radios in `.segment-option` klickt man über das `<label>`. Native Browser-Validierung (`required`) hält ein Formular auf, bevor der Server antwortet. Die Skripte der letzten Sitzung lagen im flüchtigen Arbeitsordner und sind nicht im Repo; das Muster oben reicht, um sie neu zu schreiben.

Solche Läufe haben mehrfach Fehler gefunden, die die Unit-Tests nicht zeigten (zuletzt in 6.5: verschwundenes Repository als „noch kein Release“; Source-Link auf privates Repository). **Für 7.1 und 8.4 ist der Lauf mit der echten Binary ohnehin Teil der DoD.**

---

## 9. Phase 8 im Überblick (zuletzt gebaut)

Details in D-55 bis D-57; die Einträge in `PROGRESS.md` nennen Tests, Mutationsproben, Messungen und Durchläufe. Phase 7 (Export/Import, Smart Import, URL-Import, Review-Funde) ist in D-45 bis D-54 und den PROGRESS-Einträgen 7.x beschrieben.

- **8.1 Backups (D-55, D-56):** Ordner je Backup unter `DATA_DIR/backups` mit `VACUUM INTO`-Kopie und Datei-Index; Dateien werden nicht kopiert, sondern über `backup_files` vor dem Aufräumen geschützt. Zeitplan aus `backup_interval`, Nachholen nach dem Start, nicht ohne Konten; Aufbewahrung `backup_keep`. Seite **Settings › Backups** (Status, Liste, „Back up now“, Anleitung). CLI `backup`, `backups`, `restore-backup`. Sperre auf dem Datenordner (`flock`), wirkt auch zwischen Containern.
- **8.2 Sicherheits-Review (D-57):** Logs nur mit Routen-Muster (vorher konnte ein Einladungscode im Fehler-Log landen); Budget `requests` für Meldungen und Kategorie-Vorschläge (20/h); neue routenweite Tests in `security_test.go`.
- **8.3 Performance:** Messwerte in `PROGRESS.md` (Container 40 MiB RSS im Leerlauf, nach Last und 15 min Ruhe 28,5 MiB; 2 GiB Upload mit 56 MiB Spitze; libvips bis 107 MiB je Prozess, höchstens 2 parallel; ≈ 170 KiB Vorschauen je Bild; Home 56,8 KiB; mit 5000 Einträgen alle gemessenen Seiten < 10 ms).
- **8.4 `scripts/smoke.sh`:** curl gegen zwei frische Instanzen (Setup, Kategorie, tus-Upload in zwei Stücken, Eintrag, Download + Vergleich, ZIP-Export, Import in Instanz B, Download + Vergleich); CI-Schritt „Smoke test“.
- **8.5 Doku:** `README.md` neu, `docs/architecture.md` auf dem Endstand, `docs/backup.md`.
- **8.6 Abschluss:** alles grün (inkl. `-race`), Zusammenfassung in `PROGRESS.md`, offene Punkte in `docs/backlog.md`.

## 10. Offene Annahmen (vom Nutzer zu bestätigen oder zu ändern)

50 der 57 Entscheidungen in `docs/decisions.md` sind mit „**Annahme? ja**“ markiert: dort steht jeweils in Klammern, *welcher* Teil angenommen ist, und welche Alternativen verworfen wurden. Dazu die mit „**Annahme**“ markierten Punkte in `ROADMAP.md` (Abschnitt „Annahmen für offene Punkte“ und Phase 7). Die folgenden ändern das Verhalten am spürbarsten und sind am ehesten zu prüfen:

| Annahme | Entscheidung |
|---|---|
| Rollen als Stufen (Betrachter < Uploader < Moderator < Admin); Platzhalter-Rollen haben Betrachter- oder Uploader-Rechte | D-6 |
| Standard `registration = invite+approval`, `access_mode = private`; Einladungsfristen | D-7, D-8 |
| Alle Zahlen des Spam-Schutzes (Login 5/5 min je Adresse + Konto, 20/10 min je Adresse, Registrierung 10/h, Kommentare 10/min, Uploads 60/min, Sync/URL-Import 10/min, Meldungen + Vorschläge 20/h, Backups von Hand 6/h) | D-9, D-38, D-43, D-57 |
| Moderatoren sehen in Listen dasselbe wie Mitglieder (fremde Entwürfe nur in Moderation/Direktlink) | D-48 |
| Upload-Grenzen: 5 GB Standard, Kategorie-Limit darf größer sein, Dateitypen nach Endung, Bilder bis 32 MB / 100 MP / 20 je Eintrag | D-17, D-18, D-19 |
| Historie der Versionen standardmäßig an | D-21 |
| Featured/Trending: Gewichte, 7 Tage, Halbwertszeit 3 Tage; ähnliche Einträge nach Kategorie 3 / Tag 2 | D-23, D-33, D-36 |
| Favoriten privat, private Sammlungen auch für Admins unsichtbar | D-31 |
| Repo-Sync: handelt als Besitzer, nur „latest release“ bzw. ein Pfad, 10 min Ruhezeit, Token an den Eintrag gebunden | D-39–D-43 |
| Text-Inhalte pro Kategorie schaltbar, Standard aus | D-46, ROADMAP 7.0b |
| Instanz-Export enthält Passwort-Hashes und versiegelte Tokens, nur für Admins mit erneutem Passwort | D-50, ROADMAP 7.1 |
| Smart Import füllt nur leere Felder; URL-Import nur UTF-8 | D-52, D-53 |
| Backups: Dateien werden nicht kopiert (Schutz im Speicher), Wiederherstellen nur per CLI bei gestopptem Server, von Hand gemachte Backups zählen zur Aufbewahrung, kein Backup ohne Konten | D-55 |
| Basis-Image Ubuntu statt Alpine (Alpine-Paketserver war gesperrt) | D-5 |

## 11. Bekannte Grenzen (keine Fehler, aber wissenswert)

Alle stehen zusätzlich als „Offene Punkte aus dem Abschluss“ am Ende von `docs/backlog.md` (dort werden sie nicht angefangen, bis der Nutzer sie in die Roadmap holt).

- **Backups** liegen auf derselben Platte; außer Haus nur durch Kopie des Datenordners oder den Instanz-Export (`docs/backup.md`). Wiederherstellen nur per CLI bei gestopptem Server. `secret.key` ist bewusst nicht im Backup-Ordner.
- **Repo-Hosts:** Gitea/Forgejo, GitLab und GitHub Enterprise sind nur gegen nachgebaute Antworten geprüft (D-39); Pausen des Planers nach einem Host-Rate-Limit stehen nur im Speicher; ein „From repository“-Entwurf bleibt bei einem Datenbankfehler beim Speichern des Syncs ohne Sync.
- **Library-Export** aus dem Mockup ist nicht gebaut (D-50).
- **Import großer Einträge:** mehr als 100 Dateien plus Bilder scheitern an `uploads.MaxOpen` (Meldung wird angezeigt).
- **URL-Import:** nur UTF-8; was eine Seite erst per JavaScript baut, sieht er nicht; Bilder werden nicht geladen (D-53).
- **Smart Import:** Markierungen auch bei schon gefüllten Feldern; „Suggest fields“ ohne eigenes Rate-Limit (≈ 80 ms im schlimmsten Fall).
- **Sync-Token-Feld:** Passwortmanager bieten an, das Token zu speichern (D-44).
- **Hochladen von Dateien braucht JavaScript** (tus/Dropzone, vom Design-Guide so vorgesehen); alles andere geht ohne.
- **Kein veröffentlichtes Image:** es wird aus dem Repo gebaut.
- **Speicher:** argon2id hebt den RSS beim Anmelden kurz um ≈ 40 MiB; libvips-Unterprozesse brauchen bis ≈ 107 MiB (höchstens 2 parallel). Der Leerlauf bleibt deutlich unter 100 MB.

---

## 12. Wo steht was

| Suche | Ort |
|---|---|
| Aufgaben, DoD, Annahmen | `ROADMAP.md` |
| Arbeitsregeln | `CLAUDE.md` |
| Anforderungen | `docs/zwischenstand.md` |
| Design | `docs/design-guide.md`, `docs/design/mockups/`, `docs/skills/design-pass.md` |
| Verlauf je Aufgabe | `docs/PROGRESS.md` (neueste oben) |
| Entscheidungen D-1 … D-57 | `docs/decisions.md` |
| Nicht anfangen | `docs/backlog.md` |
| Routen | `internal/web/server.go` |
| Rechte | `internal/authz/authz.go` |
| Meldungstexte | `internal/web/flash.go` |
| Limiter | `internal/web/limits.go` |
| Seiten-Matrix | `internal/web/review4_test.go` (`pageMatrix`) |
| Prüf-Skript | `scripts/check.sh` |
| Smoke-Test | `scripts/smoke.sh` |
| Betrieb, Konfiguration | `README.md`, `deploy/docker-compose.yml` |
| Backups, Wiederherstellung | `docs/backup.md`, `internal/backup` |
| Messwerte | `docs/PROGRESS.md`, Eintrag 8.3 |
| CI | `.github/workflows/ci.yml` |
| Beispiel-Config | `deploy/flowshelf.example.toml` |
