# FlowShelf – Roadmap

> **Für Claude Code:** Diese Datei wird mit `/goal` abgearbeitet. Arbeitsregeln stehen in [`CLAUDE.md`](CLAUDE.md), sie gelten immer.
> Arbeite **strikt von oben nach unten**. Eine Aufgabe ist erst erledigt (`- [x]`), wenn ihre **Definition of Done (DoD)** erfüllt und nachgewiesen ist.
> Was **nicht** zum Ziel gehört, steht in [`docs/backlog.md`](docs/backlog.md) – nicht anfangen.

**Quellen der Wahrheit:** [`docs/zwischenstand.md`](docs/zwischenstand.md) (Anforderungen & Entscheidungen), [`docs/design-guide.md`](docs/design-guide.md) (Design), [`docs/design/mockups/`](docs/design/mockups/) (Referenz-Screens).

---

## Annahmen für offene Punkte

Diese Punkte waren bei Erstellung der Roadmap noch offen. Bis der Nutzer sie ändert, gelten diese Defaults. **Nicht nachfragen, umsetzen.**

| Offener Punkt | Default |
|---|---|
| Sichtbarkeit pro Kategorie | **Ja.** Kategorie hat Sichtbarkeit `inherit` / `members` / `roles:<liste>`. Ein Eintrag kann nie sichtbarer sein als seine Kategorie (strengere Regel gewinnt). Vererbung an Unterkategorien. |
| Schrift | System-Font-Stack aus dem Design-Guide. Keine externen Fonts. |
| Dark Mode | Tokens aus dem Design-Guide übernehmen, Umschalter in Settings + Account-Menü (`system` / `light` / `dark`). |
| Navbar auf schmalen Screens | Unter `--bp-md` klappen die Items in ein `<details>`-Menü. Navbar ist **nicht** sticky. |
| Globale Suche | Ja: Such-Icon in der Navbar → `/search` (FTS5 über Titel, Beschreibung, Tags, Autor). |
| Vorschaubild-Format | Überall 16:10. Quadratische Bilder (z. B. Musik-Cover) werden mit `object-fit: contain` auf `--tonal` gezeigt. |
| Icons | Lucide (ISC-Lizenz), nur benötigte Icons als Inline-SVG im Repo, kein CDN. |
| Viele Hauptkategorien | Liste im Kategorie-Viewer scrollt ab ca. 8 Einträgen innerhalb der Karte (`max-height` + `overflow:auto`). |
| Leere Zustände, Skeletons, Fehlerseiten | Nach den Regeln im Design-Guide umsetzen. |
| Login, Registrierung, Favorites, Collections, Moderation, Admin-Bereiche | Nicht gemockt → aus den Design-Tokens und vorhandenen Komponenten ableiten, im Stil der Mockups. |

---

## Phase 0 – Fundament

- [x] **0.1 Projektgerüst.** Go-Modul `github.com/xypep/flowshelf`, Ordnerstruktur (`cmd/flowshelf`, `internal/…`, `web/templates`, `web/static`, `migrations`), `Makefile` mit `generate`, `build`, `test`, `lint`, `run`. `.gitignore`, `.editorconfig`.
  - DoD: `make build` erzeugt eine Binary; `go vet ./...` sauber; Struktur in `docs/architecture.md` beschrieben.
- [x] **0.2 Konfiguration.** Laden aus Datei (`/config/flowshelf.toml` o. ä.) + Umgebungsvariablen (Env gewinnt). Mindestens: `ACCESS_MODE` (`private`/`public`), `REGISTRATION` (`invite`, `approval`, `invite+approval`, `closed`), `DATA_DIR`, `LISTEN_ADDR`, `BASE_URL`, `UPLOAD_MAX_BYTES` (Default 5 GB), `SECRET_KEY`. Validierung mit klaren Fehlermeldungen beim Start.
  - DoD: Unit-Tests für Defaults, Overrides, ungültige Werte. Beispiel-Config `deploy/flowshelf.example.toml`.
