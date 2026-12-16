# Fortschritt

Wird von Claude Code nach jeder Aufgabe ergänzt. Neueste Einträge **oben**.

## Blockiert

_Aufgaben, die ohne den Nutzer nicht weitergehen (mit Grund)._

-

## Log

<!-- Format:
### YYYY-MM-DD – <Aufgaben-ID> <Titel>
- **Gemacht:** …
- **Geprüft:** Befehle + Ergebnis (z. B. `go test ./...` → ok)
- **Auffälligkeiten:** … (oder „keine“)
-->

### 2026-12-16 – 2.1 Kategorie-Baum
- **Gemacht:** Migration `0005_categories.sql` (Pfad-Spalte, Position, Sichtbarkeit, Rollen-Tabelle). Paket `internal/categories`: Baum beliebiger Tiefe, Slug-Bildung, Anlegen, Bearbeiten, Verschieben (mit Teilbaum), Reihenfolge, Löschen nur wenn leer, wirksame Sichtbarkeit je Kategorie. `authz.Audience`/`CanSee` als zentrale Regel. Web: Verwaltung unter `/settings/categories` (nur Admin) mit Baum, Formular und Bearbeiten-Seite; Kategorie-Seiten unter `/c/<pfad>` mit Breadcrumb und Unterkategorien; Startseite listet die sichtbaren Hauptkategorien; Reiter „Users & roles / Categories“ in den Einstellungen. Gemeinsamer Fehlertyp nach `internal/validation` ausgelagert. Entscheidung D-10.
- **Geprüft:** `go vet ./...` und `go test ./...` fehlerfrei (13 Pakete). Service-Tests: Anlegen (Pfade, 25 Ebenen tief, 13 ungültige Eingaben), Reihenfolge, Verschieben mit Teilbaum, Zyklus-Schutz, Adress-Kollision, Slug-Änderung, Löschschutz bei Unterkategorien **und** bei abgelegten Inhalten (Fremdschlüssel), Sichtbarkeits-Vererbung als Matrix (9 Kategorien × 6 Rollen), Sichtbarkeit nach Verschieben, Slug-Tabellen. HTTP-Tests: Rechte (anonym/Moderator auf allen Routen), Anlegen, Fehlerformular, Bearbeiten/Verschieben, Reihenfolge, Löschen, Escaping von Namen, Seiten per Slug-Pfad, Sichtbarkeit je Rolle (verborgene Seite ist nicht von fehlender unterscheidbar), privater Modus. Browser-Durchlauf (hell, dunkel/390 px): keine Konsolenfehler, keine externen Requests, kein horizontales Scrollen, alle Klickflächen ≥ 44 px.
- **Auffälligkeiten:** Bei der Sichtprüfung behoben: aktiver Reiter war nicht markiert. Der Löschschutz „Kategorie enthält Einträge“ ist über einen Stellvertreter-Fremdschlüssel getestet; mit der Eintrags-Tabelle (2.4) kommt ein Test am echten Objekt dazu. **Fehler im Ablauf:** Commit `8d20488` (diese Aufgabe) wurde gepusht, obwohl genau dieser neue Löschschutz-Test noch fehlschlug – das Prüfergebnis war durch eine Pipe im Befehl verdeckt, die Checkbox damit einen Commit lang zu früh gesetzt. Der Test hatte einen echten Fehler gefunden: SQLite meldet einen Verstoß gegen `ON DELETE RESTRICT` mit einem anderen Fehlercode als sonstige Fremdschlüssel-Verstöße, `db.IsForeignKeyViolation` erkannte ihn nicht (Folge wäre eine 500-Seite statt der Meldung „Kategorie nicht leer“ gewesen). Im direkt folgenden Commit behoben und mit `TestConstraintErrorClassification` (9 Fälle) abgesichert; danach `go vet ./...` und `go test ./...` fehlerfrei. Die Hilfsskripte für Abhaken und Commit führen die Prüfungen jetzt selbst aus und brechen bei Rot ab.

