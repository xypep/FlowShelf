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
