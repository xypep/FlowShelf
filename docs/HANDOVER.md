# Übergabe – Stand nach Phase 7 (2026-12-17)

Dieses Dokument ist für die Person oder das Modell, das die Arbeit an FlowShelf fortsetzt. Es ergänzt die Quellen der Wahrheit (`CLAUDE.md`, `ROADMAP.md`, `docs/zwischenstand.md`, `docs/design-guide.md`, `docs/PROGRESS.md`, `docs/decisions.md`) – es ersetzt sie nicht. Wo es ihnen widerspricht, gelten sie.

---

## 1. Kurzfassung

| | |
|---|---|
| **Branch** | `dev` (alles ist dort committet und gepusht; `main` ist unberührt) |
| **Letzter Code-Commit** | `6e62154` – `fix(import): phase 7 review` (danach nur diese Übergabe) |
| **Erledigt** | Phasen 0–7 vollständig (alle Checkboxen bis einschließlich 7.4) |
| **Offen** | 6 Checkboxen: 8.1–8.6 |
| **Nächste Aufgabe** | **8.1 Automatische Backups** (Hinweise in Abschnitt 10) |
| **Zustand des Baums** | `go vet ./...`, `go test ./...` (38 Pakete), `go test -race ./...`, `make lint` grün |
| **Blockiert** | nichts |
| **Entscheidungen** | D-1 bis D-54 in `docs/decisions.md`; die nächste freie Nummer ist **D-55** |
| **Migrationen** | `0001`–`0023`; die nächste ist **`0024_…`** (bestehende nie ändern) |

Der Nutzer hat für diese Sitzung verlangt, **nur Phase 7** abzuarbeiten und danach anzuhalten. Phase 8 ist nicht begonnen.

---

## 2. Auftrag und Regeln

### 2.1 Das Ziel (wörtlich vom Nutzer, per `/goal`)

> Arbeite ROADMAP.md nach den Regeln in CLAUDE.md ab, Aufgabe für Aufgabe in Reihenfolge, ohne auf mich zu warten. Das Ziel ist erst erfüllt, wenn du im Verlauf zeigst: (1) `grep -c -- '- \[ \]' ROADMAP.md` gibt 0 aus, (2) `go vet ./...` und `go test ./...` laufen fehlerfrei, (3) `scripts/smoke.sh` endet mit Exit-Code 0, (4) `git status` ist sauber und alles ist gepusht. Keine Checkbox darf abgehakt werden, bevor ihre Definition of Done erfüllt und nachgewiesen ist. Tests dürfen nicht gelöscht, abgeschwächt oder übersprungen werden. Aufgaben aus docs/backlog.md werden nicht angefangen.

Aktueller Stand zu den vier Bedingungen: (1) **6** statt 0 (Phase 8), (2) erfüllt, (3) `scripts/smoke.sh` **existiert noch nicht** (Aufgabe 8.4), (4) erfüllt.

Die Sitzung, die Phase 7 gebaut hat, lief unter einem engeren Ziel des Nutzers: „Arbeite in ROADMAP.md nur Phase 7 ab (7.0a bis 7.4, in Reihenfolge; 7.0c darf zusammen mit 7.1 abgeschlossen werden), nach den Regeln in CLAUDE.md, auf dem Branch dev, ohne auf mich zu warten. Kein Pull Request, nicht auf main pushen. … Danach stoppen, Phase 8 nicht beginnen.“ Für Phase 8 auf eine neue Anweisung des Nutzers warten bzw. das ursprüngliche Ziel oben verfolgen, wenn er es so sagt.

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
| 8 | Betrieb & Abschluss (8.1 Backups, 8.2 Sicherheits-Review, 8.3 Performance, 8.4 Smoke-Test, 8.5 Doku, 8.6 Abschluss) | ⬜ offen |