- [x] **0.3 Datenbank.** SQLite (WAL, Foreign Keys an, Busy-Timeout), Migrationssystem (versionierte SQL-Dateien, beim Start automatisch), typsicherer Zugriff (`sqlc` oder gleichwertig).
  - DoD: Migrationen laufen idempotent; Test mit frischer und bestehender DB.
- [x] **0.4 HTTP-Server & Frontend-Basis.** Router (`chi`), `templ`, **HTMX lokal vendored** (kein CDN), `base.css` mit allen Design-Tokens aus dem Design-Guide (hell + dunkel), Layout-Template mit Navbar-Platzhalter, statische Dateien mit Cache-Headern + gzip/brotli, Security-Header (CSP ohne Inline-Skripte außer dem Theme-Snippet per Hash/Nonce).
  - DoD: `GET /` liefert eine Seite im Design-Grundton; Test prüft Statuscode, Content-Type, Security-Header.
- [x] **0.5 Docker.** Multi-Stage-Dockerfile, schlankes Runtime-Image (inkl. libvips), läuft als Non-Root-User, Volumes `/data` und `/config`, `HEALTHCHECK` auf `/healthz`. `deploy/docker-compose.yml` mit **genau einem** Service.
  - DoD: `docker build` erfolgreich (falls Docker in der Umgebung fehlt: im PROGRESS-Log vermerken und Dockerfile sorgfältig gegen die Doku prüfen). `/healthz` getestet.
- [x] **0.6 CI.** GitHub Actions: `go vet`, `go test ./...`, `templ generate` + Diff-Check, Build.
  - DoD: Workflow-Datei vorhanden und syntaktisch valide.
- [x] **0.7 Phasen-Review 0.** Alle Tests grün, `PROGRESS.md` aktualisiert, offene Probleme behoben oder im Log dokumentiert.

## Phase 1 – Konten, Rollen, Zugang

- [x] **1.1 Benutzer & Passwörter.** Tabelle Users (Benutzername, optionale E-Mail, Passwort-Hash mit argon2id, Status `pending`/`active`/`disabled`, Rolle). Validierung (Benutzername, Passwortlänge).
  - DoD: Tests für Hashing, Validierung, Statuswechsel.
- [x] **1.2 Ersteinrichtung.** Ist kein Admin vorhanden, führt jede Anfrage auf `/setup` → ersten Admin anlegen. Danach ist `/setup` gesperrt.
  - DoD: Integrationstest des kompletten Ablaufs.
- [x] **1.3 Sessions & CSRF.** Login/Logout, sichere Session-Cookies (HttpOnly, SameSite=Lax, Secure wenn HTTPS), Session-Ablauf, CSRF-Schutz für alle schreibenden Requests (auch HTMX).
  - DoD: Tests für Login, falsches Passwort, abgelaufene Session, fehlendes CSRF-Token → 403.
- [x] **1.4 Rollen & Rechte.** Rollen `Admin`, `Moderator`, `Uploader`, `Viewer` + 2 umbenennbare Platzhalter-Rollen (Mitgliedsrechte). Zentrale Rechteprüfung (eine Stelle, kein Streuen von `if role ==`).
  - DoD: Tabellengetriebene Tests: jede Rolle × jede Aktion.
- [x] **1.5 Registrierung.** Einladungslinks (Ablaufdatum, Einmal-Nutzung), Registrierung mit Admin-Freigabe, Admin legt Konten direkt an. Verhalten gemäß `REGISTRATION` aus der Config.
  - DoD: Tests für jeden Modus.
- [x] **1.6 Zugangsmodus.** `private`: alles nur für Angemeldete. `public`: öffentliche Einträge ohne Login sichtbar.
  - DoD: Tests für beide Modi.
- [x] **1.7 Spam-Schutz Basis.** Rate Limiting (Login, Registrierung, Kommentare, Uploads), Honeypot-Feld in Registrierung.
  - DoD: Tests, die das Limit auslösen.
