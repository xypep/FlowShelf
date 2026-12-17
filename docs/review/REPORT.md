# Review FlowShelf – Stand nach Phase 6 (2026-12-17)

- **Basis:** Branch `dev` @ `e29dcdb` (Review-Branch `review/2026-12-17`, nur `docs/review/` hinzugefügt)
- **Umfang:** Build, Tests, Durchlauf im echten Prozess mit Beispieldaten, Screenshots aller Seiten (1280×900 hell, 390×844 dunkel), automatische Prüfungen, Funktions-Stichprobe, Abgleich mit `docs/design-guide.md` und `docs/design/mockups/`
- **Nicht im Umfang:** Phase 7/8 (noch nicht gebaut), Code-Audit Zeile für Zeile, echte Repo-Hosts (kein Netz)
- **Rolle:** nur Review – am Code, an `ROADMAP.md`, `PROGRESS.md` und `decisions.md` wurde nichts geändert

---

## 1. Kurzfazit

FlowShelf ist nach Phase 6 in einem **sehr soliden Zustand**: `go vet` und alle 33 Testpakete sind grün, und jede Seite lädt ohne Konsolenfehler, CSP-Verstöße, externe Requests oder horizontales Scrollen. Alle Schritte der Funktions-Stichprobe haben funktioniert, auch der byte-genaue Download, die Rechtegrenzen des Viewers und die Sichtbarkeitsregeln. Die Oberfläche hält sich eng an Design-Guide und Mockups (Tokens, Pillen-Navbar, schattenbasierte Karten, Badges, Dark Mode); die Abweichungen sind fast alle bewusst und in `decisions.md` begründet. Es gibt **keinen roten Fund**. Wichtig vor Phase 7 sind drei Punkte: der Speicherverbrauch nach Last (bleibt minutenlang über 100 MB), die uneinheitliche Download-Box bei mehreren Dateien (ein Fall, den 7.1 ohnehin berührt) und die irreführenden „All“-Chips auf Blatt-Kategorien.

---

## 2. Tests

| Prüfung | Ergebnis |
|---|---|
| `make build` | ok (Binary 18 MB) |
| `go vet ./...` | **ok** (exit 0, keine Ausgabe) |
| `go test -count=1 ./...` | **ok** (exit 0) – 33 Pakete `ok`, Rest `[no test files]`; langsamste: `internal/web` 96,5 s, `internal/images` 27,6 s, `internal/uploads` 5,3 s |
| Umgebung | Go 1.26.0, sqlc 1.29.0, vips 8.15.1 inkl. `libheif-plugin-aomenc`/`-dav1d` (wie HANDOVER §4) |

`go test -race` und `make lint` wurden nicht wiederholt (laut HANDOVER zuletzt grün).

---

## 3. Seiten-Übersicht

**Testdaten (eigene Instanz, frisches `DATA_DIR`):**
- Kategorien `Games → Minecraft → Schematics`, `Games → Factorio → Blueprints`, `3D-Druck`, `Medien → Musik`
- Felder: select, multiselect, text, number mit Einheit, bool, dimensions
- 12 Einträge mit je 2 Bildern: public, unlisted, private und Draft, 1–2 Dateien, ein YouTube-Link
- Main Bus angepinnt und verifiziert, Arduino-Gehäuse verifiziert
- 4 Kommentare, 6 Favoriten, eine öffentliche Sammlung, eine Meldung, ein Kategorie-Vorschlag
- Konten `root` (Admin), `mona` (Moderator), `ulli`/`olga` (Uploader), `vera` (Viewer)
- Leere Zustände auf einer zweiten, frischen Instanz

**Screenshots:** `screenshots/<seite>-1280-light.png` und `screenshots/<seite>-390-dark.png`, alle `fullPage` (Ausnahmen: geöffnete Menüs). Die Mockups liegen im Canvas-Format (`.dc.html`) und rendern nicht eigenständig. Verglichen wurde deshalb mit den Werten und der Struktur aus den Dateien und dem Design-Guide.

**Automatische Prüfungen**, je Seite und Größe (Rohdaten: `tools/checks-*.json`):
- Konsolenfehler und CSP-Verstöße
- externe Requests
- Tap-Ziele unter 44 px in `<main>` (eine absolut positionierte `::after`-Fläche zählt mit; Checkbox/Radio über ihr Label)
- horizontales Scrollen