Jede erledigte Aufgabe hat einen Eintrag in `docs/PROGRESS.md` (was gemacht, wie geprüft, Auffälligkeiten). Der einzige „⚠ teilweise“-Eintrag (4.6, auf Wunsch des Nutzers angehalten) ist im Eintrag direkt darüber abgeschlossen.

---

## 4. Umgebung einrichten

Die Cloud-Umgebung ist flüchtig: Nachinstalliertes ist in einer neuen Sitzung weg.

| Werkzeug | Stand in der letzten Sitzung | Wie man es bekommt |
|---|---|---|
| Go | 1.26.0 (`go.mod` verlangt `go 1.26.0`) | vorinstalliert |
| `templ` | als Go-Tool in `go.mod` | `go tool templ generate` – nichts zu installieren |
| `sqlc` | 1.29.0 unter `/usr/local/bin/sqlc` | Release-Archiv `sqlc_1.29.0_linux_amd64.tar.gz` von `github.com/sqlc-dev/sqlc/releases` laden und entpacken (GitHub ist erreichbar). CI nutzt dieselbe Version. |
| libvips | `vips` 8.15.1 (Ubuntu-Paket) | `apt-get install -y --no-install-recommends libvips-tools libheif-plugin-aomenc libheif-plugin-dav1d` (wie in `.github/workflows/ci.yml`). Ohne `vips` schlagen die Bild-Tests fehl. |
| Docker | 29.x vorhanden; der Daemon musste von Hand gestartet werden | nur für 0.5 gebraucht; für 8.3 („Leerlauf-RAM des Containers“) wieder nötig |
| Playwright + Chromium | vorinstalliert (`require('playwright')`, `chromium.launch()` ohne Optionen) | **nicht** neu installieren |
| `sqlite3`-CLI | nicht vorhanden | Python: `import sqlite3` |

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

Alle Einstellungen: `deploy/flowshelf.example.toml` (jede auch als `FLOWSHELF_<NAME>`). `backup_interval` und `backup_keep` sind schon in der Config, aber **noch ohne Funktion** (8.1).

---

## 5. Arbeitsablauf, der sich bewährt hat

### 5.1 Der Prüf-Befehl