- [x] **1.8 Seiten.** Login, Registrierung, Setup, Einladung annehmen – im Design-Stil.
- [x] **1.9 Phasen-Review 1.**

## Phase 2 – Kategorien & Einträge (Kern)

- [x] **2.1 Kategorie-Baum.** Beliebige Tiefe, Sortierung, Slug-Pfade (`/c/games/minecraft/schematics`), nur Admins verwalten. Sichtbarkeit pro Kategorie (siehe Annahmen).
  - DoD: Tests für Baumoperationen (anlegen, verschieben, löschen mit Schutz bei Inhalt) und Sichtbarkeits-Vererbung.
- [x] **2.2 Felder pro Kategorie.** Admin definiert Felder (Typen: Text, Zahl, Auswahl, Mehrfachauswahl, Ja/Nein, Maße B×H×T), Pflicht/optional, Reihenfolge, Vererbung an Unterkategorien. Werte filterbar.
  - DoD: Tests für Definition, Validierung von Werten, Filterabfragen.
- [x] **2.3 Tags.** Freie Tags, normalisiert (klein, getrimmt), Autovervollständigung.
- [x] **2.4 Einträge.** CRUD, Titel, Markdown-Beschreibung (sicher gerendert, kein rohes HTML), Kategorie, Felder, Tags, Sichtbarkeit (`public`/`unlisted`/`private`), Entwurf, Felder „Original-Autor“, „Quelle“, „Lizenz“, YouTube-Links (nur Link + Thumbnail, kein Player), Schalter „Download ohne Konto erlaubt“ pro Eintrag. **Upload standardmäßig privat.**
  - DoD: Tests für Rechte (wer darf was sehen/ändern), Sichtbarkeitsregeln inkl. Kategorie-Sichtbarkeit, Markdown-Sanitizing.
- [x] **2.5 Suche.** FTS5 über Titel, Beschreibung, Tags, Autor; respektiert Sichtbarkeit.
  - DoD: Tests inkl. „privater Eintrag taucht nicht auf“.
- [x] **2.6 Phasen-Review 2.**

## Phase 3 – Dateien, Bilder, Versionen

- [x] **3.1 Speicher.** Content-Addressed Storage (SHA-256) unter `DATA_DIR`, Deduplizierung, Referenzzählung, Aufräumen verwaister Dateien.
  - DoD: Tests für Dedup und Aufräumen.
- [x] **3.2 Fortsetzbare Uploads.** Chunked Upload (z. B. tus-Protokoll), streamt auf die Platte (nie ganze Datei im RAM), Abbruch + Fortsetzen, Fortschritt.
  - DoD: Test mit großer Datei (mehrere hundert MB, synthetisch) und simuliertem Abbruch; RAM bleibt flach.
- [x] **3.3 Limits & Kontingente.** Globales Limit (Config), Limit pro Kategorie, Kontingent pro Rolle, erlaubte Dateitypen.
  - DoD: Tests für jede Grenze.
- [x] **3.4 Bild-Pipeline.** libvips: Vorschaubilder in mehreren Größen als AVIF + WebP, 16:10-Zuschnitt für Karten, EXIF entfernen. Video/Audio werden **nicht** neu kodiert.
  - DoD: Tests mit Beispielbildern; Ausgabegrößen geprüft.
- [x] **3.5 Downloads.** HTTP Range (fortsetzbar), korrekte Header, Download-Zähler, Prüfung von Rechten + „Download ohne Konto“.
  - DoD: Tests für Range-Requests und Rechte.
- [x] **3.6 Versionen.** Versionen pro Eintrag mit Changelog; Versionshistorie pro Eintrag an-/abschaltbar (aus = nur neueste behalten).
- [x] **3.7 Phasen-Review 3.**

## Phase 4 – Oberfläche nach Design

Jede Seite folgt `docs/design-guide.md` und dem passenden Mockup. Responsiv, barrierearm (Labels, Fokus, 44px-Klickflächen, Kontrast), HTMX statt SPA, JS nur wo der Guide es erlaubt.