### 2026-12-16 – 1.9 Phasen-Review 1
- **Gemacht:** Phase 1 komplett durchgesehen (Sessions, CSRF, Rechteprüfung, Registrierung, Zugangsmodus, Limits, Seiten). Zwei Härtungen aus der Durchsicht umgesetzt: (1) alle Seiten senden `Cache-Control: no-store` (statische Dateien behalten ihr langes Caching), (2) wer sich erneut anmeldet, beendet die bisherige Session des Browsers. `docs/architecture.md` um `internal/registration` und `internal/ratelimit` ergänzt.
- **Geprüft:** `go vet ./...`, `go test ./...` und `go test -race -count=1 ./...` fehlerfrei (11 Pakete mit Tests). Neue Tests `TestPagesAreNeverCached`, `TestSigningInAgainEndsThePreviousSession`. GitHub Actions auf `dev`: die Läufe zu 1.5, 1.6 und 1.7 sind grün (`success`). Gegengeprüft: keine Rolle wird außerhalb von `internal/authz` verglichen, Token (Session, Einladung) liegen nur als Hash in der Datenbank und tauchen nicht im Log auf (Log nutzt das Routen-Muster), jede schreibende Route verlangt ein CSRF-Token.
- **Auffälligkeiten:** Offen und bewusst verschoben: Passwort ändern / Profil (kommt mit den Einstellungen in 4.8, dort werden andere Sessions beendet); Theme-Umschalter (4.8/4.9); Limits für Kommentare und Uploads hängen noch an keiner echten Route (3.2, 5.1). `trust_proxy` wirkt bisher nur auf die Adresse fürs Rate Limiting.

### 2026-12-16 – 1.8 Seiten
- **Gemacht:** Login, Registrierung, Setup und „Einladung annehmen“ gegen den Design-Guide geprüft und nachgezogen: schmales einspaltiges Layout mit Panel, Labels über den Feldern, Hinweise darunter, Fehler am Feld (`aria-describedby`, `aria-invalid`), Hinweisbox für Formularfehler (`role=alert`), genau ein Primary-Button mit Verb + Objekt. Kleine Buttons haben jetzt 44 px Klickfläche. Der „Sign in“-Link der Navbar entfällt dort, wo er nichts Neues bietet (Login, Setup, Hinweisseiten mit eigenem „Sign in“). Hinweisseiten (ungültige/benutzte/abgelaufene Einladung, Registrierung geschlossen) haben eine Überschrift, einen Satz, eine Aktion.
- **Geprüft:** `go vet ./...` und `go test ./...` fehlerfrei. Neuer Regeltest `TestAuthPagesFollowTheDesignRules` für alle vier Seiten (eine `h1`, Titel, Label je Feld, kein Placeholder als Label, Autocomplete, genau ein Primary-Button, CSRF-Feld, kein Inline-Style/-Handler), dazu `TestFieldErrorsAreAnnouncedAndLinked`, `TestFormLevelMessagesAreAlerts`, `TestInviteProblemPagesOfferAWayOn`. Browser-Durchlauf (Playwright) über 11 Zustände in hell, dunkel und 390 px: kein horizontales Scrollen, keine Klickfläche unter 44 px, keine externen Requests, Konsole nur mit den erwarteten 401/404/422-Antworten.
- **Auffälligkeiten:** Login/Registrierung sind im Design-Guide ausdrücklich „nicht gestaltet“ – die Seiten folgen den allgemeinen Formular-Regeln. „Spinner im Button während des Requests“ ist für diese klassischen Formulare nicht umgesetzt: das bräuchte eigenes JS, das der Guide hier nicht vorsieht; bei HTMX-Formularen (ab Phase 4/5) kommt es über `hx-disabled-elt`.