**Ergebnis über alle 67 Seiten × 2 Größen (134 Screenshots):**
- 0 Konsolenfehler, außer erwarteten 403/404/422-Statuszeilen auf Fehlerseiten
- 0 CSP-Verstöße
- 0 externe Requests
- 0 × horizontales Scrollen
- Tap-Ziele: nur zwei Fälle, beide unkritisch (Spalte „Automatisch“)

| Seite | Screenshots | Abweichungen vom Mockup / Guide | Automatisch |
|---|---|---|---|
| Setup | [hell](screenshots/setup-1280-light.png) · [dunkel](screenshots/setup-390-dark.png) | nicht gemockt; sauber | – |
| Login | [hell](screenshots/login-1280-light.png) · [dunkel](screenshots/login-390-dark.png) | nicht gemockt | – |
| Register (ohne Einladung) | [hell](screenshots/register-1280-light.png) · [dunkel](screenshots/register-390-dark.png) | nicht gemockt | erwartete 403 |
| Invite annehmen | [hell](screenshots/invite-1280-light.png) · [dunkel](screenshots/invite-390-dark.png) | nicht gemockt | Honeypot-Feld `website` 29 px (absichtlich versteckt, kein Fund); Inline-Link „Sign in“ im Satz |
| Home (Viewer) | [hell](screenshots/home-1280-light.png) · [dunkel](screenshots/home-390-dark.png) | Hero-Bild nicht 16:10 → Motiv seitlich beschnitten (F-Y1); Meta der Karten zeigt Blatt-Kategorie („Schematics“) statt Spiel („Minecraft“) | – |
| Home (Admin) | [hell](screenshots/home-admin-1280-light.png) · [dunkel](screenshots/home-admin-390-dark.png) | wie oben | – |
| Home leer | [hell](screenshots/empty-home-1280-light.png) · [dunkel](screenshots/empty-home-390-dark.png) | Leerzustand nach Regel (Überschrift, ein Satz, eine Aktion) | – |
| Account-Menü | [hell](screenshots/account-menu-1280-light.png) · [dunkel](screenshots/account-menu-390-dark.png) | entspricht Mockup; Theme als Segmented statt Zeile „Theme · Light“ (besser) | – |
| Nav-Menü (mobil) | [hell](screenshots/nav-menu-1280-light.png) · [dunkel](screenshots/nav-menu-390-dark.png) | Overflow-Menü (D-22), Mockup offen | – |
| Kategorie Games | [hell](screenshots/category-games-1280-light.png) · [dunkel](screenshots/category-games-390-dark.png) | nah am Mockup; Filter ohne Felder (keine gemeinsamen Felder) | – |
| Kategorie Schematics | [hell](screenshots/category-schematics-1280-light.png) · [dunkel](screenshots/category-schematics-390-dark.png) | Chips „All 2 · Schematics 2“ auf Blatt-Kategorie (F-O2); Größe als Checkboxen statt Segmented; Zähler ändern sich nicht mit aktiven Filtern (F-O3); „Suggest a subcategory“ verloren unter der Filterkarte | – |
| Kategorie Schematics (Admin) | [hell](screenshots/category-schematics-admin-1280-light.png) · [dunkel](screenshots/category-schematics-admin-390-dark.png) | Admin sieht fremde Drafts/Private/Unlisted mitten in der Liste (F-Y4) | – |
| Kategorie: Filter leer | [hell](screenshots/category-filter-empty-1280-light.png) · [dunkel](screenshots/category-filter-empty-390-dark.png) | Leerzustand mit „Clear filters“ ✔ | – |
| Kategorie Musik / 3D-Druck | [Musik](screenshots/category-musik-1280-light.png) · [dunkel](screenshots/category-musik-390-dark.png) · [3D](screenshots/category-3d-druck-1280-light.png) · [dunkel](screenshots/category-3d-druck-390-dark.png) | 16:10 auch für Musik-Cover (offene Design-Frage 8) | – |
| Suche | [hell](screenshots/search-1280-light.png) · [dunkel](screenshots/search-390-dark.png) · [Start](screenshots/search-start-1280-light.png) · [leer](screenshots/search-empty-1280-light.png) | Ergebnisse als Textzeilen ohne Vorschaubild, sonst überall Karten (F-Y3) | – |
| Eintrag (Viewer, 2 Dateien) | [hell](screenshots/entry-1280-light.png) · [dunkel](screenshots/entry-390-dark.png) | kein „Download vX“, Buttons mit Text statt Icon-Buttons (F-O1); Typ-Badge fehlt (kein Typ-Konzept); „40 /s“ mit Leerzeichen | – |
| Eintrag (Besitzer / Admin) | [Besitzer](screenshots/entry-owner-1280-light.png) · [dunkel](screenshots/entry-owner-390-dark.png) · [Admin](screenshots/entry-admin-1280-light.png) · [dunkel](screenshots/entry-admin-390-dark.png) | Besitzer-Aktionen unten in der Box ✔ | – |
| Eintrag (1 Datei, YouTube) | [hell](screenshots/entry-youtube-1280-light.png) · [dunkel](screenshots/entry-youtube-390-dark.png) | entspricht Mockup (Primary + 2 Icon-Buttons); YouTube-Kachel als neutrales Play-Feld, weil Thumbnails in der Testumgebung aus sind | – |
| Eintrag 3D / Draft | [3D](screenshots/entry-3d-1280-light.png) · [dunkel](screenshots/entry-3d-390-dark.png) · [Draft](screenshots/entry-draft-owner-1280-light.png) · [dunkel](screenshots/entry-draft-owner-390-dark.png) | ok | – |
| Profil | [hell](screenshots/profile-1280-light.png) · [dunkel](screenshots/profile-390-dark.png) · [eigenes](screenshots/profile-own-1280-light.png) · [leer](screenshots/empty-profile-1280-light.png) | kein Anzeigename/Bio/„Edit profile“, kein Tab „Favorites“ (D-27); Rollen-Badge in `--accent` sieht aus wie das „Private“-Badge (F-G4) | – |
| Library | [hell](screenshots/library-1280-light.png) · [dunkel](screenshots/library-390-dark.png) · [leer](screenshots/library-empty-1280-light.png) · [leer, frisch](screenshots/empty-library-1280-light.png) | „Export as ZIP“ fehlt (7.1); Aktionen als „Edit“ statt „⋯“; mobil als Kartenliste ✔ | – |
| Favorites | [hell](screenshots/favorites-1280-light.png) · [dunkel](screenshots/favorites-390-dark.png) · [leer](screenshots/favorites-empty-1280-light.png) · [dunkel](screenshots/favorites-empty-390-dark.png) | nicht gemockt; Leerzustand nach Regel | – |
| Collections | [Liste](screenshots/collections-1280-light.png) · [dunkel](screenshots/collections-390-dark.png) · [leer](screenshots/collections-empty-1280-light.png) · [Sammlung](screenshots/collection-1280-light.png) · [neu](screenshots/collection-new-1280-light.png) · [bearbeiten](screenshots/collection-edit-1280-light.png) | nicht gemockt; Sammlungsliste ohne Vorschaubilder wirkt leer (F-G3) | – |
| New entry | [ohne Kategorie](screenshots/entry-new-1280-light.png) · [Blueprints](screenshots/entry-new-category-1280-light.png) · [dunkel](screenshots/entry-new-category-390-dark.png) · [Fehler](screenshots/entry-new-errors-1280-light.png) · [keine Kategorien](screenshots/empty-entry-new-1280-light.png) | einspaltig, rechte Hälfte leer, bis Smart Import (7.2) kommt; Tab „ZIP“ fehlt (7.1) | Tag-Eingabe 42 px hoch innerhalb des Chip-Felds (Feld selbst ≥ 44 px, kein Fund) |
| From repository | [hell](screenshots/entry-new-repository-1280-light.png) · [dunkel](screenshots/entry-new-repository-390-dark.png) | nicht gemockt; klar | – |
| Edit entry / New version / Sync | [Edit](screenshots/entry-edit-1280-light.png) · [Version](screenshots/version-new-1280-light.png) · [Sync](screenshots/entry-sync-1280-light.png) (+ `-390-dark`) | „View entry“ steht als loser Textlink oben rechts | wie New entry |
| Kommentar bearbeiten | [hell](screenshots/comment-edit-1280-light.png) · [dunkel](screenshots/comment-edit-390-dark.png) | – | – |
| Melden (Eintrag / Kommentar) | [Eintrag](screenshots/report-entry-1280-light.png) · [Kommentar](screenshots/report-comment-1280-light.png) (+ `-390-dark`) | nicht gemockt | – |
| Vorschläge | [Liste](screenshots/suggestions-1280-light.png) · [neu](screenshots/suggestion-new-1280-light.png) · [Detail (Admin)](screenshots/suggestion-1280-light.png) · [leer](screenshots/empty-suggestions-1280-light.png) (+ `-390-dark`) | nicht gemockt; klare Entscheidung-Box | – |
| Moderation | [hell](screenshots/moderation-1280-light.png) · [dunkel](screenshots/moderation-390-dark.png) · [leer](screenshots/empty-moderation-1280-light.png) | nicht gemockt; Zerstörerisches abgesetzt ✔ | – |
| Stats | [hell](screenshots/stats-1280-light.png) · [dunkel](screenshots/stats-390-dark.png) · [leer](screenshots/empty-stats-1280-light.png) | 5 statt 4 Kacheln (+ Favorites); kein „of 500 GB“ (D-28); Balken-Diagramm wie Guide | – |
| Settings General | [hell](screenshots/settings-1280-light.png) · [dunkel](screenshots/settings-390-dark.png) | nur Anzeige statt Formular wie im Mockup, kein Instance name / Update-Check (D-28, F-A2) | – |
| Users & roles | [hell](screenshots/settings-users-1280-light.png) · [dunkel](screenshots/settings-users-390-dark.png) | nicht gemockt; mobil als Karten ✔ | – |
| Categories & fields | [Baum](screenshots/settings-categories-1280-light.png) · [leer](screenshots/empty-settings-categories-1280-light.png) · [Kategorie](screenshots/settings-category-edit-1280-light.png) · [Feld](screenshots/settings-field-edit-1280-light.png) (+ `-390-dark`) | nicht gemockt | – |
| Storage / Sync sources | [Storage](screenshots/settings-storage-1280-light.png) · [Sync](screenshots/settings-sync-1280-light.png) (+ `-390-dark`) | Satz „Until this switch is used, `sync_enabled` in the config file decides.“ schwer verständlich (F-G5) | – |
| Fehler 403 / 404 | [403](screenshots/error-403-1280-light.png) · [404](screenshots/error-404-1280-light.png) (+ `-390-dark`) | eine Aktion, ruhig ✔ | erwartete Statuszeile |