- [x] **4.1 Navbar + Account-Menü** (inkl. Theme-Umschalter, Overflow-Menü auf schmalen Screens, Such-Icon).
- [x] **4.2 Home:** Kategorie-Viewer, Featured (Popular/Trending, verifizierte bevorzugt, angepinnte als Hero), „Roll the dice“, „Load more“.
- [x] **4.3 Kategorie-Ansicht:** Breadcrumb, Unterkategorie-Chips, Filter (Felder, Tags, Verified), Sortierung, Raster, Seitenwechsel – Filter per HTMX mit URL-Zustand.
- [x] **4.4 Detailseite:** Galerie, Download-Box, Versionen, Sync-Status-Platzhalter, Beschreibung, Felder, Tags, Kommentare-Platzhalter, ähnliche Einträge.
- [x] **4.5 Upload/Bearbeiten:** Formular mit Kategorie-Feldern, Tags als Chips, Dropzone mit Fortschritt, Vorschaubilder, YouTube-Link, Sichtbarkeit, „Save draft“ / „Publish entry“.
- [x] **4.6 Library, Profil, Favorites, Collections** (Favorites/Collections zunächst als Seiten-Gerüst, Logik in Phase 5).
- [x] **4.7 Stats & Settings** (General: Zugangsmodus-Anzeige, Registrierung, Upload-Limit, Theme; Admin-Bereiche: Users & Roles, Categories & Fields).
- [x] **4.8 Zustände:** leere Zustände, Skeletons, Fehlerseiten (404/403/500), Toasts, `prefers-reduced-motion`.
  - DoD Phase 4 gesamt: Handler-Tests für jede Seite (Status, Rechte, wichtige Inhalte); jede Seite ohne JS benutzbar (außer Smart Import/Dropzone); kein externer Request beim Laden (Fonts, CDN, Tracker).
- [x] **4.9 Phasen-Review 4.**

## Phase 5 – Community & Moderation

- [x] **5.1 Kommentare** (Markdown-light, sanitisiert, Bearbeiten/Löschen, Rate Limit).
- [x] **5.2 Favoriten & Sammlungen** (öffentlich/privat).
- [x] **5.3 Verifizierung** (nur Admin/Moderator), Filter „Verified only“, Badge.
- [x] **5.4 Anpinnen & Featured-Ranking** (Beliebtheit + Trending mit Zeitabfall, Bonus für verifiziert, Admin-Pins oben).
- [x] **5.5 Melden & Moderations-Warteschlange** (Gründe, Status, Aktionen: ausblenden, löschen, verwerfen).
- [x] **5.6 Kategorie-Vorschläge** mit kleiner Diskussion; Admin nimmt an/lehnt ab.
- [x] **5.7 Ähnliche Einträge** (gleiche Kategorie + Tag-Überschneidung).
- [x] **5.8 Statistiken** (Views mit einfacher Bot-/Duplikat-Filterung, Downloads, Favoriten; Stats-Seite mit serverseitigem SVG-Diagramm).
  - DoD Phase 5: Tests für Rechte und Kernlogik jeder Funktion.
- [x] **5.9 Phasen-Review 5.**

## Phase 6 – Repo-Sync

- [x] **6.1 Provider-Schnittstelle** (GitHub zuerst; Forgejo/Gitea und GitLab über dieselbe Schnittstelle).
- [x] **6.2 Sync-Logik:** Releases **und** Dateien/Pfade, nur bei Änderungen aktualisieren (ETag/Commit-SHA/Release-ID), neue Version anlegen, Changelog aus Release-Notes.
- [x] **6.3 Einstellungen:** globaler Schalter, Intervall pro Eintrag, Token für private Repos (verschlüsselt gespeichert mit `SECRET_KEY`).
- [x] **6.4 Scheduler** im Prozess; holt verpasste Prüfungen nach dem Start nach (Server läuft nicht 24/7); Backoff bei Fehlern; respektiert API-Rate-Limits.
- [x] **6.5 UI:** „From repository“-Tab im Upload, Sync-Status auf Detailseite und in der Library.
  - DoD Phase 6: Tests mit gemockten Provider-APIs (keine echten Netzaufrufe in Tests).