### 2026-12-16 – 1.7 Spam-Schutz Basis
- **Gemacht:** Paket `internal/ratelimit` (Token-Bucket im Speicher, begrenzte Schlüsselzahl, `Allow`/`Reset`/`Sweep`). `internal/web/limits.go`: Limiter für Login (pro Adresse und pro Adresse+Benutzername), Registrierung, Kommentare, Uploads; Middleware `rateLimit`, `clientIP` (wertet `trust_proxy` aus, IPv6 als /64). Login-Formular nennt bei 429 die Wartezeit, `Retry-After` gesetzt. Honeypot-Feld `website` wird ausgewertet. Stündliches Aufräumen der Limiter. Entscheidung D-9.
- **Geprüft:** `go vet ./...` und `go test ./...` fehlerfrei (11 Pakete), `internal/ratelimit` zusätzlich mit `-race`. Tests, die das Limit auslösen: `TestLoginLimitPerAccount` (6. Versuch → 429, richtiges Passwort währenddessen abgelehnt, andere Adresse/anderes Konto frei, nach Wartezeit frei), `TestLoginLimitPerAddress` (21. Versuch), `TestRegistrationLimit` (11. Registrierung), `TestInvalidRegistrationsCountTowardsTheLimit`, `TestCommentAndUploadLimits` (11. bzw. 61. Anfrage, zweites Mitglied unberührt), `TestForgedForwardedHeaderDoesNotResetTheLimit`. Honeypot: `TestHoneypotStopsRegistration` (kein Konto, Einladung bleibt gültig), `TestRegisterFormContainsHiddenHoneypot`. Dazu `TestClientIP` (12 Fälle) und 10 Tests im Limiter-Paket.
- **Auffälligkeiten:** Kommentar- und Upload-Routen gibt es noch nicht: ihre Limits sind über die Middleware getestet und werden in 3.2 (Uploads) und 5.1 (Kommentare) an die echten Routen gehängt und dort erneut über HTTP geprüft.

### 2026-12-16 – 1.6 Zugangsmodus
- **Gemacht:** `authz.CanBrowse` als zentrale Regel, Middleware `accessGate` für jede Anfrage. `private`: ohne Anmeldung nur Login, Registrierung, Einladungslink, Setup, Healthcheck und statische Dateien; alles andere (auch unbekannte Adressen) führt zur Anmeldung. `public`: Besucher dürfen stöbern, Mitglieder-/Admin-Bereiche bleiben geschützt. `X-Robots-Tag: noindex` im privaten Modus. Entscheidung D-8.
- **Geprüft:** `go vet ./...` und `go test ./...` fehlerfrei. Neue Tests für beide Modi: `TestPrivateModeIsMembersOnly` (7 Adressen → Login mit `next`, POST → 401, HTMX → `HX-Redirect`, offene Pfade 200, nach Login 200/404/403, nach Logout wieder zu), `TestPrivateModeInviteLinksStayReachable`, `TestPrivateModeDoesNotTrustBadSessions` (gefälschtes Cookie, gesperrtes Konto), `TestPublicModeLetsVisitorsBrowse`, `TestSetupComesBeforeTheAccessGate`, `TestSearchEnginesAreKeptOutOfPrivateInstances`, `TestCanBrowse`.
- **Auffälligkeiten:** 7 bestehende Tests, die Seiten anonym abrufen (Startseite, 404, 405, Kompression, Theme), laufen jetzt ausdrücklich im Modus `public` – ihre Prüfungen sind unverändert; der private Fall hat eigene Tests. „Öffentliche Einträge ohne Login sichtbar“ kann erst mit Einträgen (2.4) am Objekt geprüft werden; dort kommen Tests für beide Modi dazu.

