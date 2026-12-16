# Architektur

> Wird während der Umsetzung laufend ergänzt. Stand: Phase 0.
> Umsetzungsentscheidungen mit Begründung: [`decisions.md`](decisions.md).

## Überblick

FlowShelf ist **eine Go-Binary**, die Backend und Frontend ausliefert. Keine weiteren Laufzeit-Dienste.

```
Browser ──HTTP──▶ chi-Router ──▶ Handler (internal/web) ──▶ Dienste (internal/…) ──▶ SQLite (WAL, FTS5)
                      │                                              └──▶ Dateien unter DATA_DIR
                      └──▶ statische Dateien (eingebettet, web/static)
```

- **Rendering:** serverseitig mit `templ`, Interaktion über HTMX (lokal eingebunden). Kein SPA.
- **Daten:** SQLite-Datei unter `DATA_DIR`, Migrationen laufen beim Start automatisch.
- **Dateien:** Content-Addressed Storage (SHA-256) unter `DATA_DIR`, große Dateien werden gestreamt.
- **Bilder:** libvips erzeugt Vorschaubilder (AVIF + WebP).
- **Hintergrundarbeit:** Goroutines im selben Prozess (Repo-Sync, Backups, Aufräumen).

## Ordnerstruktur

| Pfad | Inhalt |
|---|---|
| `cmd/flowshelf/` | Einstiegspunkt der Binary (Flags, Start, Shutdown) |
| `internal/` | Gesamte Anwendungslogik, von außen nicht importierbar. Ein Paket pro Verantwortung. |
| `internal/version/` | Versionsnummer (wird beim Build per `-ldflags` gesetzt) |
| `internal/config/` | Konfiguration: Defaults → TOML-Datei → `FLOWSHELF_*`-Umgebungsvariablen, Validierung |
| `internal/db/` | SQLite öffnen (WAL, Foreign Keys, Busy-Timeout), Migrationen anwenden, Transaktions-Helfer |
| `internal/store/` | Typsichere Abfragen. `queries/*.sql` ist die Quelle, der Go-Code wird von `sqlc` erzeugt |
| `internal/auth/` | Passwort-Hashing (argon2id), Sessions, CSRF-Token |
| `internal/users/` | Konten: Anlegen, Validierung, Status- und Rollenwechsel, Rollen umbenennen |
| `internal/authz/` | **Zentrale Rechteprüfung:** Tabelle „Aktion → Mindeststufe“, `Can` / `CanOn`; Sichtbarkeit von Kategorien (`CanSee`) und Einträgen (`CanViewEntry`, `EntryScope`/`ListedSQL` für Listen, `CanFileIn`) |
| `internal/registration/` | Selbstregistrierung nach Modus (`invite`, `approval`, `invite+approval`, `closed`), Einladungslinks (nur Hash gespeichert, Einmal-Nutzung) |
| `internal/ratelimit/` | Token-Bucket-Limiter im Speicher mit begrenzter Schlüsselzahl (Login, Registrierung, Kommentare, Uploads) |
| `internal/validation/` | Fehlertyp für Formularfelder (`Feld → Meldung`), von allen Diensten genutzt |
| `internal/categories/` | Kategorie-Baum: Slug-Pfade, Reihenfolge, Verschieben, Löschschutz, vererbte Sichtbarkeit, vererbte Upload-Regeln (Limit je Datei, Dateitypen) |
| `internal/fields/` | Felder pro Kategorie: Definition (mit Vererbung), Prüfen/Speichern der Werte eines Eintrags, Filter aus URL-Parametern als SQL-Bedingung |
| `internal/tags/` | Freie Tags: Normalisieren und Prüfen der Eingabe, Speichern je Eintrag, Vorschläge (nur aus Einträgen, die die Person auflisten darf), Aufräumen unbenutzter Tags |
| `internal/markdown/` | Markdown → sicheres HTML (goldmark + bluemonday-Liste erlaubter Elemente), reiner Text und Auszüge für Listen/Suche |
| `internal/youtube/` | YouTube-Links: Video-ID erkennen/prüfen, Vorschaubilder serverseitig holen und lokal ablegen (abschaltbar) |
| `internal/storage/` | Dateispeicher: Inhalte nach SHA-256 unter `DATA_DIR/blobs` (gestreamt, dedupliziert), Referenzzähler in der Datenbank, Aufräumen von Inhalten ohne Verweis, verwaisten und temporären Dateien nach einer Schonfrist |
| `internal/limits/` | Vokabular der Upload-Regeln ohne eigene Entscheidungen: Größenangaben lesen/anzeigen (`500 MB`), Listen erlaubter Dateiendungen, `Rules` (Limit + Typen eines Ortes) |
| `internal/uploads/` | Fortsetzbare Uploads (tus 1.0.0): Teil-Dateien unter `DATA_DIR/tmp`, mitgeführter SHA-256 mit gespeichertem Zwischenstand, Übergabe an den Dateispeicher, Verfall ungenutzter Uploads. Das Anhängen an Einträge macht `internal/entries` (`entry_files`). Setzt die Upload-Regeln durch: Größe und Dateityp je Ort (`RulesIn`, `Check`), Kontingent je Mitglied (`StorageOf`, `CheckQuota`) Bild-Uploads (`purpose image`) haben eigene Regeln und werden nach dem letzten Byte mit libvips geprüft und vermessen, bevor sie in den Dateispeicher gelangen. |
| `internal/images/` | Bild-Pipeline: ruft die libvips-Kommandozeile als Unterprozess auf (höchstens 2 gleichzeitig, Zeitlimit, ohne unsichere Lader). Prüft und vermisst Bilder (`Probe`), erzeugt Vorschaubilder in festen Größen als AVIF und WebP ohne Metadaten (`card-320/640/960/1280` im 16:10-Zuschnitt, `full-960/1920` unbeschnitten) und hält sie als Cache unter `DATA_DIR/cache/images/<Hash>`; räumt Vorschauen nicht mehr gezeigter Bilder ab. Kennt weder Einträge noch Rechte |
| `internal/search/` | Volltext-Index (SQLite FTS5): Dokument je Eintrag schreiben/entfernen, getippte Suche in eine sichere `MATCH`-Abfrage übersetzen, Trefferausschnitte. Entscheidet nicht über Sichtbarkeit – das macht die Eintragsliste über `authz` |
| `internal/entries/` | Einträge: Anlegen, Ändern, Löschen, Einzelansicht und Listen – setzt Sichtbarkeits- und Besitzregeln über `authz` durch, bindet Felder, Tags und Videos an Gibt Dateien zum Herunterladen frei (`File`, Regel `authz.CanDownloadFrom`) und zählt Downloads je Datei, Eintrag und Tag. Versionen: Dateien gehören zu einer Version (`entry_versions`), die neueste ist die aktuelle; `AddVersion`/`DeleteVersion`, Schalter „ältere Versionen behalten“ je Eintrag (D-21). Für die Home-Seite (`home.go`, D-23): `Featured` (Ranking aus Views/Downloads, verifiziert bevorzugt, angepinnt zuerst), `CountByCategory`, `Covers`, `Random` und `CountView`. Für die Kategorie-Seite (D-24): `List` mit `Sort`, `VerifiedOnly`, `Tags` und Feld-Filter, `Facets` (Zähler für Optionen, Tags und „Verified“ nach der Listen-Regel). |
| `internal/web/` | HTTP-Schicht: Router (`chi`), Middleware (Security-Header, Logging, Recover, Kompression), Handler |
| `internal/testutil/` | Gemeinsame Test-Helfer (z. B. frisch migrierte Test-Datenbank) |
| `web/templates/` | `templ`-Komponenten und Seiten; erzeugte `*_templ.go` werden eingecheckt |
| `web/static/` | CSS, lokal eingebundenes HTMX, kleines Vanilla-JS, Icons (in die Binary eingebettet) |
| `migrations/` | Versionierte SQL-Dateien (`NNNN_name.sql`), in die Binary eingebettet |
| `deploy/` | Beispiel-Konfiguration, `docker-compose.yml` |
| `scripts/` | Hilfsskripte (z. B. `smoke.sh`) |
| `docs/` | Anforderungen, Design, Entscheidungen, Fortschritt |

## Paketgrenzen (Regeln)

- `cmd/flowshelf` verdrahtet nur; keine Fachlogik.
- Pakete unter `internal/` hängen **nach unten**: `web` → Dienste → `db`. Dienste kennen kein HTTP.
- Rechteprüfung passiert an **einer** Stelle (eigenes Paket), Handler fragen dort an.
- Fehler werden mit Kontext weitergereicht (`fmt.Errorf("…: %w", err)`).

## Build und Werkzeuge

| Befehl | Wirkung |
|---|---|
| `make generate` | `templ generate` und `sqlc generate` |
| `make build` | Binary nach `bin/flowshelf` (statisch, `CGO_ENABLED=0`) |
| `make test` | `go test ./...` |
| `make lint` | `go vet ./...` und `gofmt`-Prüfung |
| `make run` | Bauen und starten |