---

## 4. Funktions-Stichprobe (im Browser, Playwright)

Rohdaten: `func-results.json`; Skripte: `tools/`.

| Schritt | Ergebnis | Notiz |
|---|---|---|
| Upload mit Dateien (tus über die Dropzone) + 2 Vorschaubilder, 12 Einträge | ok | über das echte Formular; Bilder werden als AVIF/WebP ausgeliefert |
| Download als Viewer → Inhalt gleich | ok | `mainbus-blueprint.bin` (3 MB, Zufallsdaten) und `mainbus.txt`: SHA-256 identisch; `Content-Disposition: attachment`, `nosniff`, Dateiname korrekt |
| Kommentar schreiben (4×, verschiedene Rollen) | ok | ohne Neuladen eingefügt, Zähler steigt, Textfeld wird geleert, Markdown (`**fett**`) gerendert |
| Favorit setzen | ok | `aria-pressed=true`, bleibt nach Reload; Favorites-Seite zeigt 3 Einträge |
| Sammlung anlegen + 2 Einträge hinzufügen | ok | öffentliche Sammlung mit 2 Karten |
| Eintrag verifizieren (Moderator) | ok | Badge auf Detailseite, Karten und Home; „Verified by mona · Moderator“ in den Details |
| Pin (Admin) | ok | Main Bus erscheint als Hero auf Home; Moderator bekommt keinen Pin-Knopf |
| Filter in der Kategorie | ok | „26.3“ → 2 → 1 Karte, URL `?f1=1`, Zusammenfassung „1 result · 26.3“; Tag-Filter per URL ok (`?f1=1&tag=survival`) |
| Suche | ok | „farm“ findet nur den öffentlichen Treffer (Unlisted/Private/Draft nicht); „weizen“ findet „Weizenfarm“ (Präfix); private Einträge anderer werden nicht gefunden |
| Theme-Wechsel | ok | Dark → bleibt nach Reload → zurück auf System |
| Viewer kann nicht hochladen | ok | kein Upload-Knopf; `GET /entries/new` 403, `POST /uploads` 403, `POST /entries` 403 |
| Sichtbarkeit per Direktlink (Viewer) | ok | unlisted `/e/3` 200; private `/e/12` 404, Draft `/e/4` 404, Datei eines privaten Eintrags 404, Bild eines privaten Eintrags 404 |
| Path Traversal (Stichprobe) | ok | `/thumbnails/..%2f..%2fflowshelf.db` und `/static/..%2f..%2fgo.mod` → 404 |
| Melden + Kategorie-Vorschlag (Viewer) | ok | landen in Moderation bzw. Settings › Categories („1 category suggestion waits“) |
| Logs auf Geheimnisse | ok | Requests loggen die Route (`/invite/{token}`), nicht den Token; keine Passwörter/Session-IDs |
| Konsolen-/JS-Fehler | ok | nur der absichtlich ausgelöste 403 |