### 2026-12-16 – 1.5 Registrierung
- **Gemacht:** Migration `0004_invites.sql`, Paket `internal/registration` (Einladungen anlegen/prüfen/widerrufen/aufräumen, `Register` für alle vier Modi, Token nur als Hash, Einlösen in derselben Transaktion wie die Kontoerstellung). Web: `/register`, `/invite/{token}`, Verwaltung `/settings/users` (Freigeben, Ablehnen, Sperren, Entsperren, Rolle ändern, Konto direkt anlegen, Platzhalter-Rollen, Einladungen anlegen/widerrufen), Flash-Meldungen per Cookie, Copy-Link-Button (`app.js`), Datums-/Zahlenformatierung in `web/templates/format.go`. Stündlicher Hintergrundjob löscht alte Einladungen. Tabellen stapeln sich auf schmalen Bildschirmen zu Karten. Entscheidung D-7.
- **Geprüft:** `go vet ./...` und `go test ./...` fehlerfrei (10 Pakete). Service-Tests: Tabelle über alle Modi, Einmal-Nutzung auch bei 8 gleichzeitigen Anfragen, Ablauf, Widerruf, gefälschte Token, Aufräumen. HTTP-Tests: je ein Test pro Modus (`invite`, `approval`, `invite+approval`, `closed`) über den kompletten Ablauf, dazu Validierung behält Einladung, Link nur einmal sichtbar (`no-store`), Rechte (anonym 401, Moderator 403 auf allen 9 Schreibrouten), letzter Admin, Rollenwechsel, Platzhalter-Rollen, kein Admin per Einladung. Browser-Durchlauf (Playwright, hell/dunkel/390 px): keine Konsolenfehler außer den erwarteten 403/422-Antworten, keine externen Requests, kein horizontales Scrollen, Copy-Link schreibt den Link in die Zwischenablage.
- **Auffälligkeiten:** Bei der Sichtprüfung gefunden und behoben: Aktions-Buttons der Tabellen waren auf Mobil abgeschnitten; doppelter Abstand in Formularen durch versteckte Felder. Das Honeypot-Feld `website` ist im Formular, wird aber erst in 1.7 ausgewertet.

### 2026-12-16 – 1.4 Rollen & Rechte
- **Gemacht:** Paket `internal/authz`: Stufen (anonymous < viewer < uploader < moderator < admin), **eine** Regel-Tabelle mit 31 Aktionen, `Can` (Rolle) und `CanOn` (Rolle oder Besitzer). 6 Rollen in der Datenbank, die 2 Platzhalter-Rollen sind umbenennbar und wahlweise Viewer/Uploader (`users.UpdateCustomRole`). Web: `requireLogin`, `requirePermission(action)`, `allow` für Objektprüfungen; Anonyme → Login mit Rücksprung (`next`), HTMX → `HX-Redirect`. Entscheidung D-6.
- **Geprüft:** `go vet ./...` sauber; `go test ./...` ok. **Tabellengetriebener Matrix-Test: 7 Subjekte (anonym + 6 Rollen, Platzhalter auf beiden Stufen) × 31 Aktionen**, jeweils für fremde und eigene Objekte; Test erzwingt, dass jede Aktion der Tabelle in der Matrix steht. Zusätzlich: unbekannte Aktion immer verboten, Anonyme besitzen nie etwas, höhere Stufen schließen niedrigere ein, Middleware mit 6 Benutzern × 4 Routen, Rollenwechsel wirkt auf laufende Session.
- **Auffälligkeiten:** keine