- [x] **6.6 Phasen-Review 6.**

## Phase 7 – Export & Import

> **Neu (2026-12-17, aus Review `review/2026-12-17` und Planung im Chat):** Aufgaben 7.0a–7.0g kommen **vor 7.1**. Funde-IDs (F-…) beziehen sich auf `docs/review/REPORT.md` im Branch `review/2026-12-17` (`git show origin/review/2026-12-17:docs/review/REPORT.md`).
> Punkte mit „**Annahme**“ sind Defaults des Planungs-Chats; der Nutzer kann sie noch ändern.

- [x] **7.0a Screenshot aus der Zwischenablage:** Im Upload-/Bearbeiten-Formular fügt **Strg+V** (Paste-Event, `clipboardData.files`) ein Bild als Vorschaubild hinzu – derselbe tus-Weg wie Drag & Drop, nur in `upload.js`. Sichtbarer Hinweis „Paste a screenshot with Ctrl+V“ an der Bilder-Dropzone. Nicht-Bilder in der Zwischenablage werden ignoriert; Text-Einfügen in Eingabefeldern bleibt unberührt.
  - DoD: Browser-Durchlauf (Playwright, synthetisches Paste-Event mit PNG) legt ein Vorschaubild an; Hinweis sichtbar; normales Einfügen in Textfelder unverändert.
- [x] **7.0b Text-Inhalte mit Copy-Button (erstes Format: Factorio-Blueprint-String):** Ein Eintrag kann neben Dateien **Text-Inhalte** haben (Titel optional, Text, Format). Ablage als Text in der DB (keine Datei), versioniert wie Dateien. Anzeige auf der Detailseite als Box mit gekürzter Vorschau, großem Button „Copy blueprint“ (bzw. „Copy text“) und Nebenaktion „Download as .txt“. Format „Factorio blueprint“: beim Speichern prüfen (Versions-Byte, base64, zlib, JSON; auch unkomprimiertes JSON akzeptieren), kaputte Strings mit klarer Meldung ablehnen, Metadaten auslesen (Label, Blueprint/Buch, Anzahl Blueprints, Anzahl Entities, Spielversion) und anzeigen. Grenzen: Größe je Text (z. B. 2 MB) und entpackte Größe begrenzen (Zip-Bombe). **Kein** Renderer.
  - **Annahme:** Text-Inhalte sind **pro Kategorie freischaltbar** (Admin, vererbt an Unterkategorien), Standard aus.
  - DoD: Parser-Tests mit echten Strings (Blueprint, Buch, 2.0-JSON, kaputt, zu groß/entpackt zu groß); Rechte-/Sichtbarkeitstests; Seiten in `pageMatrix`; Copy funktioniert ohne Framework (bestehendes Copy-Link-Muster), ohne JS bleibt „Download as .txt“.
- [x] **7.0c Download-Box vereinheitlichen (F-O1):** Hat die aktuelle Version mehrere Dateien/Text-Inhalte, gibt es trotzdem einen Primary „Download vX (ZIP)“ (gestreamt, nutzt die Bausteine von 7.1 bzw. wird mit 7.1 zusammen gebaut); Favorit/Sammlung immer als Icon-Buttons mit `aria-label` neben dem Primary, Dateiliste darunter. Diese Aufgabe darf **zusammen mit 7.1** abgeschlossen werden.
- [x] **7.0d „All“-Chip (F-O2):** Hat eine Kategorie keine Unterkategorien, entfällt die Chip-Reihe; der Breadcrumb führt nach oben.
- [x] **7.0e Admin-Sicht in Listen (F-Y4):** **Annahme (Variante b):** Kategorie-Listen, Home, Suche und Zähler zeigen Admins/Moderatoren **dasselbe wie Mitgliedern**; fremde Entwürfe/private/unlisted Einträge erscheinen nur in Moderation, Library des Besitzers und per Direktlink. D-13 und Code-Kommentar angleichen, neue Entscheidung in `decisions.md`.
- [x] **7.0f Speicher (F-O4):** `GOMEMLIMIT` (Ausgangswert 80 MiB, als Config/Env überschreibbar) im Dockerfile/Compose bzw. per `debug.SetMemoryLimit` beim Start; Messung vorher/nachher (frisch, nach 20 Logins, nach Uploads) in `PROGRESS.md`.
- [x] **7.0g Phasen-Review 7.0:** Durchlauf im echten Prozess in vier Größen (HANDOVER 8.3) für alle geänderten Seiten.