---

## 5. Funde nach Schwere

### 🔴 Kaputt / Sicherheit

Keine. Alle Rechte- und Sichtbarkeitsproben griffen. Downloads sind sauber, die CSP ist streng, es gibt keine externen Requests und keine Geheimnisse im Log.

### 🟠 UX-Fehler

**F-O1 – Download-Box bei mehreren Dateien ohne Hauptaktion und mit anderem Button-Layout**
- **Seite:** Detailseite – [entry-1280-light](screenshots/entry-1280-light.png) vs. [entry-youtube-1280-light](screenshots/entry-youtube-1280-light.png)
- **Beschreibung:** Hat die aktuelle Version zwei oder mehr Dateien, fehlt der große „Download vX“-Button.
  - Favorit und Sammlung werden dann zu breiten Text-Buttons, statt neben dem Download als Icon-Buttons zu stehen. Die Box sieht so je nach Dateizahl komplett anders aus.
  - Die wichtigste Aktion der Seite ist ein kleiner sekundärer „Download“-Knopf je Datei.
  - Das ist begründet (D-25), fühlt sich aber an wie zwei verschiedene Seiten.
- **Vorschlag:** Mit 7.1 einen Primary „Download vX (ZIP)“ für mehrteilige Versionen anbieten und die Dateiliste darunter lassen. Favorit und Sammlung in beiden Fällen gleich darstellen (Icon-Buttons mit `aria-label` neben dem Primary).

