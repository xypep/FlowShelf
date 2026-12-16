# Decision Log (Umsetzung)

Technische Entscheidungen, die während der Umsetzung getroffen werden. Produkt- und Design-Entscheidungen stehen in [`zwischenstand.md`](zwischenstand.md).

<!-- Format:
## D-<Nr>: <Titel> (YYYY-MM-DD)
- **Kontext:** Warum war eine Entscheidung nötig?
- **Entscheidung:** Was wurde gewählt?
- **Alternativen:** Was wurde verworfen und warum?
- **Folgen:** Was bedeutet das für später?
- **Annahme?** ja/nein – ja = sollte der Nutzer bei Gelegenheit bestätigen
-->

## D-1: Start vor Abschluss von Nova, Arbeit auf Branch `dev` (2026-12-16)
- **Kontext:** `zwischenstand.md` sagt „Projekt startet erst nach Nova“. Nova ist noch nicht abgeschlossen.
- **Entscheidung:** Der Nutzer hat den Start am 2026-12-16 ausdrücklich freigegeben und `/goal` gesetzt. Gearbeitet wird auf dem Branch `dev` (von `main` abgezweigt), nicht direkt auf `main`.
- **Alternativen:** Warten bis Nova fertig ist – vom Nutzer verworfen.
- **Folgen:** `main` bleibt unverändert, bis der Nutzer `dev` übernimmt.
- **Annahme?** nein

## D-2: Konfiguration – TOML-Datei plus Umgebungsvariablen mit Präfix `FLOWSHELF_` (2026-12-16)
- **Kontext:** Die Roadmap nennt Schlüssel wie `ACCESS_MODE`, `DATA_DIR`, `SECRET_KEY`. Ohne Präfix kollidieren so allgemeine Namen leicht mit anderen Variablen in Docker-Umgebungen.
- **Entscheidung:** Datei-Schlüssel klein (`access_mode`), Umgebungsvariablen mit Präfix (`FLOWSHELF_ACCESS_MODE`). Env gewinnt über Datei, Datei über Defaults. Unbekannte Schlüssel in der Datei sind ein Startfehler (Tippfehler fallen sofort auf). Alle Fehler werden gesammelt in einer Meldung ausgegeben.
- **Zusätzliche Schlüssel:** `trust_proxy`, `session_ttl`, `backup_interval`, `backup_keep`, `sync_enabled` (werden in späteren Phasen gebraucht).
- **`secret_key`:** darf leer bleiben; dann wird beim ersten Start ein Schlüssel erzeugt und mit Rechten `0600` in `data_dir/secret.key` abgelegt. Gesetzte Schlüssel müssen mindestens 32 Zeichen haben.
- **Alternativen:** Variablen ohne Präfix – verworfen wegen Kollisionsgefahr. YAML – verworfen, TOML ist für flache Konfiguration einfacher und fehlertoleranter.
- **Folgen:** In `docker-compose.yml` und Doku immer die Präfix-Schreibweise verwenden.
- **Annahme?** ja

## D-3: SQLite über `modernc.org/sqlite`, Abfragen mit `sqlc` (2026-12-16)
- **Kontext:** Aufgabe 0.3 verlangt SQLite (WAL, Foreign Keys, Busy-Timeout), Migrationen und typsicheren Zugriff.
- **Entscheidung:**
  - Treiber `modernc.org/sqlite` (reines Go, FTS5 enthalten). Dadurch baut die Binary mit `CGO_ENABLED=0` und bleibt statisch.
  - Abfragen als SQL-Dateien unter `internal/store/queries/`, `sqlc` erzeugt daraus `internal/store` (eingecheckt). Dynamische Abfragen (Filter, Suche) werden von Hand im selben Paket ergänzt.
  - Migrationen: `migrations/NNNN_name.sql`, lückenlos nummeriert, je Datei eine Transaktion, Stand in `schema_migrations`. Eine Datenbank mit neuerem Stand als die Binary wird abgelehnt.
  - Zeitstempel als `INTEGER` (Unix-Sekunden, UTC) – keine Parsing-Fallen, einfache Vergleiche.
  - Schreib-Transaktionen starten mit `BEGIN IMMEDIATE` (`_txlock=immediate`), damit gleichzeitige Schreiber über den Busy-Timeout warten statt mitten in der Transaktion zu scheitern.
- **Alternativen:** `mattn/go-sqlite3` (braucht CGO und Build-Tag für FTS5) – verworfen. ORM – verworfen (versteckt SQL, mehr RAM). Fertige Migrationsbibliothek – verworfen, ~100 Zeilen eigener Code reichen.
- **Folgen:** `modernc.org/sqlite` verlangt Go ≥ 1.26 (`go.mod` entsprechend). Nach Änderungen an SQL-Dateien `make generate` ausführen.
- **Annahme?** nein
