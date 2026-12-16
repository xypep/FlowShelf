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

### 2026-12-16 – 0.1 Projektgerüst
- **Gemacht:** Go-Modul `github.com/xypep/flowshelf`, Ordner `cmd/flowshelf`, `internal/`, `web/templates`, `web/static`, `migrations`, `deploy`, `scripts`; `Makefile` (`generate`, `build`, `test`, `lint`, `run`, `clean`), `.gitignore`, `.editorconfig`, `docs/architecture.md`. Binary kennt vorerst nur `-version`.
- **Geprüft:** `make build` → `bin/flowshelf` erzeugt, `./bin/flowshelf -version` ok; `go vet ./...` sauber; `go test ./...` ok; `make lint` ok.
- **Auffälligkeiten:** Umgebung: Go 1.24.7; `templ`, `sqlc` 1.29 und `libvips-tools` (+ AVIF-Encoder) nachinstalliert; Docker-Daemon von Hand gestartet.

### 2026-12-16 – Roadmap angelegt
- **Gemacht:** `ROADMAP.md`, `CLAUDE.md`, `docs/backlog.md`, `docs/decisions.md` erstellt. Noch kein Code.