**F-O2 – „All“-Chip auf Blatt-Kategorien ist irreführend**
- **Seite:** Kategorie – [category-schematics-1280-light](screenshots/category-schematics-1280-light.png)
- **Beschreibung:** In „Schematics“ (keine Unterkategorien) stehen „All 2“ und „Schematics 2“ (aktiv).
  - „All“ führt laut D-24 zur Oberkategorie Minecraft. Der Name verspricht aber „alle Einträge hier“.
  - Die gleichen Zahlen verstärken die Verwirrung: Man klickt „All“ und landet überraschend eine Ebene höher.
- **Vorschlag:** Auf Blatt-Kategorien den Chip „All“ in „All in Minecraft“ umbenennen (bzw. „← Minecraft“) oder die Chip-Reihe ganz weglassen, wenn es keine Geschwister gibt. Der Breadcrumb deckt das ab.

**F-O3 – Filter-Zähler ignorieren aktive Filter**
- **Seite:** Kategorie – [category-schematics-1280-light](screenshots/category-schematics-1280-light.png)
- **Beschreibung:** Mit „26.3“ gesetzt stehen weiter „Decoration 1“, „medieval 1“ usw. da. Diese Kombinationen ergeben aber 0 Treffer. Das ist so entschieden (D-24), führt aber direkt in leere Ergebnisse.
- **Vorschlag:** Zähler unter Berücksichtigung der anderen Filtergruppen berechnen (übliches Facetten-Verhalten), oder Optionen mit 0 Treffern ausgegraut zeigen. Kann warten, wenn die Abfragekosten in 8.3 dagegen sprechen.

