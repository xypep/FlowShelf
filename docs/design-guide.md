# FlowShelf – Design-Guide

> **Quelle:** Design-Canvas [FlowShelf Design](https://claude.ai/artifact/FzXnbqDbbbtxvye9h8b62z), Stand 2026-12-15.
> Mockups als Referenz unter [`docs/design/mockups/`](design/mockups/). Design-Entscheidungen in [`zwischenstand.md`](zwischenstand.md#design).


## Kurzbeschreibung
Ruhig, aufgeräumt, warm. Ein beiger Grund, fast schwarze Akzente, weiche schwebende Karten.
Leitidee: Der Inhalt (Vorschaubilder, Titel) steht im Mittelpunkt, die Oberfläche tritt zurück.
Farbe trägt nur dort Bedeutung, wo sie etwas sagt: Verified, Pinned und Status.

## Design-Tokens

```css
:root {
  /* Farben: hell (Standard) */
  --bg:            #F7F3EA; /* Seitenhintergrund, warmes Beige */
  --surface:       #FFFDF8; /* Karten, Panels, Navbar */
  --surface-sunk:  #FBF8F1; /* Seitenleisten, Tabellenkopf, Import-Feld */
  --tonal:         #EFE9DC; /* Segmented-Control-Track, neutrale Badges */
  --tonal-soft:    #F3EEE3; /* Chips, Tags, aktive Listenzeile */
  --thumb:         #E3DDD0; /* Platzhalter für Vorschaubilder */
  --text:          #1C1B19;
  --text-body:     #2E2C28; /* lange Fließtexte */
  --text-muted:    #4A463E; /* inaktive Navigation, Labels */
  --text-subtle:   #6B665C; /* Meta-Angaben, Zahlen-Labels */
  --border:        rgba(28,27,25,0.08); /* Trennlinien */
  --border-strong: rgba(28,27,25,0.14); /* Inputs, Secondary-Buttons */
  --border-dashed: rgba(28,27,25,0.22); /* Dropzone, Draft */
  --accent:        #1C1B19; /* Primary-Button, aktive Pille */
  --on-accent:     #FFFDF8;

  /* Bedeutungsfarben */
  --verified-bg:   #DCEBFA;  --verified-fg: #1D5C99;
  --pinned-bg:     #F3E6C4;  --pinned-fg:   #7A5A12;
  --success:       #3E8A4B;  --success-fg:  #2F6B3A;
  --warning:       #C98A1B;  --warning-fg:  #8A5A0B;
  --danger:        #A33A2E;
  --selection:     #9CC3EB;  /* Rahmen für „aus Import“ */

  /* Schrift */
  --font-sans: -apple-system, BlinkMacSystemFont, "SF Pro Text", Inter, "Segoe UI", sans-serif;
  --fs-xs: 12px;  --fs-sm: 13px;  --fs-base: 15px;  --fs-md: 16px;
  --fs-lg: 18px;  --fs-xl: 24px;  --fs-2xl: 28px;   --fs-3xl: 32px;
  --fw-regular: 400; --fw-medium: 500; --fw-semibold: 600; --fw-bold: 700;
  --lh-tight: 1.2;  --lh-body: 1.55;
  --tracking-heading: -0.02em;

  /* Abstände (4er-Raster) */
  --space-1: 4px;   --space-2: 8px;   --space-3: 12px;  --space-4: 16px;
  --space-5: 20px;  --space-6: 24px;  --space-7: 28px;  --space-8: 32px;
  --space-10: 40px; --space-12: 48px; --space-20: 80px;

  /* Radien */
  --radius-badge: 6px;    /* Badges */
  --radius-chip:  8px;    /* Tags, Chips, Thumbnails in Listen, Segment-Innenteil */
  --radius-item:  10px;   /* Listenzeilen, Galerie-Thumbnails */
  --radius-ctrl:  12px;   /* Buttons, Inputs, Segmented-Track */
  --radius-card:  14px;   /* kleine Karten */
  --radius-panel: 16px;   /* große Karten, Panels */
  --radius-pill:  999px;  /* nur Navbar, Navbar-Items, Avatar, Switch */

  /* Schatten */
  --shadow-xs:   0 1px 2px rgba(28,27,25,0.08);
  --shadow-card: 0 1px 2px rgba(28,27,25,0.06), 0 8px 24px rgba(28,27,25,0.09);
  --shadow-card-hover: 0 2px 4px rgba(28,27,25,0.07), 0 12px 32px rgba(28,27,25,0.12);
  --shadow-pop:  0 1px 2px rgba(28,27,25,0.08), 0 12px 32px rgba(28,27,25,0.14);

  /* Breakpoints (Referenz, in @media als Zahl verwenden) */
  --bp-sm: 640px; --bp-md: 900px; --bp-lg: 1200px;

  /* Layout & Bewegung */
  --page-max: 1200px;
  --tap-min: 44px;
  --ease-out: cubic-bezier(0.2, 0.8, 0.2, 1);
  --dur-fast: 120ms; --dur-base: 180ms;
}

/* Dark Mode: Vorschlag, nicht gemockt. Tiefe über hellere Flächen statt Schatten */
:root[data-theme="dark"] {
  --bg: #1A1917;  --surface: #24221F;  --surface-sunk: #201E1B;
  --tonal: #34312C;  --tonal-soft: #2C2A26;  --thumb: #3A3631;
  --text: #F2EEE6;  --text-body: #E2DDD3;  --text-muted: #C9C2B5;  --text-subtle: #A39C8F;
  --border: rgba(255,255,255,0.08);  --border-strong: rgba(255,255,255,0.14);
  --border-dashed: rgba(255,255,255,0.22);
  --accent: #F2EEE6;  --on-accent: #1A1917;
  --verified-bg: #1E3A57;  --verified-fg: #A9CDF2;
  --pinned-bg: #4A3B17;    --pinned-fg: #E8CE8A;
  --success: #6DB37A;  --success-fg: #8FCB9A;
  --warning: #E0A84A;  --warning-fg: #EBC07A;
  --danger: #E08A7E;
  --shadow-card: 0 1px 2px rgba(0,0,0,0.3);
  --shadow-card-hover: 0 2px 6px rgba(0,0,0,0.35);
  --shadow-pop: 0 8px 24px rgba(0,0,0,0.45);
}
```

## Layout
- **Seite:** Hintergrund `--bg`, Inhalt zentriert mit `max-width: var(--page-max)`.
  Seitenrand 24px (16px unter `--bp-sm`), oben 24px, unten 80px.
- **Vertikaler Rhythmus:** 24px zwischen Blöcken innerhalb einer Seite, 40px zwischen großen Sektionen (Home).
- **Raster:** Karten über `grid-template-columns: repeat(auto-fill, minmax(min(250px, 100%), 1fr))`
  mit 20–24px Gap. Bei 1200px ergibt das 4 Spalten, auf dem Handy 1 Spalte.
- **Zweispaltige Seiten:** Flex-Reihe mit `flex-wrap`. Seitenleiste `flex: 1 1 220–240px`,
  Hauptbereich `flex: 999 1 520–560px; min-width: 0`. Auf kleinen Bildschirmen stapelt sich das automatisch.
- **Navigationsleiste:** Pille oben im Inhaltsfluss, nicht sticky (siehe Offene Fragen).
- **Inhaltsbereich:** Karten und Panels liegen auf `--bg`. Keine Vollflächen-Sektionen in Farbe.

## Komponenten

**Navigationsleiste**
Pille in `--surface` mit `--shadow-card`, Innenabstand 8px (links 24px).
Links Wortmarke „FlowShelf“ (18px, bold), daneben die Items Home, Library, Favorites, Collections, Stats, Settings.
Das aktive Item ist eine dunkle Pille (`--accent`), die anderen sind Text in `--text-muted`.
Rechts der Upload-Button (dunkle Pille mit Plus-Icon) und der Avatar (44px, Initiale).
Klick auf den Avatar öffnet das Account-Menü. Die Items brechen auf schmalen Bildschirmen um.

**Karten**
- *Standard:* `--surface`, `--radius-card`, `--shadow-card`, kein Rahmen. Bild 16:10 oben.
  Darunter 12–16px Padding mit optionalem Badge, Titel (15–16px, semibold) und Meta-Zeile (Kategorie links, Views rechts).
- *Hero (angepinnt):* doppelt so breit, Bild füllt die Höhe. Titel 24px, beide Kennzahlen (Views, dann Downloads).
- *Kompakt (Listen, Seitenleiste):* Thumbnail 88×56 plus Titel und Meta, horizontal.
- Die ganze Karte ist ein `<a>`.

**Badges**
6px Radius, 12px semibold, Padding 3×8px.
- *Verified:* `--verified-bg/fg` mit Haken-Icon.
- *Pinned:* `--pinned-bg/fg` mit Pin-Icon.
- *Typ* (Blueprint, Schematic …): `--tonal` mit `--text-muted`.
- *Sichtbarkeit:* Public neutral, Private dunkel (`--accent`), Draft gestrichelt.
Status nie nur über Farbe zeigen, immer mit Text oder Icon.

**Buttons**
- *Primary:* `--accent` auf `--on-accent`, Höhe 44px (48px im Download-Panel), Radius 12px, 15px semibold.
- *Secondary:* transparent oder `--surface`, Rahmen `--border-strong`.
- *Icon-Button:* 44–48px quadratisch, mit Pflicht-`aria-label`.
- *Text-Link-Button:* unterstrichen, Offset 3px.
- Beschriftung ist immer Verb plus Objekt („Publish entry“, „Post comment“, „Copy link“).

**Formulare**
Label sitzt immer sichtbar über dem Feld (14px, semibold).
Input: mindestens 44px hoch, Radius 12px, Rahmen `--border-strong`, Hintergrund `--surface`.
Hinweise stehen darunter in 13px `--text-subtle`.
Felder pro Kategorie werden in einem `<fieldset>` mit Legend gruppiert.
Tags sind Chips im Eingabefeld. Die Dropzone hat einen gestrichelten Rahmen und einen Klick-Fallback („browse“).
Switches sind `role="switch"`, 48×28.

**Filter**
Seitenleiste in einer Karte.
Suchfeld, „Verified only“-Checkbox, Checkbox-Listen mit Anzahl rechts, Segmented-Control für Größe, Tag-Chips (aktiv dunkel).
Ganz unten „Clear filters“.
Über dem Raster steht eine Zusammenfassung: „38 results · Verified · 26.3 · farm“.

**Tabs / Segmented**
- *Segmented:* Track `--tonal`, 4px Padding, Radius 12px. Aktives Segment `--surface` mit `--shadow-xs`, Radius 8px.
  Für Popular/Trending, Visibility, Zeitraum und Theme.
- *Unterstrichene Tabs:* für Seitenbereiche (Profil). 2px Linie unten in `--accent`.

**Galerie**
Großes Bild 16:10 mit `--radius-panel` und `--shadow-card`.
Darunter eine Leiste mit 5 Thumbnails. Das aktive hat einen 2px dunklen Rahmen.
Ein YouTube-Link erscheint als Thumbnail mit Play-Icon (öffnet extern, kein eigener Player).

**Download-Box**
Panel rechts auf der Detailseite. Von oben nach unten:
1. Badges
2. Titel (28px)
3. Autor mit Avatar und „Updated …“
4. Kennzahlen-Leiste (Views, Downloads, Favorites, Created) zwischen zwei Trennlinien
5. Primary „Download vX“ plus Icon-Buttons (Favorit, Sammlung, ZIP-Export)
6. Versionsliste (aktuelle Version hinterlegt mit `--tonal-soft`)
7. Sync-Hinweis mit Icon („Synced from GitHub · repo · checked 2 h ago“)

**Kommentare**
Avatar 36px, Name semibold, Zeit in `--text-subtle`, Text 15px mit 1.55 Zeilenhöhe.
Darunter, durch eine Linie getrennt, ein Formular mit Label, Textarea und „Post comment“ rechtsbündig.

**Leere Zustände** (noch nicht gemockt, Regeln)
- Überschrift sagt, was fehlt („No favorites yet“).
- Eine Zeile sagt, warum und was hier erscheinen wird.
- Genau ein Button mit Verb plus Objekt („Browse categories“, „Upload your first entry“).
- Bei leerer Suche oder leeren Filtern: neutraler Ton und „Clear filters“ anbieten.
- Kein reines Bild ohne Aktion. Leerzustände erst zeigen, wenn fertig geladen ist (vorher Skeleton).

**Weitere**
- *Kategorie-Viewer (Home):* Karte mit Hauptkategorien links (Liste, aktive Zeile `--tonal`, Anzahl rechts).
  Rechts Titel, „View all N“ und „Roll the dice“, darunter Unterkategorie-Zeilen mit Anzahl, Kind-Kategorien und 3 Mini-Thumbnails.
- *Tabelle (Library, Stats):* echtes `<table>`, Kopf auf `--surface-sunk`, nur horizontale Linien, Zahlen rechtsbündig.
- *Account-Menü:* Popover in `--surface`, `--shadow-pop`, Radius 16px.
  Kopf mit Avatar, Name und Rolle, dann Items mit 44px Höhe. Moderation mit Zähler. „Sign out“ in `--danger`, abgesetzt.
- *Diagramm (Stats):* Balken in einer Farbe (`--text-muted`), oben 4px gerundet.
  Hilfslinien dezent, Tooltip per `title`, Achsen mit wenigen Labels.

## Zustände
- **Hover:** Karten bekommen `--shadow-card-hover` (optional `translateY(-1px)`), 150ms `--ease-out`.
  Listenzeilen und Menü-Items bekommen `--tonal-soft` als Hintergrund. Links werden dunkler.
  Hover-Effekte nur in `@media (hover: hover) and (pointer: fine)`.
- **Press:** Buttons `transform: scale(0.97)` bei `:active`.
- **Fokus:** `:focus-visible { outline: 2px solid var(--accent); outline-offset: 2px; }`. Nie `outline: none` ohne Ersatz.
- **Laden:** unter 1 s nichts zeigen. Danach Skeletons in Kartenform (`--thumb`-Flächen, ohne Shimmer oder mit sehr dezentem).
  Buttons zeigen während eines Requests einen Spinner im Button und sind deaktiviert (kein Doppel-Submit).
  Uploads ab etwa 10 s mit Fortschrittsbalken und Cancel.
- **Fehler:** Rahmen des Felds in `--danger`, Meldung darunter (13px, `--danger`, mit `aria-describedby`).
  Validierung bei `blur`, nicht beim Tippen. Serverfehler als Hinweisbox mit „Retry“.
- **Deaktiviert:** `opacity: 0.45; cursor: not-allowed;` ohne Hover-Effekt. Grund per Tooltip oder Hinweistext nennen.
- **Erfolg:** kurzer Toast unten (pausiert bei Hover/Fokus), wo möglich mit „Undo“ statt Bestätigungsdialog.
- **Reduzierte Bewegung:** `@media (prefers-reduced-motion: reduce)` schaltet alle Transitions ab.

## Seitenaufbau

**Home**
1. Navbar
2. Kategorie-Viewer: Hauptkategorien links. Rechts aktive Kategorie mit „View all“ und „Roll the dice“, darunter Unterkategorie-Zeilen.
3. „Featured“ mit Segmented Popular/Trending
4. Angepinnter Eintrag als Hero-Karte, daneben 2×2 kleine Karten
5. Reihe mit 4 weiteren Karten
6. „Load more“

**Kategorie-Ansicht**
1. Navbar
2. Breadcrumb
3. Titel und Anzahl
4. Unterkategorie-Chips (All, Schematics …)
5. Zweispaltig: links Filter-Karte. Rechts Ergebnis-Zusammenfassung mit Sortierung, darunter Karten-Raster, darunter Seitenwechsel.

**Detailseite**
1. Navbar
2. Breadcrumb
3. Zweispaltig: links Galerie, rechts Download-Box
4. Zweispaltig: links Description, Details (Felder und Tags) und Comments; rechts „Similar entries“

**Library**
1. Navbar
2. Titel mit „Export as ZIP“ und „New entry“
3. Segmented All / Public / Private / Drafts mit Anzahl, rechts Suche
4. Tabelle: Entry, Visibility, Views, Downloads, Updated, Sync, Aktionen
5. „Showing X of Y“

**Upload / Import**
1. Navbar
2. Titel „New entry“ mit Tabs Smart import / From repository / ZIP
3. Zweispaltig:
   - Links Smart Import: eingefügter Text, Toolbar „Selection to“ mit Feld-Buttons, Legende markiert/zugewiesen.
   - Rechts Formular: Category, Title, Description, Kategorie-Felder, Tags, Files, Preview images, YouTube link, Visibility (Default Private), dann Save draft und Publish entry.

## Do's und Don'ts
- ✅ **Akzentfarbe nur für Bedeutung (Verified, Pinned, Status).** Sonst verliert sie ihre Signalwirkung.
- ✅ **Ein Element pro Bereich hervorheben (z. B. angepinnter Eintrag groß).** Gleichförmige Raster wirken generisch und nach KI.
- ✅ **Echte Vorschaubilder in einheitlichem 16:10.** Das Raster bleibt ruhig, und es gibt keinen Layout-Shift.
- ✅ **Zahlen mit `font-variant-numeric: tabular-nums`.** Zahlen springen nicht und lassen sich vergleichen.
- ✅ **Halbtransparente Rahmen und Trennlinien.** Sie funktionieren auf allen Flächen und im Dark Mode.
- ✅ **Labels über Feldern und Buttons mit Verb plus Objekt.** Klarer und barrierearm.
- ✅ **Klickflächen ab 44px.** Touch-tauglich.
- ❌ **Keine Pillenform für normale Buttons außerhalb der Navbar.** Die Pille ist das Erkennungszeichen der Navbar.
- ❌ **Keine Deko-Icons, Verläufe, Glows, Emojis.** Das sind typische KI-Merkmale und lenken vom Inhalt ab.
- ❌ **Keine Taglines oder Füllsätze unter Überschriften.** Sie sagen nichts und kosten Platz.
- ❌ **Keine Rahmen und Schatten gleichzeitig auf Karten.** Variante B ist schattenbasiert, beides wirkt unruhig.
- ❌ **Keine Farbe als einziges Unterscheidungsmerkmal.** Wichtig für Farbschwäche und Lesbarkeit.
- ❌ **Keine Google Fonts vom Google-CDN.** DSGVO-Risiko; Schriften selbst hosten.
- ❌ **Kein `transition: all`, kein `100vh`.** Das macht Theme-Wechsel zäh und bricht auf Mobile Safari.

## Umsetzungshinweise (Go + templ + HTMX)

**Einfach mit HTML/CSS + HTMX**
- Tokens als CSS-Variablen in einer `base.css`. Dark Mode per `[data-theme="dark"]`.
- Filter: `<form hx-get="/c/minecraft" hx-trigger="change, input delay:300ms from:input[type=search]" hx-target="#results" hx-push-url="true">`.
- Tabs und Segmented (Popular/Trending, Library-Filter): Links oder Buttons mit `hx-get` und `hx-target`, Zustand in der URL.
- Kategorie-Viewer: Klick auf eine Hauptkategorie lädt rechts mit `hx-get` den Teil-Template nach.
- „Load more“ und Seitenwechsel: `hx-get` mit `hx-swap="beforeend"` bzw. normale Links mit `hx-boost`.
- Kommentare: `hx-post` mit `hx-swap="beforeend"` in die Liste, Button mit `hx-disabled-elt="this"`.
- Lade-Indikatoren: `hx-indicator` mit CSS-Klasse `.htmx-request`.
- Account-Menü: Popover API (`popovertarget`) oder `<details>`/`<summary>`, ohne JS.
- Bilder: `loading="lazy"`, `width`/`height` bzw. `aspect-ratio`, serverseitig als WebP/AVIF-Thumbnails.
- Diagramm in Stats: serverseitig gerendertes SVG oder CSS-Balken, Tooltip per `<title>`.
- Favorit-Button: `hx-post` mit Austausch des Buttons (optimistisch per CSS-Klasse).

**Minimales JS nötig**
- **Theme:** 5-Zeilen-Inline-Script im `<head>`, das `data-theme` vor dem ersten Paint setzt (kein Aufblitzen).
- **Smart Import:** `window.getSelection()` plus Klick auf einen Feld-Button schreibt in das Input.
  Etwa 30–50 Zeilen Vanilla JS. Zuordnungen als `<mark>` hervorheben.
- **Dropzone:** Drag-and-drop-Events; Fallback ist das normale `<input type="file">`. Upload-Fortschritt per `XMLHttpRequest`/`fetch` mit Progress.
- **Copy link** (Invite): `navigator.clipboard.writeText`.
- **Galerie:** Thumbnail-Klick tauscht das Hauptbild (ein paar Zeilen JS oder `hx-get` auf ein Fragment).

**Vermeiden**
- SPA-Frameworks, UI-Bibliotheken, Animations-Libraries
- Schwere Karussells, Parallax, Scroll-Animationen
- Client-seitiges Rendering von Listen
- Externe Fonts, Tracker oder Einbettungen ohne Not; YouTube nur als Link bzw. Thumbnail

## Offene Design-Fragen
1. **Schrift:** vorerst System-Font. Die früher gemochte Schrift ist noch nicht gefunden.
2. **Dark Mode:** Tokens sind ein Vorschlag, aber nicht gemockt und nicht visuell geprüft.
3. **Nicht gestaltet:** Favorites, Collections, Moderationswarteschlange, Admin-Bereiche in Settings (Users & roles, Categories, Sync sources …), Kategorie-Vorschlag mit Diskussion, Login/Registrierung.
4. **Leere Zustände, Skeletons, Fehler-Screens:** nur als Regeln beschrieben, nicht gemockt.
5. **Mobile:** Layouts sind responsiv angelegt, aber nicht auf Handybreite geprüft.
6. **Navbar mit 6 Items:** Auf Tablets wird es eng. Soll Settings ins Account-Menü wandern oder die Navbar ein Overflow-Menü bekommen? Soll die Navbar sticky sein?
7. **Suche:** noch keine globale Suche in der Navbar. Bisher gibt es nur die Suche innerhalb einer Kategorie und in der Library.
8. **Vorschaubild-Format:** 16:10 für alles. Ist das auch für Musik (eher quadratische Cover) und Episoden passend?
9. **Icon-Set:** Inline-Stroke-SVGs im Lucide-Stil. Ein festes Set ist noch nicht gewählt.
10. **Viele Hauptkategorien:** Verhalten des Kategorie-Viewers bei mehr als etwa 8 Einträgen (scrollen, „More“) ist offen.