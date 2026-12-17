# FlowShelf – Zwischenstand

> **Status:** Konzeptphase. Noch **keine Spezifikation**, noch **kein Code**.
> Diese Datei sammelt die bisher getroffenen Entscheidungen, offene Fragen und Ideen.
> Wird bei neuen Einfällen ergänzt. Spezifikation, Decision Log und Phasenplan folgen später.

Stand: 2026-12-15 (inkl. Design)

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

### Design

Steht seit 2026-12-15. Details: [`design-guide.md`](design-guide.md), Mockups: [`design/mockups/`](design/mockups/), Canvas: [FlowShelf Design](https://claude.ai/artifact/FzXnbqDbbbtxvye9h8b62z).

| Entscheidung | Warum |
|---|---|
| Stimmung ruhig und aufgeräumt | Inhalte im Vordergrund, nicht die Oberfläche |
| Hell als Standard, zusätzlich Dark Mode | Beide Modi sollen möglich sein |
| Grundton warmes Beige (`#F7F3EA`) | Weiß mit einem Hauch Gelb, wärmer als reines Weiß |
| Akzent fast Schwarz statt Farbe | Grün, Terrakotta, Blau ausgeschlossen; Dunkel wirkt zeitlos |
| Verified in klassischem Hellblau | Mit nur Schwarz als Akzent würde das Badge untergehen |
| Gedecktes Gold für Pinned; Rot, Bernstein, Grün als Status | Sonderfälle brauchen eigene, klar getrennte Farben |
| Ecken moderat abgerundet, Pillenform nur für die Navbar | Weder eckig noch extrem rund |
| System-Font (Platzhalter) | Apple-artig, keine Ladezeit; bis die gesuchte Schrift gefunden ist |
| Karten-Stil B: schwebend mit Schatten, ohne Rahmen | Im Vergleich von 5 Varianten am besten |
| Dichte wie Abfielder (4 Spalten bei voller Breite) | Statt dichtem Raster wie Factorio Prints |
| Erst Views, dann Downloads | Ausdrücklicher Wunsch |
| Home B2 statt B | B wirkte nach KI, B2 bricht das gleichförmige Raster auf |
| Kategorie-Viewer: Liste links, Unterkategorien rechts | Echter Viewer für verschachtelte Kategorien statt Deko-Kacheln |
| Angepinnter Eintrag groß (Hero-Karte) | Ein Element sticht heraus, Raster wirkt nicht generisch |
| Kleine Karten zeigen nur Views | Weniger Zahlen pro Karte; Hero und Detailseite zeigen beides |
| Navbar: Home, Library, Favorites, Collections, Stats, Settings + Upload-Button + Avatar | Mehr als nur Home und Library |
| Library zeigt **nur eigene Uploads** | Favorites hat einen eigenen Punkt, sonst doppelt |
| UI-Texte auf Englisch | Vorgabe für UI-Labels |
| Random-Button „Roll the dice“ mit Würfel-Icon | Witzig, aber klar, was er tut |
| Upload standardmäßig privat | Folgt „standardmäßig privat, optional öffentlich“ |
| Smart Import als eigener Tab neben dem Formular | Text und Formular gleichzeitig sichtbar, Markieren-und-Zuweisen funktioniert |
| Kein Player; YouTube nur als Galerie-Thumbnail mit externem Link | „Nur Archiv und Download“, Seite bleibt leicht |

### Ergänzungen 2026-12-17 (nach Review)
| Thema | Entscheidung |
|---|---|
| Vorschaubilder | Zusätzlich **Strg+V aus der Zwischenablage** (z. B. Screenshot mit Win+Shift+S) |
| Text-Inhalte | Einträge können **Text-Inhalte mit Copy-Button** haben; erstes Format **Factorio-Blueprint-String** (Prüfung + Metadaten, kein Renderer). Vorläufig pro Kategorie freischaltbar (Annahme). |
| Blueprint-Bilder | Kein automatischer Renderer vorerst – Screenshot reicht. Renderer als Add-on im Backlog. |
| Review-Fixes | Download-Box einheitlich, „All“-Chip weg ohne Unterkategorien, `GOMEMLIMIT`; Admin-Sicht in Listen wie Mitglieder (Annahme); Instanz-Export mit Passwort-Hashes, als vertraulich gekennzeichnet (Annahme) |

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
- Audit-Log, 2FA
- Virenscanner (ClamAV) als **optionales Add-on**

### Umsetzung
- Bau **in Phasen**, jede Phase für sich lauffähig und getestet (grob: Kern → Sync → Community → Import → Add-ons)
- Arbeitsweise: Chat plant, Claude Code baut. **In der Planungsphase wird kein Code geschrieben.**
- Projekt startet erst nach **Nova**
- Umsetzung über [`ROADMAP.md`](../ROADMAP.md) + [`CLAUDE.md`](../CLAUDE.md) mit `/goal` in einer Cloud-Sitzung; Nicht-Ziel-Punkte in [`backlog.md`](backlog.md)

---

## 3. Offene Fragen

- [ ] **Sichtbarkeit pro Kategorie** (vorläufig als Annahme „ja“ in `ROADMAP.md` gesetzt): Einstellung an der Kategorie, die für alle Einträge darin gilt (z. B. `Medien` immer nur intern, auch im öffentlichen Modus)? Wichtig, wenn Episoden/Musik und öffentlicher Modus zusammenkommen.
- [x] ~~YouTube-Darstellung~~ → entschieden: Galerie-Thumbnail mit externem Link, kein eingebetteter Player
- [ ] **Offene Design-Fragen** (Schrift, Dark Mode prüfen, fehlende Screens, Mobile, Navbar-Overflow/Sticky, globale Suche, Bildformat für Musik, Icon-Set, viele Hauptkategorien): siehe [`design-guide.md`](design-guide.md#offene-design-fragen)
- [ ] Format für Spezifikation/Decision Log festlegen (`docs/*.md` im Repo oder Doc)
- [ ] Hosting für den öffentlichen Modus (Cloudflare Tunnel vs. VPS), später
- [ ] Größenordnung noch nicht einschätzbar (Start: 1 Nutzer, später Dutzende bis Hunderte)

---

## 4. Ideen-Eingang

_Neue Einfälle hier unsortiert sammeln, sie werden beim nächsten Planungsdurchgang einsortiert._

-