**F-O4 – (Betrieb) Speicher bleibt nach Last lange über dem Ziel von 100 MB**
- **Seite:** – (Prozess)
- **Beschreibung:** Frisch gestartet im Leerlauf: 40 MB RSS (deckt sich mit HANDOVER). Nach Benutzung bleibt der Wert aber deutlich höher und fällt nur langsam:

  | Instanz | nach Last | ~15 min später im Leerlauf |
  |---|---|---|
  | Hauptinstanz (~30 Logins, Uploads, ~150 Seitenaufrufe) | 176 MB | 107 MB |
  | Leere Instanz (Setup + ~20 Seiten) | 110 MB | 99 MB |

  Eingegrenzt: Seitenaufrufe kosten fast nichts (+0,2 MB je Seite). Jeder **Login/Setup** hebt den RSS um 15–20 MB (argon2id mit 19 MiB). Die Go-Runtime gibt den Speicher nur langsam an das System zurück; `GOMEMLIMIT` oder `debug.SetMemoryLimit` sind nirgends gesetzt.
- **Vorschlag:** In 8.3 nicht nur „frisch gestartet“ messen, sondern auch nach einem Login und einigen Uploads. Prüfen:
  - `GOMEMLIMIT` (z. B. 80 MiB) im Dockerfile/Compose
  - oder `debug.FreeOSMemory()` nach einem Passwort-Hash (selten, billig)

### 🟡 Abweichung vom Design

**F-Y1 – Hero-Karte beschneidet das Vorschaubild**
- **Seite:** Home – [home-1280-light](screenshots/home-1280-light.png), [home-390-dark](screenshots/home-390-dark.png)
- **Beschreibung:** Das Hero-Bild ist etwa 1,42:1 statt 16:10. Das Motiv wird links und rechts abgeschnitten (im Testbild fehlt „m“ von „mainbus“, mobil noch mehr). Der Guide verlangt „Echte Vorschaubilder in einheitlichem 16:10“; das Mockup lässt das Bild die Höhe füllen.
- **Vorschlag:** Hero-Bild fest auf 16:10 setzen und den Textbereich darunter flexibel lassen, oder `object-position` bewusst wählen. Mobil reicht 16:10 ohnehin.

**F-Y2 – Kartenmeta zeigt Blatt-Kategorie statt Einordnung**
- **Seite:** Home, Favorites, Profil
- **Beschreibung:** Das Mockup zeigt „Minecraft“, „Satisfactory“, „3D Printing“. Die Umsetzung zeigt „Schematics“, „Blueprints“, „Musik“. Bei vielen Spielen sagt „Blueprints“ nicht, welches Spiel gemeint ist (Factorio? Satisfactory?).
- **Vorschlag:** In der Karten-Meta die zweite Ebene zeigen (bzw. „Factorio · Blueprints“, gekürzt), wie es die Hero-Karte schon tut.

**F-Y3 – Suchergebnisse ohne Vorschaubild**
- **Seite:** Suche – [search-1280-light](screenshots/search-1280-light.png)
- **Beschreibung:** Überall sonst sind Einträge Karten mit 16:10-Bild. Die Suche zeigt reine Textzeilen. Der Guide sagt „der Inhalt (Vorschaubilder, Titel) steht im Mittelpunkt“.
- **Vorschlag:** Kompaktkarte aus dem Guide verwenden (Thumbnail 88×56 + Titel + Meta) – sie existiert schon bei „Similar entries“.

