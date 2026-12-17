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
