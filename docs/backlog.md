# Backlog – bewusst NICHT Teil der Roadmap

Diese Punkte sind gewünscht, aber für später. Claude Code fängt sie **nicht** an, solange der Nutzer sie nicht in die Roadmap verschiebt.

## Funktionen
- Benachrichtigungen (z. B. Update an favorisiertem Eintrag, neuer Kommentar)
- Creatorn folgen
- REST-API mit API-Tokens (z. B. für n8n/Nova)
- Link-Vorschau beim Teilen (OpenGraph-Tags der eigenen Seiten)
- RSS-Feed pro Kategorie
- Audit-Log (wer hat was gelöscht/verifiziert)
- 2FA
- Weitere Import-Quellen: `.litematic` mit automatischer Build-Größe, 3D-Vorschau (Factorio-Blueprint-String ist jetzt Aufgabe 7.0b)
- Weitere Formate für Text-Inhalte (7.0b), z. B. Befehle, Configs, Seeds
- Review-Funde, die warten können (aus `review/2026-12-17`): F-O3 Facetten-Zähler, F-Y1 Hero-Bild 16:10, F-Y2 Karten-Meta mit Spiel statt Blatt-Kategorie, F-Y3 Suche mit Vorschaubildern, F-G1–F-G8 Polish; Profil mit Anzeigename/Bio (D-27); Hinweis, wenn ein Pin verfällt (D-33)
- Login über Discord/Google/GitHub

## Add-ons (optional, nie Pflicht)
- **Ordner-Sync:** einzelner Eintrag → lokaler Ordner/USB-Stick per File System Access API, nur eine Richtung; braucht HTTPS + Chromium
- **Caddy** als optionaler zweiter Container (HTTPS)
- **Virenscanner** (ClamAV)
- Headless-Browser für JS-lastige Seiten beim URL-Import

- **Blueprint-Renderer** (Bild aus Factorio-String): Stufe 1 eigener stilisierter Renderer in Go ohne Spielgrafik (Vorbild piebro/factorio-blueprint-visualizer, MIT); Stufe 2 echte Spielgrafik nur aus dem **eigenen** gemounteten Factorio-Ordner (Vorlage z. B. factorio-bpdraw). Nicht FBSR (Java, eigener Container, viel RAM). Vorerst reicht Screenshot + Strg+V (7.0a).

## Hosting (öffentlicher Modus)
- Cloudflare Tunnel oder kleiner VPS – Entscheidung später

## Offene Punkte aus dem Abschluss (8.6, 2026-12-17)
_Beim Abschluss-Review gesammelt; keine Fehler, sondern Grenzen des umgesetzten Umfangs. Begründungen in `docs/decisions.md` bzw. `docs/PROGRESS.md`._
- **Library-Export** („Export as ZIP“ in der Library laut Mockup) – keine der drei Export-Ebenen aus 7.1 (D-50).
- **Import großer Einträge:** mehr als 100 Dateien plus Bilder scheitern an `uploads.MaxOpen` (Meldung wird angezeigt); Import in Etappen oder eigenes Limit für Importe.
- **URL-Import:** nur UTF-8 (andere Zeichensätze bräuchten `golang.org/x/text`); JS-gebaute Seiten siehe Add-on Headless-Browser (D-53).
- **Smart Import:** Markierungen erscheinen auch bei schon von Hand gefüllten Feldern; „Suggest fields“ ohne eigenes Rate-Limit (≈ 80 ms je Aufruf im schlimmsten Fall, D-54).
- **Repo-Sync:** Gitea/Forgejo, GitLab und GitHub Enterprise nur gegen nachgebaute Antworten geprüft (D-39); Pausen des Planers nach einem Host-Rate-Limit nur im Speicher; ein „From repository“-Entwurf bleibt bei einem Datenbankfehler beim Speichern des Syncs ohne Sync.
- **Sync-Token-Feld:** Passwortmanager bieten an, das Token zu speichern (`type="password"`, D-44).
- **Backups:** automatische Kopie außer Haus (z. B. S3, rsync-Ziel); Wiederherstellen aus der Oberfläche; Meldungen beim Wiederherstellen einer kaputten Backup-Datenbank sprechen von „export“ (gemeinsamer Code mit dem Instanz-Restore) (D-55).
- **Veröffentlichtes Image:** Release-Workflow, der ein Image in eine Registry schiebt (bisher wird aus dem Repo gebaut).