```bash
scripts/check.sh        # templ generate, sqlc generate, gofmt -w, go vet ./..., go test ./...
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

Überblick und Regeln stehen in `docs/architecture.md` – **die Datei ist auf dem Stand von Phase 3** und nennt die neueren Pakete nicht (Aktualisierung ist Teil von 8.5). Die vollständige Karte:

### 6.1 Pakete unter `internal/`

| Paket | Aufgabe |
|---|---|
| `config` | Defaults → TOML → `FLOWSHELF_*`; Validierung |
| `db` | SQLite öffnen (WAL, Foreign Keys, Busy-Timeout), Migrationen, Transaktions-Helfer |
| `store` | Von `sqlc` erzeugte Abfragen (`queries/*.sql` ist die Quelle) und die gemeinsamen Typen (`store.EntryPrivate`, `store.EntryDraft`, `store.RoleUploader` …) |
| `auth` | argon2id, Sessions, CSRF-Token |
| `authz` | **Die eine Stelle für Rechte:** Aktion → Mindeststufe (`Can`), besitzabhängig (`CanOn`), Sichtbarkeit (`CanSee`, `CanViewEntry`). `Subject{UserID, RoleKey, Level}`. Die Aktionen für Export/Import/Backups sind **schon definiert** (`ExportEntry`, `ExportCategory`, `ExportInstance`, `ImportEntry`, `ImportCategory`, `ImportInstance`, `ManageBackups`). |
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
| `web` | HTTP-Schicht (Router, Middleware, Handler) |
| `testutil` | frisch migrierte Test-Datenbank u. Ä. |
| `version` | Versionsnummer per `-ldflags` |

### 6.2 Daten

- `DATA_DIR/flowshelf.db` (+ WAL), `DATA_DIR/blobs/` (Dateiinhalte), `DATA_DIR/cache/` (gerechnete Bildvarianten, YouTube-Bilder), `DATA_DIR/tmp/` (laufende Uploads), `DATA_DIR/secret.key` (falls `secret_key` leer ist).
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
- **Hintergrundarbeit:** `Server.RunBackground` (stündliches Aufräumen, Sync-Scheduler). `cmd/flowshelf/main.go` wartet beim Beenden darauf. **Automatische Backups (8.1) gehören hierher.**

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
| Navigation der Settings (Fortsetzung) | `settings_test.go` | seit 7.1 auch `/settings/export` („Export“) |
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

## 9. Phase 7 im Überblick (zuletzt gebaut)

Details in D-45 bis D-54; die Einträge in `PROGRESS.md` nennen Tests, Mutationsproben und Browser-Läufe.

- **7.0a–7.0g (Review-Funde):** Screenshot per Strg+V in die Bilder-Dropzone (D-45); Text-Inhalte mit Copy-Button, erstes Format Factorio-Blueprint, pro Kategorie schaltbar, versioniert (Migration 0023, D-46); keine Chip-Reihe bei Blatt-Kategorien (D-47); Staff sieht in Listen dasselbe wie Mitglieder (D-48); weiches Speicherlimit `memory_limit` 80 MB (D-49).
- **7.1 ZIP-Format (D-50):** `flowshelf.json` (Format, Version 1, Art) + Inhalte nach SHA-256 unter `files/`, Texte unter `texts/`. Eintrag: Icon „Export as ZIP“ in der Download-Box, Import im Reiter „From ZIP“. Kategorie: Export auf der Bearbeiten-Seite, Import auf der Kategorien-Seite. Instanz: **Settings › Export** (nur Admins, Passwort erneut, Datei `…-instance-CONFIDENTIAL.zip`), Wiederherstellen nur auf einer **neuen** Instanz über die Setup-Seite oder **`flowshelf restore <datei>`** (Server gestoppt).
- **7.0c Download-Box (D-51):** ein Primary – die eine Datei oder die ganze Version als gestreamtes ZIP (`/e/{id}/versions/{version}/zip`); Favorit, Sammlung, Export als Icon-Buttons mit `aria-label`.
- **7.2 Smart Import (D-52):** Reiter `/entries/new/smart`: Text links, vorhandenes Eintragsformular rechts (ein Formular per `form="entry-form"`); „Suggest fields“ füllt nur leere Felder; mit JS Auswahl → Feld-Button.
- **7.3 URL-Import (D-53):** Feld „Web page“ im Smart-Import-Reiter; die Seite wird zu Text und läuft durch denselben Parser.
- **7.4 Review (D-54):** Parser-Regexe vorkompiliert (vorher 1,7 s für 64 KB), Datenbank beim Restore gegen Zip-Bomben begrenzt.

## 10. Hinweise für die offenen Aufgaben

Das sind Vorschläge aus der Kenntnis des Codes, keine Vorgaben. Maßgeblich bleiben `ROADMAP.md` und `docs/zwischenstand.md` (dort die Abschnitte zu Export/Import und Backups **vor** dem Start lesen).

### 8.1 Automatische Backups

- `backup_interval`/`backup_keep` existieren in der Config; `authz.ManageBackups` existiert. SQLite-Online-Backup: mit `modernc.org/sqlite` ist `VACUUM INTO 'datei'` der einfache, konsistente Weg (läuft neben Schreibern) – **genau so arbeitet schon der Instanz-Export** (`transfer.Instance.Prepare`, Temp-Ordner des Speichers, danach Sitzungen/offene Uploads entfernt). Ein Backup kann dieselben Bausteine nutzen; das Instanz-Export-ZIP ist bereits ein vollständiges, mit `flowshelf restore` wiederherstellbares Abbild (Datenbank + referenzierte Inhalte). Dazu ein **Datei-Index** (Hash, Größe) der Blobs – die Blobs selbst sind inhaltsadressiert und unveränderlich.
- Ablage im Datenordner (die Beispiel-Config sagt: „Where the database, uploaded files, thumbnails and backups live“; naheliegend `DATA_DIR/backups/`), Aufbewahrung nach `backup_keep`, Lauf in `RunBackground`, verpasste Läufe nach dem Start nachholen (Server läuft nicht 24/7 – gleiches Muster wie der Sync-Scheduler: Fälligkeit aus dem Zeitpunkt des letzten Backups ableiten).
- **Wiederherstellung dokumentieren** – einschließlich: `secret.key` bzw. `SECRET_KEY` gehört zum Backup, sonst sind gespeicherte Sync-Token unlesbar und Sessions/Token ungültig.

### 8.2 Sicherheits-Review

Die routenweiten Tests (Abschnitt 7.2) sind die Grundlage. Zusätzlich durchgehen: Upload-/Download-/Import-Pfade (Traversal), `X-Content-Type-Options` und Content-Type bei Downloads, CSP-Header je Seitentyp, alle Limiter (`limits.go`), Log-Ausgaben auf Geheimnisse (Token, Passwörter, Einladungscodes, Session-IDs), Fehlerseiten ohne interne Details.

### 8.3 Performance-Check

- Bisher gemessen (Prozess, nicht Container): **40 MB RSS** im Leerlauf mit laufendem Scheduler (6.6). Der Container selbst wurde in 0.5 gemessen (damals ohne Funktionen). Die DoD verlangt den **Container** – Docker-Daemon ggf. von Hand starten; für den Build hinter dem Proxy war temporär das Proxy-Zertifikat in der Go-Stage nötig (nicht einchecken, siehe PROGRESS 0.5).
- Seitengewicht der Home-Seite notieren (HTML + CSS + JS + Bilder, komprimiert).
- Aus früheren Einträgen vorgemerkt: Zähl-Abfragen im Menü (offene Reports/Vorschläge laufen bei jedem Seitenaufruf für Moderation/Admin) und das Ranking von „Similar entries“ bei vielen Einträgen messen.

### 8.4 `scripts/smoke.sh`

Verlangt: Binary mit frischem `DATA_DIR` starten, Setup, Kategorie + Eintrag anlegen, Datei hochladen, herunterladen, Inhalt prüfen, ZIP exportieren, in eine **zweite Instanz** importieren, Exit 0. Vorhanden seit 7.1: Eintrags-Export `GET /e/{id}/export` (Session-Cookie), Import `POST /entries/new/zip` als `multipart/form-data` mit **`csrf_token` als erstem Feld**, dann `category`, dann `file` (`curl -F` hält die Reihenfolge der Argumente ein); Erfolg = 303 auf `/e/{id}` (oder 200 mit Ergebnisseite „Entry imported“, wenn es Hinweise gibt, etwa Feldwerte, für die die Zielkategorie kein Feld hat). Alternativ Instanz-Export (`POST /settings/export` mit Passwort) und `flowshelf restore` auf einem leeren Datenordner. Mit `curl` machbar: Cookie-Jar, CSRF-Token aus dem HTML (`name="csrf_token"`-Feld; Feldname siehe `csrfField` in `internal/web`), Upload per tus (`POST` → `PATCH`, siehe `internal/web/uploads.go` und `web/static/js/upload.js`). Ohne externe Werkzeuge außer `curl` und Standard-Shell halten. Der Test muss auch in CI laufen können.

### 8.5 Dokumentation

`README.md` ist noch der Stand der Konzeptphase („noch kein Code“) – komplett neu: Was, Installation mit Docker (`deploy/docker-compose.yml`), Konfiguration, Backup/Restore, Update. `docs/architecture.md` um die Pakete aus Abschnitt 6.1 ergänzen. Hinweis zu `SECRET_KEY` und Sync-Token aufnehmen.

### 8.6 Abschluss-Review

Alle vier Zielbedingungen aus Abschnitt 2.1 im Verlauf zeigen; Zusammenfassung in `PROGRESS.md`; offene Punkte nach `docs/backlog.md`.

---

## 11. Bekannte Lücken und offene Punkte (keine Fehler, aber wissenswert)

- **Gitea, GitLab, GitHub Enterprise** sind nur gegen nachgebaute Antworten geprüft (D-39), GitHub-Antwortformen ebenso – ein Lauf gegen die echten Dienste war in der Umgebung nicht möglich bzw. nicht gewollt (keine echten Netzaufrufe in Tests).
- **Entwurf ohne Sync:** Schlägt nach dem Anlegen eines Entwurfs „From repository“ das Speichern des Syncs fehl (nur bei einem Datenbankfehler), bleibt der Entwurf ohne Sync zurück; der Sync lässt sich von seiner Seite aus einrichten.
- **Pausen des Schedulers** (Rate-Limit eines Hosts) stehen nur im Arbeitsspeicher; nach einem Neustart fragt der erste Check erneut und bekommt die Auskunft wieder.
- **`docs/architecture.md`** ist nicht aktuell (8.5); die Pakete aus 6.1 (auch `netguard`, `transfer`, `smartimport`, `urlimport`, `blueprint`) fehlen dort.
- **`README.md`** ist nicht aktuell (8.5).
- **`backup_*`-Einstellungen** sind ohne Funktion (8.1).
- Der **Browser-Passwortmanager** kann anbieten, ein eingegebenes Sync-Token als Passwort zu speichern (Feld ist `type="password"`); das Feld wird aber nicht mehr mit dem Anmeldepasswort vorbefüllt (D-44).
- Das **Docker-Image** wurde zuletzt in Phase 0 gebaut und geprüft; seither nur die Binary. Vor 8.3/8.6 neu bauen.

- **Library-Export** („Export as ZIP“ in der Library laut Mockup) ist nicht gebaut – keine der drei Ebenen aus 7.1 (D-50).
- **Import großer Einträge:** mehr als 100 Dateien plus Bilder in einem Eintrag scheitern beim Import an `uploads.MaxOpen` (Meldung wird angezeigt).
- **URL-Import:** liest nur UTF-8 (andere Zeichensätze bräuchten `x/text`); was eine Seite erst per JavaScript baut, sieht er nicht; Bilder werden nicht geladen (D-53).
- **Smart Import:** Markierungen zeigen, was der Parser erkannt hat, auch wenn das Feld schon von Hand gefüllt war; „Suggest fields“ hat kein eigenes Rate-Limit (ein Aufruf kostet im schlimmsten Fall ≈ 80 ms, Benchmark `BenchmarkLongText`).
---

## 12. Wo steht was

| Suche | Ort |
|---|---|
| Aufgaben, DoD, Annahmen | `ROADMAP.md` |
| Arbeitsregeln | `CLAUDE.md` |
| Anforderungen | `docs/zwischenstand.md` |
| Design | `docs/design-guide.md`, `docs/design/mockups/`, `docs/skills/design-pass.md` |
| Verlauf je Aufgabe | `docs/PROGRESS.md` (neueste oben) |
| Entscheidungen D-1 … D-54 | `docs/decisions.md` |
| Nicht anfangen | `docs/backlog.md` |
| Routen | `internal/web/server.go` |
| Rechte | `internal/authz/authz.go` |
| Meldungstexte | `internal/web/flash.go` |
| Limiter | `internal/web/limits.go` |
| Seiten-Matrix | `internal/web/review4_test.go` (`pageMatrix`) |
| Prüf-Skript | `scripts/check.sh` |
| CI | `.github/workflows/ci.yml` |
| Beispiel-Config | `deploy/flowshelf.example.toml` |