**F-Y4 – Staff sieht fremde Drafts/Private/Unlisted mitten in öffentlichen Kategorien**
- **Seite:** Kategorie als Admin – [category-schematics-admin-1280-light](screenshots/category-schematics-admin-1280-light.png)
- **Beschreibung:** Für Admin/Moderation listet die Kategorie auch fremde Entwürfe, private und unlisted Einträge, mit Badge. Kopfzahl und Filter-Zähler weichen damit von der Sicht der Mitglieder ab (4 statt 2). Das ist per `EntryScope.All` gewollt, widerspricht aber dem Satz in D-13 („Unlisted-Einträge anderer erscheinen nie in Listen“) und dem Kommentar an `ListedSQL`. Beim Kuratieren sieht der Admin so nie, was Mitglieder sehen.
- **Vorschlag:** Entweder Staff in Kategorie-Listen wie Mitglieder behandeln (fremde Unveröffentlichte nur in der Moderation) oder einen Schalter „Show unpublished“ anbieten. Mindestens D-13 und den Code-Kommentar angleichen.

### 🟢 Polish

**F-G1 – Breadcrumb bricht mobil mit führendem „/“ um**
- **Seite:** [entry-390-dark](screenshots/entry-390-dark.png)
- **Beschreibung:** Die zweite Zeile beginnt mit „/ Main Bus …“.
- **Vorschlag:** Trenner per `::before` an das folgende Element binden oder den aktuellen Titel mobil weglassen (er steht direkt darunter als H1).

**F-G2 – Einheit mit Leerzeichen**
- **Seite:** Detailseite
- **Beschreibung:** „Throughput 40 /s“.
- **Vorschlag:** Kein Leerzeichen vor Einheiten, die mit `/` oder `%` beginnen, bzw. die Einheit im Feld so speichern lassen.

**F-G3 – Sammlungsliste ohne Bilder**
- **Seite:** [collections-1280-light](screenshots/collections-1280-light.png)
- **Beschreibung:** Eine Zeile mit Name, Badge und „2 entries“ wirkt leer neben den Bildkarten überall sonst.
- **Vorschlag:** 2–3 Mini-Thumbnails wie im Kategorie-Viewer.

**F-G4 – Rollen-Badge sieht aus wie das „Private“-Badge**
- **Seite:** [profile-1280-light](screenshots/profile-1280-light.png)
- **Beschreibung:** „Uploader“ in `--accent` (dunkel). Der Guide reserviert dunkel für Sichtbarkeit „Private“.
- **Vorschlag:** Neutrales Typ-Badge (`--tonal`/`--text-muted`).

**F-G5 – Unklarer Hinweis unter Sync**
- **Seite:** [settings-sync-1280-light](screenshots/settings-sync-1280-light.png)
- **Beschreibung:** „Until this switch is used, `sync_enabled` in the config file decides.“ ist schwer verständlich.
- **Vorschlag:** Etwa „Set by `sync_enabled` in the config file until you change it here.“

**F-G6 – Favorit-Status nur am gefüllten Herz erkennbar**
- **Seite:** [entry-1280-light](screenshots/entry-1280-light.png) vs. [entry-owner-1280-light](screenshots/entry-owner-1280-light.png)
- **Beschreibung:** Die Beschriftung bleibt „Favorite“. `aria-pressed` ist korrekt, sichtbar ist der Zustand aber nur am Icon.
- **Vorschlag:** „Favorited“ / „Remove favorite“ als Text, wenn gesetzt.

**F-G7 – „Suggest a subcategory“ verloren**
- **Seite:** [category-schematics-1280-light](screenshots/category-schematics-1280-light.png)
- **Beschreibung:** Kleiner grauer Link unter der Filterkarte, weit weg von den Chips.
- **Vorschlag:** Ans Ende der Chip-Reihe oder in den Seitenkopf.

**F-G8 – Einladungslink mit falschem Host**
- **Seite:** Users & roles
- **Beschreibung:** Läuft die Instanz nicht auf dem Standard-Port, zeigt der erzeugte Link `http://localhost:8080/invite/…` (aus `base_url`) statt der tatsächlichen Adresse. In Produktion ist `base_url` gesetzt, lokal stolpert man darüber.
- **Vorschlag:** Warnung im Log/Settings, wenn `base_url` nicht zum `listen_addr` passt, oder Default aus `listen_addr` ableiten.

---

## 6. Auffällige Annahmen aus `docs/decisions.md`