### 2026-12-16 – 1.3 Sessions & CSRF
- **Gemacht:** Migration `0003_sessions` (nur SHA-256-Hash des Tokens gespeichert). `auth.Sessions`: Anlegen, Nachschlagen mit gleitendem Ablauf (`session_ttl`), Abmelden, „überall abmelden“, Aufräumen (stündlich im Hintergrund). Cookies `HttpOnly`, `SameSite=Lax`, `Secure` bei https. CSRF: signiertes Double-Submit (Cookie + HMAC-Token mit `secret_key`), Token per Formularfeld oder Header `X-CSRF-Token` (HTMX über `hx-headers` am `<body>`), zusätzlich Origin-/`Sec-Fetch-Site`-Prüfung – gilt für **alle** schreibenden Methoden auf allen Routen. Login/Logout mit sicherem `next`-Ziel; Setup meldet den Admin direkt an.
- **Geprüft:** `go vet ./...` sauber; `go test ./...` ok. Abgedeckt: Login + Cookie-Flags + Logout, 6 Fehlfälle (falsches Passwort, unbekannt, pending, disabled … → 401, keine Session), abgelaufene Session (mit gestellter Uhr), deaktivierter Benutzer verliert Session, gefälschtes Cookie, fehlendes/falsches/fremdes CSRF-Token → 403, Cross-Site-Origin → 403, HTMX-Header-Token ok, PUT/PATCH/DELETE ohne Token → 403, Setup-Formular CSRF-geschützt, Open-Redirect-Schutz (9 Fälle), keine Cookies auf `/healthz` und `/static/`.
- **Auffälligkeiten:** keine

### 2026-12-16 – 1.2 Ersteinrichtung
- **Gemacht:** Solange kein Admin existiert, leitet eine Middleware **jede** Anfrage (auch unbekannte Pfade) auf `/setup` um; nur `/healthz` und `/static/` bleiben frei. Das Formular legt den ersten Admin (aktiv) an – Prüfung und Anlegen in einer Schreib-Transaktion. Danach liefert `/setup` für GET und POST 404. Dazu: Formular-Komponenten (`Field`, `Notice`), `components.css` (Panels, Buttons, Formulare, Badges, Tabellen …), Größenlimit für Formular-Requests (1 MB).
- **Geprüft:** `go vet ./...` sauber; `go test ./...` ok. Integrationstest des kompletten Ablaufs (`TestSetupFlow`): Umleitung vorher, Formular, ungültige Eingaben (422, Meldungen, Passwort wird nicht zurückgegeben, nichts angelegt), gültige Eingabe → Admin aktiv, danach 404 für GET/POST. Zusätzlich: Zustand nach Neustart, 6 gleichzeitige Submits → genau 1 Admin, übergroßes Formular abgelehnt. Seite im Browser hell (1280 px) und dunkel (420 px) angesehen, keine Konsolenfehler.
- **Auffälligkeiten:** CSRF-Schutz für das Formular folgt mit 1.3 (Reihenfolge der Roadmap); automatische Anmeldung nach dem Setup ebenfalls.

### 2026-12-16 – 1.1 Benutzer & Passwörter
- **Gemacht:** Migration `0002_users` (Tabellen `roles` mit 6 Rollen und `users`: Benutzername case-insensitiv eindeutig, optionale E-Mail, Hash, Status `pending`/`active`/`disabled`, Rolle). `internal/auth`: argon2id im PHC-Format (19 MiB, t=2), Rehash-Erkennung, begrenzte Parallelität. `internal/users`: Anlegen, Validierung (Benutzername 3–32 Zeichen, Passwort ≥ 10 Zeichen, E-Mail optional) mit Feld-Fehlern, Authentifizierung, Statuswechsel mit erlaubten Übergängen, Rollenwechsel, Passwort setzen, Schutz des letzten aktiven Admins.
- **Geprüft:** `go vet ./...` sauber; `go test ./...` ok: Hashing (Salt, Unicode, falsches Passwort, 9 kaputte/manipulierte Hash-Formate, Rehash), 17 Validierungsfälle, Duplikate (auch andere Groß-/Kleinschreibung), Authentifizierung inkl. „Status wird ohne richtiges Passwort nicht verraten“, 7 Statuswechsel-Fälle, Letzter-Admin-Schutz.
- **Auffälligkeiten:** keine