- [x] **7.1 Natives ZIP-Format** (versioniertes Manifest + Dateien) für **Eintrag**, **Kategorie** und **gesamte Instanz**. Export und Import sind symmetrisch. Text-Inhalte (7.0b) gehören ins Manifest.
  - **Annahme Instanz-Export:** enthält Passwort-Hashes und Sync-Tokens (versiegelt, nur mit demselben `SECRET_KEY` lesbar), damit eine Wiederherstellung vollständig ist. Die Datei wird in UI und Dateiname klar als vertraulich gekennzeichnet (z. B. `…-instance-CONFIDENTIAL.zip`), Export nur für Admins mit erneuter Passwort-Eingabe. Eintrags-/Kategorie-Export enthalten **keine** Konten-Daten.
  - DoD: Round-Trip-Tests (Export → Import → identischer Inhalt) auf allen 3 Ebenen.
- [x] **7.2 Smart Import:** Text einfügen → markieren → Feld-Button → Feld befüllt (Vanilla-JS, ca. 30–50 Zeilen); Parser schlägt Zuordnungen vor; Nicht-Erkanntes landet in der Beschreibung. Alles in einem bearbeitbaren Formular, nichts wird ungeprüft gespeichert.
  - DoD: Parser-Unit-Tests mit Beispieltexten (Deutsch + Englisch).
- [x] **7.3 URL-Import** über HTML + OpenGraph/schema.org (**kein** Headless-Browser), Felder Quelle/Original-Autor werden befüllt.
- [x] **7.4 Phasen-Review 7.**

## Phase 8 – Betrieb & Abschluss

- [x] **8.1 Automatische Backups** (SQLite-Online-Backup + Datei-Index, Aufbewahrung konfigurierbar) und Wiederherstellung dokumentiert.
- [x] **8.2 Sicherheits-Review:** Rechteprüfung aller Routen, Upload-Pfade (kein Path Traversal), Content-Type-Sniffing, CSP, Rate Limits, Geheimnisse nie im Log.
- [x] **8.3 Performance-Check:** Leerlauf-RAM des Containers messen und in `PROGRESS.md` notieren (Ziel < 100 MB); Seiten-Gewicht der Home-Seite notieren. Zusätzlich messen: RAM **nach** 20 Logins und nach Uploads (15 min später erneut), RAM **während** eines 2-GB-Uploads, **Spitzen-RAM der libvips-Unterprozesse** beim Umrechnen großer Bilder, Plattenverbrauch je Vorschaubild (Original + Varianten).
- [ ] **8.4 Smoke-Test `scripts/smoke.sh`:** startet die Binary mit frischem `DATA_DIR`, führt Setup durch, legt Kategorie + Eintrag an, lädt Datei hoch, lädt sie wieder herunter, prüft Inhalt, exportiert ZIP, importiert es in eine zweite Instanz. Exit 0 = Erfolg.
- [ ] **8.5 Dokumentation:** `README.md` (Was, Installation mit Docker, Konfiguration, Backup/Restore, Update), `docs/architecture.md` aktuell.
- [ ] **8.6 Abschluss-Review:** alle Phasen-Reviews grün, `go vet ./...`, `go test ./...`, `scripts/smoke.sh` grün, `PROGRESS.md` mit Zusammenfassung, offene Punkte nach `docs/backlog.md`.