| Entscheidung | Was sich in der Bedienung komisch anfühlt |
|---|---|
| **D-25** kein großer Button bei mehreren Dateien | Siehe F-O1: Die Box wechselt je nach Dateizahl ihr Layout. Die Begründung („der Button verspricht nie mehr, als er liefert“) ist richtig, das Ergebnis aber uneinheitlich. Mit 7.1 (ZIP) lösbar. |
| **D-24** „All“ führt in Blatt-Kategorien zur Oberkategorie; Zähler ignorieren andere Filter | Siehe F-O2/F-O3. Beides ist technisch sauber, aber Nutzer lesen „All“ und Zahlen anders. |
| **D-13 vs. `EntryScope.All`** Staff sieht alles in Listen | Siehe F-Y4. Der Text der Entscheidung und das Verhalten widersprechen sich teilweise. |
| **D-28** Settings General nur als Anzeige | Der Admin landet auf einer Seite, auf der er (außer Theme) nichts einstellen kann. Zugangsmodus/Registrierung brauchen Config + Neustart. Folgerichtig nach Quellenrang, aber die erste Settings-Seite fühlt sich wie ein Info-Panel an. Für einen Self-Hoster ok, solange der Hinweis auf den Config-Schlüssel bleibt. |
| **D-22** Theme per Cookie je Browser, nicht je Konto | Wer auf zwei Geräten arbeitet, stellt das Theme zweimal ein. Begründet und vertretbar. |
| **D-27** Profil ohne Anzeigename/Bio/Favorites-Tab | Das Profil-Mockup wirkt deutlich persönlicher. Der Kopf ist jetzt nur Initiale + Benutzername + Rolle. Für Phase 8/Backlog notieren. |
| **D-33** Pin verfällt, wenn der Eintrag nicht mehr öffentlich ist | Sinnvoll, aber still: Der Admin erfährt es nicht. Ein Hinweis in Moderation/Stats wäre hilfreich (Backlog). |

---

## 7. Empfehlung

**Vor oder mit Phase 7 beheben:**
1. **F-O1** Download-Box vereinheitlichen. 7.1 bringt ohnehin den ZIP-Export des Eintrags; dabei „Download vX“ auch für mehrteilige Versionen anbieten und die Icon-Buttons gleich lassen.
2. **F-O2** „All“-Chip auf Blatt-Kategorien umbenennen oder ausblenden (klein, ein Template).
3. **F-Y4** Listenregel für Staff klären und D-13 / Code-Kommentar angleichen. Betrifft auch den ZIP-Export „Kategorie“ in 7.1: Was exportiert ein Admin – auch fremde Drafts?
4. **F-O4** Speicher nach Last als Messpunkt für 8.3 vormerken; `GOMEMLIMIT` früh testen, weil es sonst die Abnahme von 8.3 kippen kann.

**Kann warten (8.x oder Backlog):**
- F-O3 (Facetten-Zähler), F-Y1 (Hero-Seitenverhältnis), F-Y2 (Karten-Meta), F-Y3 (Suche mit Thumbnails)
- alle 🟢-Punkte (F-G1 bis F-G8)
- die Punkte zu D-27/D-28/D-33 aus Abschnitt 6

**Gut gelöst und beibehalten:** strenge CSP ohne Inline-Code, alles ohne JavaScript bedienbar, Tap-Ziele fast lückenlos ≥ 44 px, saubere Leerzustände mit genau einer Aktion, konsequente Sichtbarkeitsregeln (Suche, Direktlink, Dateien, Bilder), Dark Mode ohne Kontrastprobleme, mobile Tabellen als Kartenlisten.

---

## Anhang: Reproduktion

- Skripte unter `tools/` (Testpasswörter nur für die lokale Wegwerf-Instanz):
  - `seed1.py` – Kategorien, Felder, Konten per HTTP
  - `imgs.py` – Testbilder
  - `seed2.js` – Einträge über das echte Formular inkl. tus-Upload
  - `func.js` – Stichprobe
  - `shots.js` – Screenshots und Prüfungen; Seitenlisten in `pages-*.json`
- Server: `FLOWSHELF_DATA_DIR=… FLOWSHELF_LISTEN_ADDR=127.0.0.1:18080 FLOWSHELF_YOUTUBE_THUMBNAILS=false ./bin/flowshelf serve`
