# FlowShelf – Zwischenstand

> **Status:** Konzeptphase. Noch **keine Spezifikation**, noch **kein Code**.
> Diese Datei sammelt die bisher getroffenen Entscheidungen, offene Fragen und Ideen.
> Wird bei neuen Einfällen ergänzt. Spezifikation, Decision Log und Phasenplan folgen später.

Stand: 2026-12-15

---

## 1. Vision

Selbst gehostetes, **generisches Archiv** im Stil von [Abfielder](https://abfielder.com) und [Factorio Prints](https://factorio.school):
Nutzer laden Einträge (Bilder, Dateien, Beschreibung, Tags) in einen **verschachtelten Kategorie-Baum** hoch,
z. B. `Games → Minecraft → Schematics`, `Games → Factorio → Blueprints`, aber auch Bereiche außerhalb von Games
(`3D-Druck`, `Software`, `Medien`, …).

**Kernprinzipien**
- Läuft auf einem **Linux-Server** als **Docker-Dienst**
- **Ressourcensparend hat oberste Priorität** (wenig RAM/CPU, gute Komprimierung)
- **1 Container**, höchstens 2. Kein Panel-System wie Pterodactyl.
- Soll sich **flüssig** anfühlen, darf nicht laggen

**Name:** FlowShelf (passend zu Bookflow, ShowFlow, KeyFlow)

---

## 2. Entscheidungen

### Betrieb und Hosting
| Thema | Entscheidung |
|---|---|
| Server | msi-server (läuft nicht 24/7, ist in Ordnung; verpasste Sync-Prüfungen werden beim Start nachgeholt) |
| Netz | Zunächst **nur privat im Heimnetz**. Später evtl. Cloudflare Tunnel oder kleiner VPS für den öffentlichen Modus. |
| Container | 1 Container (Go-Binary liefert Backend + Frontend). Caddy nur als **optionaler** 2. Container (HTTPS, wird z. B. für das Ordner-Sync-Add-on gebraucht). |
| Zugangsmodus | Privat oder öffentlich, festgelegt in der **Docker-Config** (nicht über die Weboberfläche) |

### Stack
| Schicht | Entscheidung |
|---|---|
| Backend | **Go** (bewusst weg von C#, um Neues zu lernen; solide und schnell) |
| Frontend | Serverseitig gerendertes HTML (`templ`) + **HTMX**, JavaScript nur wo nötig (z. B. Three.js für 3D-Vorschau) |
| Datenbank | **SQLite** (WAL), PostgreSQL optional später |
| Suche | SQLite **FTS5** (kein zusätzlicher Dienst) |
| Bilder | **libvips** → AVIF/WebP in mehreren Größen, Lazy Loading, Platzhalter. Verlustbehaftet ist ok, Hauptsache gut erkennbar. |
| Dateien | Speicherung über Hash (Deduplizierung), Brotli/zstd wo sinnvoll. **Video/Audio werden nicht neu kodiert.** |
| Hintergrund-Jobs | Im selben Prozess (Goroutines/Scheduler), kein Redis o. Ä. |

### Zugang, Konten, Rollen
| Thema | Entscheidung |
|---|---|
| Login | Nur intern: Benutzername + Passwort, E-Mail optional. Kein Discord/Google/GitHub-Login (vorerst). |
| Registrierung | **Einladungslink** + **Freigabe durch Admin**. Admin kann Konten auch **direkt für andere anlegen**. |
| Rollen | `Admin`, `Moderator`, `Uploader`, `Viewer` + **2 umbenennbare Platzhalter-Rollen** (Mitgliedsrechte) |
| Öffentlicher Modus | Einträge öffentlich einsehbar. Ob Besucher **ohne Konto herunterladen** dürfen, entscheidet der Uploader **pro Eintrag**. |

### Inhalte und Kategorien
| Thema | Entscheidung |
|---|---|
| Kategorien | Baum mit beliebiger Tiefe. **Nur Admins** legen an. User können **vorschlagen** (kleiner Diskussionsbereich). |
| Tags/Labels | Freie Schlagwörter, durchsuchbar |
| Felder pro Kategorie | Feste, vom Admin definierte Felder zum **Filtern** (z. B. Minecraft: MC-Version, Build-Größe; Serien: Serie, Staffel, Episode; Musik: Künstler, Album) |
| Verifizierung | Nur Admin/Moderator markieren Einträge als **verifiziert**; danach filterbar |
| Medien | **Videos** (z. B. einzelne Episoden) und **Musik** nur zum **Speichern/Herunterladen**. **Kein Player.** Vorschaubilder lädt man selbst hoch. |
| YouTube | Einträge können **YouTube-Videos verlinken** (z. B. Showcase oder Tutorial zu einem Build) |
| Upload-Grenzen | Global in der Docker-Config, Standard **5 GB**; **pro Kategorie** und **pro Rolle** (Kontingent) überschreibbar. Fortsetzbare Up- und Downloads. |

### Sync mit Repos
| Thema | Entscheidung |
|---|---|
| Quellen | GitHub, später auch **Forgejo, GitLab** u. a. |
| Inhalt | **Releases und Dateien** |
| Ablauf | Prüft in Intervallen auf Updates/neue Dateien; nur bei Änderungen wird aktualisiert |
| Intervall | **Pro Eintrag** einstellbar |
| Schalter | In den Einstellungen an-/abschaltbar |
| Private Repos | Ja, per Token |
| Versionen | Versionshistorie pro Archiv an-/abschaltbar |

### Export, Import, Ordner-Sync
| Thema | Entscheidung |
|---|---|
| Native ZIP | Export und Import sind symmetrisch, auf **3 Ebenen**: Eintrag, Kategorie, gesamte Instanz |
| Spezial-Import | Text einfügen → Text **markieren** → Feld-Button drücken (z. B. `Name`) → landet im Feld, ohne Kopieren und Einfügen. Zusätzlich ein **Parser**, der Felder vorschlägt. Alles landet zuerst in einem **bearbeitbaren Formular**. (Vorbild: eigener Mealie-Importer) |
| Weitere Import-Quellen | URL (OpenGraph/schema.org, **ohne** Headless-Chromium), Seitentext, Spezialformate (Factorio-Blueprint-String, `.litematic`), Repo-URL. **Am Anfang nicht wichtig.** |
| Ordner-Sync | **Add-on**: einzelner Eintrag → lokaler Ordner/USB-Stick über die File System Access API, **nur eine Richtung** (FlowShelf → Ordner, überschreibt). Nur Chromium-Browser + HTTPS. Andere Browser fallen auf ZIP-Download zurück. |

### UI (Referenz: Figma „Frame 1“)
- Navigationsleiste als Pille oben: **Home**, **Library**, rechts **„+“-Button = Upload**, Avatar
- Darunter großer Inhaltsbereich mit abgerundeten Ecken
- **Home:** oben **Kategorie-Viewer**, darunter **Featured** (wie Abfielder), dazu ein **Random-Button** (zufälliger Eintrag)
- **Library:** eigene Uploads + Favoriten
- **Detailseite** orientiert an Abfielder: Bildergalerie, Badges, Statistiken (Views/Downloads/Datum), Downloads mit Version und Größe, Beschreibung, Felder (z. B. Build Dimensions), Tags, ähnliche Einträge, Kommentare

### Featured
- Automatisch nach **Beliebtheit + Trending**, **verifizierte Einträge bevorzugt**
- Admins können Einträge zusätzlich **anpinnen**

### Funktionsumfang (alle Vorschläge angenommen)
**MVP**
- Kommentare, Favoriten, Sammlungen
- Melden-Button + Moderations-Warteschlange
- Sichtbarkeit pro Eintrag (öffentlich / nicht gelistet / privat), Entwürfe
- Statistiken (Aufrufe, Downloads, Favoriten), Changelog pro Version
- Ähnliche Einträge, Benutzerprofile
- Upload-Limits, erlaubte Dateitypen, Speicher-Kontingente
- Spam-Schutz (Rate Limiting, Honeypot, Freigabe neuer Nutzer)
- Automatische Backups
- Felder „Original-Autor“, „Quelle“, „Lizenz“ pro Eintrag

**Später**
- Benachrichtigungen, Creatorn folgen
- REST-API mit API-Tokens (z. B. für n8n/Nova)
- Link-Vorschau (OpenGraph), RSS pro Kategorie
- Audit-Log, 2FA, Hell-/Dunkelmodus
- Virenscanner (ClamAV) als **optionales Add-on**

### Umsetzung
- Bau **in Phasen**, jede Phase für sich lauffähig und getestet (grob: Kern → Sync → Community → Import → Add-ons)
- Arbeitsweise: Chat plant, Claude Code baut. **In der Planungsphase wird kein Code geschrieben.**
- Projekt startet erst nach **Nova**

---

## 3. Offene Fragen

- [ ] **Sichtbarkeit pro Kategorie:** Einstellung an der Kategorie, die für alle Einträge darin gilt (z. B. `Medien` immer nur intern, auch im öffentlichen Modus)? Wichtig, wenn Episoden/Musik und öffentlicher Modus zusammenkommen.
- [ ] **YouTube-Darstellung:** nur Link mit Vorschaubild (Klick öffnet YouTube), oder eingebetteter Player, der erst **nach einem Klick** lädt (`youtube-nocookie`, kein Google-Skript beim Seitenaufruf)?
- [ ] Format für Spezifikation/Decision Log festlegen (`docs/*.md` im Repo oder Doc)
- [ ] Hosting für den öffentlichen Modus (Cloudflare Tunnel vs. VPS), später
- [ ] Größenordnung noch nicht einschätzbar (Start: 1 Nutzer, später Dutzende bis Hunderte)

---

## 4. Ideen-Eingang

_Neue Einfälle hier unsortiert sammeln, sie werden beim nächsten Planungsdurchgang einsortiert._

-
