# CLAUDE.md – Arbeitsregeln für FlowShelf

## Auftrag
Arbeite [`ROADMAP.md`](ROADMAP.md) ab, **eine Aufgabe nach der anderen, in Reihenfolge**, bis alle Checkboxen abgehakt sind. Der Nutzer ist meist **nicht anwesend**.

## Quellen der Wahrheit (vor dem Start lesen)
1. `ROADMAP.md` – Aufgaben, DoD, Annahmen für offene Punkte
2. `docs/zwischenstand.md` – Anforderungen und Entscheidungen
3. `docs/design-guide.md` + `docs/design/mockups/` – Design (Mockups sind Referenz, kein Code zum Kopieren)
4. `docs/PROGRESS.md` – wo die letzte Sitzung aufgehört hat
5. `docs/decisions.md` – bereits getroffene Umsetzungsentscheidungen

Bei Widerspruch gilt: ROADMAP-Annahmen > zwischenstand.md > design-guide.md > eigene Einschätzung.

## Der Loop (pro Aufgabe)
1. `docs/PROGRESS.md` lesen, erste offene Aufgabe in `ROADMAP.md` finden.
2. Umsetzen – vollständig, **keine Platzhalter, keine `TODO`-Stubs**, keine auskommentierten Features.
3. Tests schreiben und ausführen. Nachweis im Verlauf zeigen: `go vet ./...` und `go test ./...` (plus die in der DoD genannten Prüfungen).
4. Erst wenn die DoD erfüllt ist: Checkbox in `ROADMAP.md` auf `- [x]` setzen.
5. `docs/PROGRESS.md` ergänzen (Datum, Aufgabe, was gemacht, wie geprüft, Auffälligkeiten).
6. Commit (Conventional Commits, z. B. `feat(auth): invite links`) und Push.
7. Weiter mit der nächsten Aufgabe.

## Wenn etwas unklar ist
- **Nicht** auf den Nutzer warten. Die vernünftigste Lösung im Sinne der Quellen wählen.
- Die Entscheidung in `docs/decisions.md` eintragen (Format siehe Datei) und weitermachen.
- Ausnahme: etwas wäre **irreversibel oder destruktiv** außerhalb des Repos → nicht tun, in `PROGRESS.md` unter „Blockiert“ notieren, nächste unabhängige Aufgabe machen.

## Wenn etwas nicht geht
- Fehlendes Werkzeug in der Umgebung (z. B. Docker, libvips): versuchen zu installieren; geht es nicht, Ausweg wählen (z. B. Build-Tag/Mock in Tests), im Log vermerken, **nicht** die Aufgabe als erledigt markieren, wenn ihre DoD dadurch nicht erfüllt ist – dann mit „⚠ teilweise“ im Log und weiter zur nächsten unabhängigen Aufgabe; am Ende erneut versuchen.
- Ein Test schlägt nach 3 ernsthaften Versuchen fehl: Ursache im Log dokumentieren, Aufgabe offen lassen, weiter.
- Nie Tests löschen, abschwächen oder überspringen, um grün zu werden.

## Technische Leitplanken (nicht verhandelbar)
- **Stack:** Go, `chi`, `templ`, HTMX (lokal vendored), SQLite (WAL), FTS5, libvips. Keine weiteren Laufzeit-Dienste (kein Redis, kein Postgres-Zwang, kein Meilisearch, kein Headless-Browser).
- **Ein Container.** Caddy/HTTPS ist optional und gehört nicht zum Kern.
- **Ressourcen:** Ziel < 100 MB RAM im Leerlauf. Große Dateien immer streamen, nie komplett in den RAM laden.
- **Kein SPA, keine UI-Bibliotheken, keine Animations-Libraries, keine externen Requests** (Fonts, CDN, Tracker) beim Seitenaufruf.
- **JS nur** wo der Design-Guide es erlaubt (Theme-Snippet, Smart Import, Dropzone, Copy-Link, Galerie).
- **Kein Video- oder Musik-Player.** Medien nur Download + Vorschaubild. YouTube nur als Link/Thumbnail.
- **Sicherheit:** argon2id, CSRF auf allen schreibenden Requests, Rechteprüfung an einer zentralen Stelle, Markdown sanitisiert, keine Geheimnisse im Log oder Repo.
- **Sprache:** Code, Bezeichner, UI-Texte auf **Englisch**. Doku (`docs/`, `PROGRESS.md`, `decisions.md`) auf **Deutsch**.
- **Code-Qualität:** klare Paketgrenzen unter `internal/`, kleine Funktionen, Fehler mit Kontext (`fmt.Errorf("...: %w", err)`), Kommentare nur wo die Logik nicht offensichtlich ist.

## Nicht tun
- Aufgaben aus `docs/backlog.md` anfangen.
- `docs/zwischenstand.md` oder `docs/design-guide.md` inhaltlich ändern (nur `decisions.md` / `PROGRESS.md` ergänzen).
- Abhängigkeiten mit unklarer Lizenz oder ohne Wartung hinzufügen.
- Force-Push oder History umschreiben.