### 2026-12-16 – 0.7 Phasen-Review 0
- **Gemacht:** Phase 0 komplett durchgesehen: Gerüst, Konfiguration, Datenbank, HTTP-/Frontend-Basis, Docker, CI. Keine `TODO`/Platzhalter im Code. `docs/architecture.md` und `docs/decisions.md` (D-1 bis D-5) aktuell.
- **Geprüft:** `go vet ./...` sauber; `go test -count=1 -race ./...` ok (5 Pakete mit Tests); `make lint`, `make build` ok; Docker-Image gebaut und als Container geprüft; **GitHub-Actions-Lauf für `7b503f9` auf `dev`: success** (alle Schritte inkl. Generate-Diff-Check).
- **Auffälligkeiten:** Offen für den Nutzer (nicht blockierend): Basis-Image Ubuntu statt Alpine (D-5), Präfix `FLOWSHELF_` für Umgebungsvariablen (D-2).

### 2026-12-16 – 0.6 CI
- **Gemacht:** GitHub-Actions-Workflow `.github/workflows/ci.yml` (Push auf `main`/`dev`, Pull Requests): Go aus `go.mod`, libvips installieren, `make generate` (templ + sqlc) mit `git diff --exit-code`, `make lint` (`go vet`, `gofmt`), `go test ./...`, `make build`. `templ` ist als `tool` in `go.mod` gepinnt (`go tool templ`), damit Generator und Laufzeit-Bibliothek dieselbe Version haben.
- **Geprüft:** Workflow mit `actionlint 1.7.7` geprüft (keine Befunde) und als YAML geladen; alle Schritte lokal in derselben Reihenfolge ausgeführt: `make generate` ohne Diff, `make lint` ok, `go test ./...` ok, `make build` ok.
- **Auffälligkeiten:** Ob der Lauf auf GitHub grün ist, wird im Phasen-Review 0.7 nachgesehen.

### 2026-12-16 – 0.5 Docker
- **Gemacht:** Multi-Stage-`Dockerfile` (Go-Build → minimaler libvips-Build aus Quelltext → `ubuntu:24.04`-Runtime), Non-Root (UID 10001), Volumes `/data` + `/config`, `HEALTHCHECK` über `flowshelf healthcheck`, `.dockerignore`, `deploy/docker-compose.yml` mit genau einem Service (read-only Root-FS, `cap_drop: ALL`). Entscheidung D-5.
- **Geprüft:** `docker build` erfolgreich (184 MB). Container gestartet mit `--read-only --cap-drop ALL`: läuft als `10001:10001`, `/healthz` → `ok`, Docker-Health `healthy`, `vips 8.18.3` erzeugt AVIF + WebP und liest AVIF, Leerlauf-RAM 3,3 MiB. `docker compose config` valide, 1 Service. `/healthz` zusätzlich per Go-Test (200/503) abgedeckt.
- **Auffälligkeiten:** Alpine-Paketserver ist in dieser Umgebung gesperrt → Ubuntu-Basis gewählt und geprüft (siehe D-5). Für den lokalen Build wurde nur temporär das Proxy-Zertifikat in die Go-Stage gelegt; das Dockerfile im Repo ist unverändert gebaut worden.

### 2026-12-16 – 0.4 HTTP-Server & Frontend-Basis
- **Gemacht:** Paket `internal/web` (chi-Router, Security-Header inkl. CSP mit Hash fürs Theme-Snippet, Request-Log, Recover, gzip/Brotli), `templ`-Layout mit Navbar-Platzhalter, `web/static` eingebettet mit versionierten URLs und Cache-Headern, HTMX 2.0.11 lokal (0BSD), `base.css` mit allen Tokens (hell + dunkel), `/healthz`, Fehlerseiten, Server-Start mit Graceful Shutdown und `healthcheck`-Kommando. Entscheidung D-4.
- **Geprüft:** `go vet ./...` sauber; `go test ./...` ok: `GET /` (200, `text/html; charset=utf-8`, Layout), Security-Header + CSP, HSTS nur bei https, keine externen/Inline-Ressourcen außer Theme-Snippet, Theme-Cookie, Assets (Cache, ETag/304, 404, Pfad-Traversal), gzip + Brotli, `/healthz` (200/503), 404/405, echter Start + Healthcheck + Shutdown. Zusätzlich im Browser (Chromium) hell und dunkel geladen: keine Konsolenfehler, keine externen Requests, HTMX aktiv.
- **Auffälligkeiten:** keine

