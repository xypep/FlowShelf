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