### 2026-12-16 – 0.3 Datenbank
- **Gemacht:** Paket `internal/db`: `Open` (WAL, `foreign_keys`, `busy_timeout=5000`, `BEGIN IMMEDIATE`), Migrationssystem (`migrations/NNNN_name.sql`, eingebettet, automatisch, je Datei eine Transaktion, Schutz vor Lücken/Duplikaten/Downgrade), `InTx`-Helfer. Typsicherer Zugriff mit `sqlc` → `internal/store`. Erste Migration `0001_settings`. Entscheidung D-3.
- **Geprüft:** `go vet ./...` sauber; `go test ./...` ok: Pragmas, Foreign Keys auf allen Pool-Verbindungen, FTS5 verfügbar, frische DB, bestehende DB (Daten bleiben, nur neue Migration läuft), 3× idempotent, fehlgeschlagene Migration rollt zurück, eingebettete Migrationen, Settings-Round-Trip über `sqlc`-Code.
- **Auffälligkeiten:** `modernc.org/sqlite` hebt die Go-Anforderung auf 1.26 (Toolchain wurde automatisch geladen).

### 2026-12-16 – 0.2 Konfiguration
- **Gemacht:** Paket `internal/config`: Defaults → TOML-Datei (`-config`, sonst `/config/flowshelf.toml`, optional) → Umgebungsvariablen `FLOWSHELF_*` (Env gewinnt). Schlüssel: `access_mode`, `registration`, `data_dir`, `listen_addr`, `base_url`, `upload_max_bytes` (5 GB, mit Einheiten), `secret_key` (optional, wird sonst in `data_dir/secret.key` erzeugt) plus `trust_proxy`, `session_ttl`, `backup_interval`, `backup_keep`, `sync_enabled`. Validierung sammelt alle Fehler in einer klaren Meldung. Beispiel `deploy/flowshelf.example.toml`. Entscheidung D-2.
- **Geprüft:** `go vet ./...` sauber; `go test ./...` ok (Defaults, Datei, Env-Override, 13 ungültige Werte, unbekannter Schlüssel, kaputtes TOML, Secret-Erzeugung, Beispiel-Datei = Defaults); Binary mit ungültiger Env endet mit Exit 1 und nennt beide Fehler.
- **Auffälligkeiten:** keine

### 2026-12-16 – 0.1 Projektgerüst
- **Gemacht:** Go-Modul `github.com/xypep/flowshelf`, Ordner `cmd/flowshelf`, `internal/`, `web/templates`, `web/static`, `migrations`, `deploy`, `scripts`; `Makefile` (`generate`, `build`, `test`, `lint`, `run`, `clean`), `.gitignore`, `.editorconfig`, `docs/architecture.md`. Binary kennt vorerst nur `-version`.
- **Geprüft:** `make build` → `bin/flowshelf` erzeugt, `./bin/flowshelf -version` ok; `go vet ./...` sauber; `go test ./...` ok; `make lint` ok.
- **Auffälligkeiten:** Umgebung: Go 1.24.7; `templ`, `sqlc` 1.29 und `libvips-tools` (+ AVIF-Encoder) nachinstalliert; Docker-Daemon von Hand gestartet.

### 2026-12-16 – Roadmap angelegt
- **Gemacht:** `ROADMAP.md`, `CLAUDE.md`, `docs/backlog.md`, `docs/decisions.md` erstellt. Noch kein Code.
