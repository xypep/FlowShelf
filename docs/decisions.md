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

## D-3: SQLite über `modernc.org/sqlite`, Abfragen mit `sqlc` (2026-12-16)
- **Kontext:** Aufgabe 0.3 verlangt SQLite (WAL, Foreign Keys, Busy-Timeout), Migrationen und typsicheren Zugriff.
- **Entscheidung:**
  - Treiber `modernc.org/sqlite` (reines Go, FTS5 enthalten). Dadurch baut die Binary mit `CGO_ENABLED=0` und bleibt statisch.
  - Abfragen als SQL-Dateien unter `internal/store/queries/`, `sqlc` erzeugt daraus `internal/store` (eingecheckt). Dynamische Abfragen (Filter, Suche) werden von Hand im selben Paket ergänzt.
  - Migrationen: `migrations/NNNN_name.sql`, lückenlos nummeriert, je Datei eine Transaktion, Stand in `schema_migrations`. Eine Datenbank mit neuerem Stand als die Binary wird abgelehnt.
  - Zeitstempel als `INTEGER` (Unix-Sekunden, UTC) – keine Parsing-Fallen, einfache Vergleiche.
  - Schreib-Transaktionen starten mit `BEGIN IMMEDIATE` (`_txlock=immediate`), damit gleichzeitige Schreiber über den Busy-Timeout warten statt mitten in der Transaktion zu scheitern.
- **Alternativen:** `mattn/go-sqlite3` (braucht CGO und Build-Tag für FTS5) – verworfen. ORM – verworfen (versteckt SQL, mehr RAM). Fertige Migrationsbibliothek – verworfen, ~100 Zeilen eigener Code reichen.
- **Folgen:** `modernc.org/sqlite` verlangt Go ≥ 1.26 (`go.mod` entsprechend). Nach Änderungen an SQL-Dateien `make generate` ausführen.
- **Annahme?** nein

## D-4: Frontend-Basis – CSP mit Hash, Theme per Cookie, versionierte Assets (2026-12-16)
- **Kontext:** Aufgabe 0.4 verlangt Security-Header mit CSP „ohne Inline-Skripte außer dem Theme-Snippet“, HTMX lokal und statische Dateien mit Cache-Headern.
- **Entscheidung:**
  - **CSP:** `default-src 'none'`, nur `'self'` für Skripte, Styles, Bilder, Fonts und Verbindungen. Das Theme-Snippet ist über seinen **SHA-256-Hash** erlaubt (statisch, kein Nonce pro Request nötig). Kein `unsafe-inline`, kein `unsafe-eval`. Folge: **keine `style="…"`-Attribute und keine Inline-Event-Handler** in Templates; HTMX läuft mit `includeIndicatorStyles:false` und `allowEval:false`.
  - **Theme:** Die Wahl (`system`/`light`/`dark`) liegt im Cookie `fs_theme`. Der Server rendert `data-theme` für `light`/`dark` direkt (funktioniert ohne JS); das Snippet löst nur `system` über `prefers-color-scheme` auf.
  - **Assets:** in die Binary eingebettet, URL mit Inhalts-Hash (`/static/css/base.css?v=…`) → `Cache-Control: immutable` für ein Jahr; ohne Version `no-cache` + ETag.
  - **Kompression:** gzip und Brotli für Text-Typen (HTML, CSS, JS, JSON, SVG). Downloads werden bewusst nicht komprimiert, damit Range-Requests funktionieren.
  - **Logging:** pro Request eine Zeile mit dem **Routen-Muster** statt des Pfads, damit Tokens aus URLs (Einladungslinks) nie im Log landen.
- **Alternativen:** Nonce pro Request – verworfen (mehr Zustand, kein Vorteil bei einem festen Snippet). Theme in `localStorage` – verworfen (Server kann dann nicht ohne Aufblitzen rendern).
- **Folgen:** Fortschrittsbalken über `<progress>`, Diagramme über SVG-Attribute statt Inline-Styles.
- **Annahme?** nein

## D-5: Bildverarbeitung über die libvips-Kommandozeile, Runtime-Image auf Ubuntu mit minimalem libvips (2026-12-16)
- **Kontext:** Vorgabe ist libvips. Zwei Wege: Go-Bindung über CGO (`govips`) oder Aufruf der libvips-Kommandozeile (`vips thumbnail`) als Unterprozess. Außerdem soll das Runtime-Image schlank sein.
- **Entscheidung:**
  - **Aufruf als Unterprozess.** Die Go-Binary bleibt statisch (`CGO_ENABLED=0`), der Bildspeicher liegt im kurzlebigen Kindprozess und belastet den Leerlauf-RAM des Servers nicht. Ein fehlerhaftes Bild kann den Server nicht mitreißen.
  - **libvips 8.18.3 wird im Dockerfile aus dem Quelltext gebaut** (Prüfsumme gepinnt), nur mit JPEG, PNG, WebP, GIF, AVIF/HEIC. Das Ubuntu-Paket `libvips-tools` zieht ImageMagick, Poppler, OpenSlide u. a. nach: Image 382 MB statt 184 MB und deutlich mehr Angriffsfläche für hochgeladene Dateien.
  - **Basis `ubuntu:24.04`**, Non-Root-Benutzer (UID 10001), Volumes `/data` und `/config`, `HEALTHCHECK` über das eingebaute Kommando `flowshelf healthcheck` (kein curl/wget im Image nötig).
- **Alternativen:** Alpine (`vips-tools` + `vips-heif`) wäre vermutlich noch kleiner. **In dieser Umgebung nicht prüfbar**, weil `dl-cdn.alpinelinux.org` von der Netzwerk-Richtlinie blockiert wird – ein ungeprüftes Dockerfile wollte ich nicht ausliefern. `govips`/CGO – verworfen (CGO-Build, Bildspeicher im Serverprozess).
- **Folgen:** Kein SVG/PDF/TIFF als Vorschaubild-Quelle. Ein späterer Wechsel auf Alpine betrifft nur das Dockerfile.
- **Annahme?** ja (Basis-Image; Alpine bei Gelegenheit prüfen, wenn kleiner gewünscht)

## D-6: Rollen als Stufen, Rechte in einer Tabelle; Platzhalter-Rollen wahlweise Viewer- oder Uploader-Rechte (2026-12-16)
- **Kontext:** Rollen `Admin`, `Moderator`, `Uploader`, `Viewer` plus 2 umbenennbare Platzhalter-Rollen mit „Mitgliedsrechten“. Die Rechteprüfung soll an einer zentralen Stelle liegen.
- **Entscheidung:**
  - Jede Rolle hat eine **Stufe** (`viewer` < `uploader` < `moderator` < `admin`). Das Paket `internal/authz` enthält **eine Tabelle** „Aktion → Mindeststufe (+ Mindeststufe für eigene Objekte)“. Handler rufen nur `authz.Can` / `authz.CanOn`; nirgends sonst wird eine Rolle verglichen.
  - Die zwei Platzhalter-Rollen (`custom1`, `custom2`) sind umbenennbar. Der Admin legt fest, ob sie **Viewer-** (Standard) oder **Uploader-Rechte** haben. Moderator-/Admin-Rechte sind für sie ausgeschlossen. Ihr Hauptzweck ist die Kategorie-Sichtbarkeit `roles:<liste>` (z. B. „Family“ sieht `Medien`).
  - Ein Benutzer hat genau **eine** Rolle. Rollen- und Statusänderungen wirken sofort auf laufende Sessions (Rolle wird pro Request aus der Datenbank gelesen).
  - Rein Persönliches (Kommentar bearbeiten, Sammlung bearbeiten) darf nur der Besitzer – auch kein Admin. Löschen fremder Inhalte: ab Moderator.
- **Alternativen:** Frei konfigurierbare Rechte pro Rolle – verworfen (viel UI, schwer zu testen, im Zwischenstand nicht verlangt). Mehrere Rollen pro Benutzer – verworfen (macht die Sichtbarkeitsregeln unübersichtlich).
- **Folgen:** Neue Aktionen müssen in die Tabelle **und** in die Test-Matrix (ein Test erzwingt das).
- **Annahme?** ja (Bedeutung von „Mitgliedsrechte“)

## D-7: Registrierung – Einladungen, Freigabe und Verwaltung (2026-12-16)
- **Kontext:** `registration` kennt `invite`, `approval`, `invite+approval`, `closed`. Details (Token-Form, Gültigkeit, was im Modus `closed` mit offenen Links passiert) sind nicht festgelegt.
- **Entscheidung:**
  - **Einladungslink** = Zufallstoken (192 Bit) in der URL `/invite/<token>`. In der Datenbank liegt nur der SHA-256-Hash. Der Link wird **einmal** direkt nach dem Anlegen angezeigt (Antwort mit `Cache-Control: no-store`), danach nie wieder.
  - Gültigkeit 1–90 Tage (Standard 7), **Einmal-Nutzung** wird in derselben Transaktion wie das Anlegen des Kontos verbraucht (kein doppeltes Einlösen bei gleichzeitigen Anfragen). Eine fehlgeschlagene Eingabe verbraucht den Link nicht.
  - Eine Einladung legt die **Rolle** fest; `Admin` kann nicht per Link vergeben werden (nur direkt in der Verwaltung).
  - `approval` / `invite+approval`: Konto entsteht als `pending`, Anmeldung erst nach Freigabe. **Ablehnen** löscht die Anfrage. Ohne Einladung entsteht immer ein `Viewer`.
  - `closed`: keine Selbstregistrierung, **auch nicht** mit einem noch offenen Einladungslink. Der Admin legt Konten direkt an (sofort aktiv) – das geht in jedem Modus.
  - Verwaltung unter `/settings/users` (nur Admin): Freigeben/Ablehnen, Sperren/Entsperren (beendet alle Sitzungen), Rolle ändern, Konto anlegen, Platzhalter-Rollen umbenennen, Einladungen anlegen/widerrufen. Der letzte aktive Admin kann sich nicht aussperren.
  - Geschlossene Einladungen (benutzt, widerrufen, abgelaufen) werden nach 30 Tagen vom stündlichen Hintergrundjob gelöscht.
- **Alternativen:** Mehrfach nutzbare Links – verworfen (ROADMAP verlangt Einmal-Nutzung). E-Mail-Bestätigung – verworfen (kein Mailversand im Kern).
- **Folgen:** Ein verlorener Link kann nicht erneut angezeigt werden – widerrufen und neu anlegen.
- **Annahme?** ja (Verhalten von `closed` gegenüber offenen Links, Fristen)

## D-8: Zugangsmodus – was `private` und `public` genau bedeuten (2026-12-16)
- **Kontext:** `access_mode` steht nur in der Config. „Alles nur für Angemeldete“ lässt offen, was mit Login-Seite, Einladungslinks und nicht vorhandenen Adressen passiert.
- **Entscheidung:**
  - Die Regel steht in `authz.CanBrowse(subject, mode)`; die Middleware `accessGate` setzt sie für **jede** Anfrage durch (nach Setup-Prüfung, vor dem Routing).
  - `private`: Ohne Anmeldung sind nur `/login`, `/logout`, `/register`, `/invite/<token>`, `/setup`, `/healthz` und `/static/` erreichbar. **Jede** andere Adresse – auch eine, die es nicht gibt – führt zur Anmeldung (GET: Weiterleitung mit `next`, sonst 401; HTMX: `HX-Redirect`). So verrät die Instanz nicht, welche Seiten existieren. Zusätzlich `X-Robots-Tag: noindex, nofollow`.
  - `public`: Besucher dürfen stöbern. Was sie sehen, entscheidet die Sichtbarkeit des einzelnen Eintrags bzw. der Kategorie (ab Aufgabe 2.1/2.4); alles Schreibende und alle Mitglieder-/Admin-Bereiche behalten ihre eigene Rechteprüfung.
- **Alternativen:** Gate pro Routen-Gruppe – verworfen (eine vergessene Gruppe wäre im privaten Modus offen; die Liste der offenen Pfade ist kurz und testbar).
- **Folgen:** Neue Seiten sind im privaten Modus automatisch geschützt. Soll etwas ohne Konto erreichbar sein, muss es bewusst in `openPaths` aufgenommen werden.
- **Annahme?** ja (Verhalten bei unbekannten Adressen, `noindex`)

## D-9: Spam-Schutz – Limits, Schlüssel und Honeypot (2026-12-16)
- **Kontext:** Rate Limiting für Login, Registrierung, Kommentare und Uploads sowie ein Honeypot-Feld sind verlangt; Zahlen und Schlüssel nicht. Kein Redis o. ä. erlaubt.
- **Entscheidung:**
  - Eigenes Paket `internal/ratelimit`: Token-Bucket im Speicher, exakte Zeitrechnung, höchstens 10 000 Schlüssel je Limiter (≈ 1 MB), stündliches Aufräumen. Ein Neustart vergisst die Zähler – bei einer einzelnen Instanz vertretbar.
  - Grenzen (an einer Stelle in `internal/web/limits.go`):

    | Aktion | Schlüssel | Limit |
    |---|---|---|
    | Login | Adresse | 20 pro 10 min |
    | Login | Adresse + Benutzername | 5 pro 5 min, bei Erfolg zurückgesetzt |
    | Registrierung (`POST /register`) | Adresse | 10 pro Stunde |
    | Kommentare | Mitglied | 10 pro Minute |
    | Uploads (gestartete) | Mitglied | 60 pro Minute |

  - **Kein** Limit allein pro Benutzername: sonst könnte jeder ein Mitglied durch Falscheingaben aussperren.
  - Adresse = Gegenstelle der Verbindung; nur mit `trust_proxy = true` der **letzte** Eintrag von `X-Forwarded-For` (den hat der eigene Proxy angehängt). IPv6 wird auf das `/64`-Netz gekürzt.
  - Überschreitung: `429` mit `Retry-After`; das Login-Formular nennt die Wartezeit.
  - **Honeypot:** verstecktes Feld `website` im Registrierungsformular. Ist es ausgefüllt, wird kein Konto angelegt, die Einladung nicht verbraucht und eine neutrale Fehlermeldung gezeigt (kein vorgetäuschter Erfolg – ein Mensch mit übereifrigem Autofill soll merken, dass es nicht geklappt hat).
- **Alternativen:** Limits in der Config – verworfen (noch kein Bedarf, mehr Fehlerquellen). Captcha – verworfen (externe Dienste / JS nicht erlaubt).
- **Folgen:** Die Limiter für Kommentare und Uploads werden an ihre Routen gehängt, sobald diese entstehen (3.2 bzw. 5.1) – jeweils mit eigenem Test.
- **Annahme?** ja (alle Zahlen)

## D-10: Kategorie-Baum – Pfade, Reihenfolge, Sichtbarkeit (2026-12-16)
- **Kontext:** Baum beliebiger Tiefe mit Slug-Pfaden (`/c/games/minecraft/schematics`), Sortierung, nur Admins verwalten, Sichtbarkeit `inherit` / `members` / `roles:<liste>` mit Vererbung (ROADMAP-Annahme).
- **Entscheidung:**
  - Jede Kategorie speichert ihren **vollen Pfad** (eindeutig) und ihre Tiefe. Eine Adresse wird mit einem Index-Zugriff aufgelöst; beim Verschieben oder Umbenennen des Slugs werden die Pfade des ganzen Teilbaums in einer Transaktion umgeschrieben. Alte Adressen gelten danach nicht mehr (keine Weiterleitungen).
  - **Slug** = Kleinbuchstaben, Ziffern, einfache Bindestriche, höchstens 64 Zeichen. Leer gelassen wird er aus dem Namen gebildet (`Bücher für Kinder` → `buecher-fuer-kinder`). Unter demselben Elternteil eindeutig.
  - **Reihenfolge:** feste Position unter den Geschwistern; neue und verschobene Kategorien kommen ans Ende, „Move up/down“ tauscht mit dem Nachbarn.
  - **Löschen** nur, wenn die Kategorie leer ist: keine Unterkategorien, nichts darin abgelegt (Fremdschlüssel `ON DELETE RESTRICT`). Inhalte werden nie als Nebenwirkung gelöscht.
  - **Sichtbarkeit:** `inherit` = keine eigene Regel; `members` = nur Angemeldete; `roles` = nur die angekreuzten Rollen. Die wirksame Regel ist die Kombination aller Regeln von der Wurzel bis zur Kategorie – **die strengere gewinnt** (Rollenlisten werden geschnitten). Eine Unterkategorie kann nie offener sein als ihr Elternteil.
  - **Admins sehen immer alles** (sonst könnten sie es nicht verwalten). **Moderatoren nicht automatisch**: Eine Kategorie „nur Family“ bleibt auch für Moderatoren unsichtbar, solange ihre Rolle nicht angekreuzt ist.
  - Eine Kategorie, die jemand nicht sehen darf, verhält sich exakt wie eine nicht vorhandene (404, identische Seite) und taucht in keiner Liste auf.
  - Die Regel liegt als `authz.Audience` / `authz.CanSee` im zentralen Rechte-Paket; der Baum (wenige hundert Zeilen) wird pro Anfrage aus der Datenbank geladen.
- **Alternativen:** Nested Sets / Closure-Table – verworfen (für diese Größe unnötig; Pfadspalte reicht und ist lesbar). Baum im Speicher cachen – verschoben bis Messungen (8.3) es nahelegen.
- **Folgen:** Einträge (2.4) und Suche (2.5) filtern über `Tree.VisibleIDs`.
- **Annahme?** ja (Moderatoren ohne Sonderzugriff, keine Weiterleitung alter Adressen)

## D-11: Aufbau der Verwaltungsseiten (2026-12-16)
- **Kontext:** Der Design-Guide führt die Admin-Bereiche als „nicht gestaltet“. Der Nutzer fand die ersten Fassungen von „Users & roles“ und „Categories“ nicht gut und hat den Skill `design-pass` als Maßstab geliefert.
- **Entscheidung:**
  - Alle Seiten unter `/settings/…` nutzen einen gemeinsamen Rahmen nach dem Settings-Mockup: Überschrift, **Abschnittsliste links**, Panels rechts (unter 880 px liegt die Liste als Zeile darüber). Die Überschrift nennt die jeweilige Seite („Users & roles“, „Edit Minecraft“), nicht pauschal „Settings“ – jede Seite behält so eine eindeutige `<h1>`.
  - Die Navbar zeigt Angemeldeten die Punkte als Pillen (aktueller Bereich gefüllt, `aria-current="true"`); die Abschnittsliste markiert die Seite mit `aria-current="page"`.
  - **Listen zuerst, Formulare dahinter:** Tabellen liegen randlos im Panel, seltene Formulare („Create account“) sind eingeklappt (`<details>`, ohne JS) und öffnen sich bei Fehlern von selbst.
  - **Aktionen nach Gewicht:** eine gefüllte Schaltfläche je Zusammenhang; ablehnende oder sperrende Aktionen sind Text in Warnfarbe, stehen vor der bestätigenden und mit Abstand zu ihr. Wiederholte Zeilen-Schaltflächen nennen im `aria-label` das Konto bzw. die Kategorie.
  - Das **eigene Konto** bietet in der Liste weder Rollenwechsel noch Sperren an (Schutz vor Aussperren aus Versehen; die Server-Regel „letzter Admin“ bleibt zusätzlich bestehen).
  - Der Kontostatus erscheint nur, wenn er vom Normalfall abweicht („disabled“); der Registrierungsmodus wird als Satz erklärt statt als Konfigurationswert gezeigt.
  - Reihenfolge im Kategorie-Baum über Icon-Buttons (Pfeil hoch/runter, 44 px, mit Label) – erste funktionale Icons, inline als Stroke-SVG im Lucide-Stil wie im Guide vorgesehen.
- **Alternativen:** Reiter oben (bisher) – verworfen, weicht vom Mockup ab und skaliert nicht auf die acht geplanten Abschnitte. Eigene Detailseite je Konto – verschoben, bis es mehr pro Konto zu verwalten gibt (Speicherlimit in 3.3).
- **Folgen:** Weitere Einstellungsseiten (4.8) hängen sich in `SettingsLayout` und die Abschnittsliste ein. Wo der Skill dem Design-Guide widerspricht, gilt der Guide.
- **Annahme?** ja (Überschrift je Seite statt „Settings“; keine Selbstbedienung fürs eigene Konto in der Liste)

## D-12: Felder pro Kategorie – Typen, Vererbung, Werte, Filter (2026-12-16)
- **Kontext:** Admins definieren je Kategorie feste Felder zum Filtern (Text, Zahl, Auswahl, Mehrfachauswahl, Ja/Nein, Maße B×H×T), Pflicht/optional, mit Reihenfolge und Vererbung an Unterkategorien.
- **Entscheidung:**
  - Ein Feld gehört zu **einer** Kategorie und gilt dort und in allen Unterkategorien. Wirksame Felder = Felder der Vorfahren von oben nach unten, dann die eigenen, jeweils in eingestellter Reihenfolge.
  - Ein Feldname darf entlang eines Astes (darüber, auf gleicher Ebene, darunter) **nur einmal** vorkommen – eine Kategorie zeigt nie zwei gleichnamige Felder. Geschwister-Äste sind unabhängig. Würde ein Verschieben einer Kategorie einen Namen doppeln, wird es mit Hinweis abgelehnt.
  - Der **Typ ist nach dem Anlegen fest** (gespeicherte Werte verlören sonst ihre Bedeutung). Änderbar: Name, Pflicht, Einheit, Optionen.
  - **Optionen** haben eigene IDs; Werte zeigen auf die Option. Umbenennen erhält alle Werte, Entfernen löscht genau die Werte dieser Option. Feld löschen entfernt seine Werte, nie die Einträge.
  - **Werte:** Text höchstens 200 Zeichen, einzeilig. Zahlen als Dezimalzahl mit Punkt oder Komma, keine Exponenten. Maße: Breite und Höhe nötig, Tiefe freiwillig, alles > 0. Ja/Nein kennt drei Zustände (ja, nein, nicht beantwortet). **Pflichtfelder** blockieren nur das Veröffentlichen, nicht das Speichern eines Entwurfs; fehlerhafte Eingaben werden immer abgelehnt.
  - **Filter** kommen als URL-Parameter (`f<ID>`, `f<ID>_min/_max`, bei Maßen `f<ID>_w_max` usw.) und werden zu `EXISTS`-Bedingungen mit Platzhaltern. Text = „enthält“, Auswahl = eine der gewählten, Mehrfachauswahl = alle gewählten, Zahl/Maße = Bereich. Unbekannte oder kaputte Parameter werden ignoriert statt gemeldet (URLs werden von Hand bearbeitet). Filterbar sind nur die wirksamen Felder der gerade angezeigten Kategorie.
  - Die Tabelle **`entries`** wird schon mit dieser Aufgabe angelegt (Kernspalten laut 2.4), weil Feldwerte und Filterabfragen einen Eintrag brauchen. Seiten und Regeln für Einträge folgen in 2.4.
  - Grenzen: 50 Felder je Kategorie, 100 Optionen je Feld, Namen 40, Optionen 60, Einheit 16 Zeichen.
- **Alternativen:** Optionen als JSON im Feld – verworfen (Umbenennen würde Werte verwaisen lassen). Werte als JSON am Eintrag – verworfen (nicht indexierbar filterbar). Felder in Unterkategorien überschreibbar – verworfen (unklar, welches Feld beim Filtern gilt).
- **Folgen:** „Text enthält“ unterscheidet Groß/Klein nur bei ASCII nicht (SQLite-`LIKE`); Umlaute müssen in der Schreibweise passen. Die Filter-Bedienung für Besucher entsteht mit den Eintragslisten (2.4/4.3) auf Basis von `fields.ParseFilter`/`Filter.Where`.
- **Annahme?** ja (Namensregel entlang des Astes, fester Typ, Tiefe freiwillig, alle Grenzen)

## D-13: Tags – Normalisierung, Vorschläge, zentrale Listenregel (2026-12-16)
- **Kontext:** Einträge bekommen freie Tags, „normalisiert (klein, getrimmt)“, mit Autovervollständigung. Offen waren erlaubte Zeichen, Grenzen, die Technik der Vervollständigung ohne zusätzliches JS und die Frage, wessen Tags vorgeschlagen werden.
- **Entscheidung:**
  - **Normalisierung:** Kleinschreibung, Leerraum außen weg und innen auf ein Leerzeichen zusammengezogen, ein führendes `#` entfällt. Erlaubt sind Buchstaben, Ziffern, Leerzeichen und `- _ . + #`. Höchstens 40 Zeichen je Tag, 20 Tags je Eintrag; Doppelte fallen still zusammen, die eingegebene Reihenfolge bleibt erhalten.
  - **Eingabe:** ein Textfeld, Tags durch Komma (oder Zeilenumbruch) getrennt. Funktioniert vollständig ohne JS.
  - **Autovervollständigung:** natives `<datalist>`, dessen Optionen HTMX von `GET /tags/suggest` nachlädt (200 ms Verzögerung, laufende Anfrage wird ersetzt). Vervollständigt wird nur das **letzte** Tag; jede Option enthält die ganze bisherige Eingabe, damit die Auswahl im Browser nichts überschreibt. Schon eingegebene Tags werden nicht erneut angeboten. Kein eigenes Skript – der Guide erlaubt hier keines.
  - **Wessen Tags:** Vorschläge stammen nur aus Einträgen, die die Person **auflisten** dürfte (häufigste zuerst, höchstens 8). Ein Tag, das nur an fremden privaten Einträgen, Entwürfen oder in einer nicht sichtbaren Kategorie hängt, taucht nicht auf – Tag-Namen können sonst Inhalte verraten. Der Endpoint verlangt das Recht `CreateEntry`.
  - **Listenregel an einer Stelle:** `authz.EntryScope` / `ListedSQL` beschreibt, welche Einträge in Listen, Suche und Vorschlägen erscheinen: veröffentlicht + öffentlich, die eigenen, für Moderation/Admin alle – immer begrenzt auf sichtbare Kategorien. „Unlisted“-Einträge anderer erscheinen nie in Listen (nur per Direktlink). Eintragslisten (2.4) und Suche (2.5) nutzen dieselbe Funktion.
  - **Aufräumen:** Tags ohne Eintrag löscht die stündliche Hausarbeit; beim Speichern bleibt ein gerade entferntes Tag kurz bestehen (kein Schaden, es wird nicht vorgeschlagen).
- **Alternativen:** Eigenes Chip-Eingabefeld mit JS – verworfen (JS hier nicht vorgesehen, `<datalist>` genügt). Alle vorhandenen Tags vorschlagen – verworfen (verrät Namen aus privaten Einträgen). Tags als Textspalte am Eintrag – verworfen (kein sauberes Filtern/Zählen).
- **Folgen:** `<datalist>` wird je nach Browser unterschiedlich dargestellt; ohne JS bleibt das Feld ein normales Textfeld. Tag-Filter und Tag-Seiten entstehen mit Eintragslisten und Suche.
- **Annahme?** ja (Zeichensatz, Grenzen, Trennzeichen, Vorschläge nur aus auflistbaren Einträgen)

## D-14: Einträge – Status, Sichtbarkeit, Markdown, Videos, Formular (2026-12-16)
- **Kontext:** Ein Eintrag hat Titel, Markdown-Beschreibung, Kategorie, Feldwerte, Tags, Quellenangaben (Originalautor, Quelle, Lizenz), bis zu 5 YouTube-Links, Sichtbarkeit und Status. Offen waren das Zusammenspiel von Status, Sichtbarkeit und Kategorie, die Antwort bei fehlendem Recht, der Umgang mit Markdown-Inhalten und wie Videos ohne Player und ohne externe Requests erscheinen.
- **Entscheidung:**
  - **Status und Sichtbarkeit sind getrennt:** Status `draft`/`published`, Sichtbarkeit `private`/`unlisted`/`public`. Neu = privat + Entwurf. Einen Entwurf sehen nur Besitzer, Moderation und Admin – egal, welche Sichtbarkeit schon gewählt ist. Veröffentlicht + `public` = in Listen; veröffentlicht + `unlisted` = nur per Direktlink; `private` = nur Besitzer und Moderation/Admin.
  - **Die Kategorie gewinnt:** Ein Eintrag ist nie sichtbarer als seine Kategorie. Wer die Kategorie nicht sehen darf, sieht den Eintrag nicht – auch nicht als Besitzer oder Moderator (Admin sieht alles). Wird eine Kategorie geschlossen, verschwinden ihre Einträge für alle anderen sofort.
  - **Eine Stelle für die Regel:** `authz.CanViewEntry` (Einzelansicht), `authz.EntryScope`/`ListedSQL` (Listen), `authz.CanFileIn` (in welche Kategorie darf abgelegt werden), `authz.CanOn` (Ändern/Löschen: Besitzer oder Moderation/Admin). Die Dienste nehmen ein `authz.Subject` und prüfen selbst; Handler prüfen nichts doppelt.
  - **404 statt 403 beim Lesen:** Ein nicht sichtbarer Eintrag antwortet wie ein nicht vorhandener (verrät keine Existenz). Wer ihn sehen, aber nicht ändern darf, bekommt beim Bearbeiten/Löschen 403.
  - **Pflichtangaben blockieren nur das Veröffentlichen.** Ein Entwurf braucht Kategorie und Titel; Pflichtfelder der Kategorie werden erst beim Veröffentlichen verlangt. Fehlerhafte Eingaben (zu lang, ungültiger Link, kaputtes Tag) werden immer abgelehnt; das Formular behält alle Eingaben.
  - **Grenzen:** Titel 120, Beschreibung 20 000, Originalautor 100, Quelle 500 (nur `http`/`https`), Lizenz 80 Zeichen; 5 Videos.
  - **Markdown:** `goldmark` (MIT) rendert, `bluemonday` (BSD-3) lässt danach nur eine feste Liste von Elementen durch. Getipptes HTML wird als Text gezeigt, nicht ausgeführt. Bilder aus Markdown werden zu Links (kein Nachladen fremder Inhalte; Bilder kommen als Dateien, Phase 3). Überschriften rücken zwei Ebenen tiefer (`#` → `h3`), damit die Seitengliederung stimmt. Links bekommen `rel="nofollow noopener noreferrer"`. Tabellen, Durchgestrichen, automatische Links und harte Zeilenumbrüche sind an. Für Listen und Suche gibt es reinen Text (`markdown.Text`, `markdown.Excerpt` – nur Absätze/Zitate).
  - **YouTube:** Gespeichert wird nur die Video-ID. Die Seite zeigt ein Vorschaubild mit Link zu YouTube, nie einen Player oder ein `iframe`. Das Vorschaubild holt der **Server** einmalig im Hintergrund von `i.ytimg.com` (nur JPEG, höchstens 2 MB, keine Weiterleitungen), legt es unter `data/cache/youtube/` ab und liefert es selbst aus – der Browser fragt nie bei Google an. Abschaltbar über `youtube_thumbnails = false` (`FLOWSHELF_YOUTUBE_THUMBNAILS`); dann und bei Fehlern erscheint eine neutrale Fläche. Die Hausarbeit holt fehlende Bilder nach und löscht nicht mehr gebrauchte.
  - **Formular:** Ein Formular für Anlegen und Bearbeiten, zwei Knöpfe („Save draft“ / „Publish entry“). Die Felder der Kategorie lädt HTMX nach der Auswahl nach; ohne JS gibt es dafür einen Knopf „Load fields“. Gegen Doppel-Absenden sperrt HTMX die Knöpfe während der Anfrage (`hx-disabled-elt`); der Server antwortet HTMX mit `HX-Redirect`. Löschen verlangt ein angehaktes Bestätigungsfeld auf der Bearbeiten-Seite (kein JS-Dialog), getrennt von den Speichern-Knöpfen.
  - **Anonymer Download je Eintrag** wird nur auf öffentlichen Instanzen angeboten und gespeichert; durchgesetzt wird er mit den Downloads (3.5).
  - **Listen:** Kategorie-Seite und eine einfache „Library“ (eigene Einträge) zeigen Zeilen mit Titel, Auszug, Abzeichen (Draft/Private/Unlisted), 24 je Seite, neueste Änderung zuerst. Karten mit Bild folgen, sobald es Bilder gibt (3.4/4.3); die vollständige Bibliothek kommt in 4.6.
- **Alternativen:** Sichtbarkeit und Status in einem Feld – verworfen (ein Entwurf soll seine spätere Sichtbarkeit schon tragen können). Besitzer sieht eigenen Eintrag auch in geschlossener Kategorie – verworfen (Kategorie-Sichtbarkeit wäre dann umgehbar und schwer erklärbar). YouTube-Bild direkt von Google einbinden – verworfen (externer Request beim Seitenaufruf). Rohes HTML in Markdown erlauben und nur filtern – verworfen (größere Angriffsfläche ohne Nutzen). Eigener Markdown-Parser – verworfen (Fehleranfällig; beide Bibliotheken sind gepflegt und klar lizenziert).
- **Folgen:** Neue Abhängigkeiten `github.com/yuin/goldmark` und `github.com/microcosm-cc/bluemonday` (plus deren `douceur`/`gorilla/css`). Der Server macht mit eingeschalteten Vorschaubildern ausgehende Anfragen an `i.ytimg.com`; ohne Internet bleibt die neutrale Fläche. Suche (2.5) indexiert `markdown.Text`. Die Filter-Bedienung für Besucher folgt in 4.3.
- **Annahme?** ja (Kategorie gewinnt auch gegenüber Besitzer/Moderation, 404 beim Lesen, alle Grenzen, Bilder als Links, Überschriften-Versatz, Vorschaubilder serverseitig mit Schalter, Bestätigung per Checkbox)

## D-15: Suche – FTS5-Index, Abfrage, Sichtbarkeit (2026-12-16)
- **Kontext:** Globale Suche unter `/search` mit SQLite FTS5 über Titel, Beschreibung, Tags und Autor; sie muss die Sichtbarkeit respektieren. Offen waren: wer den Index pflegt, was „Autor“ meint, wie getippter Text sicher zur FTS-Abfrage wird und wie die Sichtbarkeitsregel garantiert dieselbe wie in Listen bleibt.
- **Entscheidung:**
  - **Index:** FTS5-Tabelle `entry_search` (Spalten Titel, Beschreibung, Tags, Autor; `rowid` = Eintrags-ID), Tokenizer `unicode61` mit `remove_diacritics 2` („bucher“ findet „Bücher“), Präfix-Index für Wortanfänge.
  - **Pflege durch die Anwendung, in derselben Transaktion** wie das Speichern des Eintrags: Die Beschreibung wird als reiner Text indexiert (`markdown.Text`, keine Markdown-Zeichen, keine Link-Ziele), Tags und Namen kommen aus anderen Tabellen – das kann ein SQL-Trigger nicht. Ein Trigger gibt es nur fürs **Löschen**, damit ein gelöschter Eintrag nie auffindbar bleibt, egal auf welchem Weg er verschwindet.
  - **„Autor“** = Benutzername des Besitzers **und** der eingetragene Originalautor.
  - **Selbstheilung:** Die Hausarbeit (beim Start und stündlich) prüft, ob es genau ein Dokument je Eintrag gibt, und baut den Index sonst neu auf (z. B. nach dem Einspielen einer älteren Sicherung).
  - **Abfrage:** Jedes getippte Wort wird als Zeichenkette in Anführungszeichen übergeben und gilt als Wortanfang (`"farm"*`); alle Wörter müssen vorkommen. Dadurch wird nichts Getipptes als FTS5-Syntax gelesen (`OR`, `NEAR`, `spalte:`, `*`, Klammern sind einfach Wörter). Höchstens 100 Zeichen und 8 Wörter; Eingaben ohne Buchstaben/Ziffern finden nichts.
  - **Sichtbarkeit:** Die Suche ist kein eigener Weg zu den Daten, sondern eine Option der Eintragsliste (`entries.ListOptions.Query`). Sie verknüpft den Index mit derselben Bedingung `authz.EntryScope`/`ListedSQL`, die auch Kategorie-Seiten und die Library benutzen. Was nicht gelistet werden darf (privat, Entwurf, „unlisted“ anderer, nicht sichtbare Kategorie), wird nicht gefunden – auch nicht gezählt. „Nichts gefunden“ sieht für versteckte und nicht vorhandene Einträge gleich aus.
  - **Reihenfolge:** nach Relevanz (`bm25`; Treffer im Titel zählen am meisten, dann Tags, Autor, Beschreibung), bei Gleichstand die neueste Änderung zuerst.
  - **Seite:** Ein Suchfeld, Ergebnisse als Zeilen mit Textausschnitt um den Treffer (Treffer mit `<mark>` hervorgehoben), Kategorie-Pfad und Seitenwechsel. Funktioniert als normales GET-Formular; mit HTMX folgen die Ergebnisse dem Tippen (300 ms Verzögerung, nur der Ergebnisbereich wird ersetzt, Adresse wird mitgeführt). Such-Icon in der Navbar für alle, die suchen dürfen (Angemeldete; Besucher nur auf öffentlichen Instanzen). Ergebnisseiten tragen `X-Robots-Tag: noindex`.
- **Alternativen:** Index komplett über SQL-Trigger – verworfen (Markdown → Text und Tags aus Nachbartabellen gehen dort nicht sauber). „External content“-Tabelle ohne eigene Textkopie – verworfen (Ausschnitte brauchen den reinen Text, der sonst nirgends gespeichert ist). FTS5-Syntax für Nutzer freigeben – verworfen (Fehlermeldungen bei Tippfehlern, Spaltenfilter als Angriffsfläche). Sichtbarkeit nach der Suche in Go filtern – verworfen (falsche Trefferzahlen, zweite Stelle für dieselbe Regel).
- **Folgen:** Der reine Text der Beschreibung liegt zusätzlich im Index (Platz ≈ Textgröße). Namensänderungen von Konten gibt es bisher nicht; kommt das später (4.8), muss dabei neu indexiert werden (`RebuildSearchIndex` oder gezielt). Suche innerhalb einer Kategorie und in der Library (4.3/4.6) nutzt dieselbe Option zusammen mit `Category`/`OwnerID`. Dateinamen werden mit Phase 3 nicht automatisch durchsucht.
- **Annahme?** ja (Autor = Besitzer + Originalautor, Wortanfang-Suche mit UND, Grenzen, Gewichte, Selbstheilung in der Hausarbeit)

## D-16: Dateispeicher – Inhalte nach SHA-256, Referenzzähler, Aufräumen (2026-12-16)
- **Kontext:** Dateien werden „über Hash (Deduplizierung)“ gespeichert, mit Referenzzählung und Aufräumen verwaister Dateien. Offen waren Verzeichnisaufbau, wo der Zähler lebt, wann gelöscht wird und ob Inhalte komprimiert abgelegt werden.
- **Entscheidung:**
  - **Ablage:** `DATA_DIR/blobs/<erste 2 Hex-Zeichen>/<SHA-256>`; Eingehendes entsteht in `DATA_DIR/tmp/` (gleiches Dateisystem → Verschieben ist ein `rename`, kein Kopieren). Inhalte werden beim Schreiben gehasht und gestreamt (fester Puffer, nie die ganze Datei im RAM), vor dem Verschieben mit `fsync` gesichert.
  - **Deduplizierung:** Gleicher Inhalt = gleicher Pfad. Existiert er schon, wird die neue Kopie verworfen. Die Tabelle `blobs` (Hash, Größe, Zähler `refs`, `unreferenced_since`) kennt jeden gespeicherten Inhalt.
  - **Referenzzähler in der Datenbank:** `storage.Ref`/`storage.Unref` laufen mit den Queries **derselben Transaktion**, die die verweisende Zeile schreibt bzw. löscht – Zähler und Verweis können nicht auseinanderlaufen. Der Zähler kann nicht unter 0 fallen (`CHECK`).
  - **Aufräumen mit Schonfrist (24 h):** Inhalte ohne Verweis werden erst 24 h nach dem letzten Verweis gelöscht – das deckt die Zeit zwischen „hochgeladen“ und „an Eintrag gehängt“ und lässt einen Tag, ein Versehen zu bemerken. Wird derselbe Inhalt in dieser Zeit erneut geliefert, beginnt die Frist neu. Reihenfolge beim Löschen: erst die Zeile, dann die Datei (ein Absturz dazwischen hinterlässt höchstens eine Datei ohne Zeile, nie eine Zeile ohne Datei).
  - **Verwaiste Dateien:** Dateien unter `blobs/`, die die Datenbank nicht kennt (Absturz, Fremdes), und liegen gebliebene Dateien in `tmp/` werden nach derselben Frist entfernt (Alter = letzte Änderung der Datei). Die stündliche Hausarbeit ruft das Aufräumen auf.
  - **Ein Prozess, eine Sperre:** „Datei an Ort + Zeile geschrieben“ und „Zeile gelöscht + Datei entfernt“ schließen sich über eine Sperre im Prozess aus (FlowShelf läuft als ein Container).
  - **Keine Kompression der abgelegten Inhalte.** Archive, Medien und Bilder sind bereits komprimiert; unkomprimierte Ablage erlaubt fortsetzbare Downloads mit HTTP Range direkt aus der Datei (3.5) und einfache Sicherungen.
- **Alternativen:** Zähler aus den verweisenden Tabellen berechnen – verworfen (jede neue verweisende Tabelle müsste das Aufräumen kennen). Sofort löschen, wenn der Zähler 0 erreicht – verworfen (Wettlauf mit gerade laufenden Uploads desselben Inhalts, kein Schutz vor Versehen). Inhalte mit zstd/Brotli ablegen – verworfen (kaum Gewinn bei typischen Dateien, Range-Downloads würden aufwendig). Zwei Verzeichnisebenen – verworfen (256 Ordner reichen für die erwarteten Mengen).
- **Folgen:** Gelöschte Dateien geben ihren Platz bis zu 24 h später frei (plus bis zu 1 h bis zum nächsten Lauf). Tabellen, die auf Inhalte zeigen (Dateien von Einträgen ab 3.2/3.6, Bilder ab 3.4), müssen `Ref`/`Unref` in ihrer Transaktion aufrufen; wo Zeilen per Kaskade verschwinden können, übernimmt das ein Trigger an der jeweiligen Tabelle. Eine Prüfung „Zeile vorhanden, Datei fehlt“ gehört zu Sicherung/Wiederherstellung (8.1); erneutes Hochladen desselben Inhalts repariert eine fehlende Datei.
- **Annahme?** ja (Schonfrist 24 h, keine Kompression, Verzeichnisaufbau, Zähler als Spalte)

## D-17: Fortsetzbare Uploads – tus 1.0.0 selbst umgesetzt, Dateien hängen über das Eintragsformular am Eintrag (2026-12-16)
- **Kontext:** Verlangt sind Chunked Uploads („z. B. tus-Protokoll“), die auf die Platte streamen, sich nach einem Abbruch fortsetzen lassen und Fortschritt zeigen. Offen waren: Bibliothek oder eigene Umsetzung, wie der Hash ohne zweiten Lesedurchgang entsteht, wie eine hochgeladene Datei zu einem Eintrag kommt und welche Grenzen gelten.
- **Entscheidung:**
  - **Protokoll:** tus 1.0.0 mit den Erweiterungen `creation`, `termination`, `expiration` – ohne neue Abhängigkeit (rund 200 Zeilen HTTP in `internal/web/uploads.go`, Logik in `internal/uploads/`). `OPTIONS/POST /uploads`, `HEAD/PATCH/DELETE /uploads/{id}`. Jeder beliebige tus-Client kann damit hochladen.
  - **Streaming + Hash in einem Durchgang:** Daten laufen mit festem Puffer in eine Teil-Datei unter `DATA_DIR/tmp`; der SHA-256 wird mitgeführt. Sein Zwischenstand wird zusammen mit dem Offset gespeichert (alle 32 MB und am Ende jeder Anfrage, **nach** `fsync` der Datei). Nach einem Abbruch oder Neustart geht es beim gespeicherten Offset weiter; was die Datei darüber hinaus enthält, wird abgeschnitten. Die fertige Datei wird ohne erneutes Lesen in den Dateispeicher übernommen (`storage.Adopt`).
  - **Abbruch:** Bricht die Verbindung mitten in einer Anfrage ab, bleibt das bis dahin Empfangene erhalten. Der Client fragt mit `HEAD` nach dem Stand und setzt fort. Weicht der Offset ab, antwortet der Server mit 409.
  - **Rechte:** Hochladen darf, wer Einträge anlegen darf (`authz.CreateEntry`); auf einen Upload zugreifen darf nur, wer ihn begonnen hat (`authz.UseUpload`). CSRF-Token wie bei allen schreibenden Anfragen (Header `X-CSRF-Token`). Das allgemeine 1-MB-Limit für Formulare gilt für Upload-Daten nicht – dort begrenzt die angekündigte Dateigröße.
  - **Grenzen:** Größe je Datei = `upload_max_bytes` (wird beim Anlegen geprüft; mehr Daten als angekündigt werden abgelehnt), höchstens 100 offene Uploads je Konto, Start neuer Uploads ratenbegrenzt, 100 Dateien je Eintrag. Uploads ohne Aktivität verfallen nach 24 h (`Upload-Expires`), die stündliche Hausarbeit räumt sie ab.
  - **Vom Upload zum Eintrag:** Ein fertiger Upload ist „bereitgestellt“ und hält seinen Inhalt per Verweis. Das Eintragsformular schickt die IDs als versteckte Felder `upload` mit; beim Speichern werden sie in derselben Transaktion zu Dateien des Eintrags (`entry_files`) und der Upload verschwindet. Vorhandene Dateien werden über Checkboxen `remove_file` entfernt. Trigger an `uploads` und `entry_files` führen die Referenzzähler (auch wenn ein Eintrag oder Konto per Kaskade gelöscht wird).
  - **Dateinamen:** nur der letzte Pfadteil, Steuerzeichen entfernt, höchstens 200 Zeichen; leer → `file`. Gleicher Name im selben Eintrag wird nummeriert (`name (2).zip`, ohne Beachtung der Groß-/Kleinschreibung). Der Inhaltstyp wird serverseitig aus den ersten Bytes bestimmt, nicht vom Client übernommen.
  - **Browser:** `web/static/js/upload.js` (Dropzone – laut Design-Guide erlaubtes JS): Stücke von 8 MiB, Fortschritt je Datei, eine Datei nach der anderen, bei Fehlern erneuter Versuch mit wachsender Pause (höchstens 8 in Folge), Fortsetzen auch nach Verlassen der Seite (gleiche Datei erneut wählen; die Upload-Adresse liegt im `localStorage`). Die Speichern-Buttons warten, bis alle Uploads fertig sind; beim Verlassen mit laufendem Upload fragt der Browser nach. Wird das Formular abgelehnt, bleiben fertige Uploads erhalten.
- **Alternativen:** `tusd` als Bibliothek – verworfen (viele Abhängigkeiten, eigenes Speicher-Modell, Hash erst nach zweitem Lesen). Klassischer Multipart-Upload als Rückfall ohne JS – verworfen (nicht fortsetzbar, große Dateien blockieren die Anfrage; der Design-Guide nimmt die Dropzone ausdrücklich von der No-JS-Regel aus – ohne JS funktioniert alles außer dem Hinzufügen von Dateien, ein Hinweis steht im Formular). Hash erst am Ende berechnen – verworfen (zweiter Durchgang über Gigabytes). Dateien sofort beim Upload an einen Eintrag binden – verworfen (neue Einträge existieren beim Hochladen noch nicht).
- **Folgen:** Ein abgebrochener, nie fortgesetzter Upload belegt bis zu 24 h Platz. Limit pro Kategorie, Kontingente und Dateitypen kommen mit 3.3 (Prüfung beim Anlegen des Uploads bzw. beim Speichern des Eintrags), Vorschaubilder mit 3.4, Herunterladen mit 3.5, Versionen mit 3.6. Die Dropzone bekommt in 4.5 ihr endgültiges Aussehen nach Mockup.
- **Annahme?** ja (tus-Teilmenge ohne Bibliothek, Grenzen 100/100/24 h, Namensregeln, kein Multipart-Rückfall)

## D-18: Upload-Grenzen – Limit je Kategorie, Kontingent je Rolle, erlaubte Dateitypen (2026-12-16)
- **Kontext:** „Upload-Grenzen: global in der Docker-Config, Standard 5 GB; pro Kategorie und pro Rolle (Kontingent) überschreibbar“, dazu „erlaubte Dateitypen“ und „Speicher-Kontingente“. Offen waren: Was heißt „überschreibbar“ (nur kleiner oder auch größer)? Was zählt ins Kontingent? Woran erkennt man einen Dateityp? Wo stellt der Admin das ein, und wann wird geprüft, wenn die Kategorie beim Hochladen noch gar nicht feststeht?
- **Entscheidung:**
  - **Drei Ebenen für Größe und Typen:** Instanz (Größe: `upload_max_bytes` in der Config; Typen: Einstellung `upload_types`) → Kategorie (eigene Werte, sonst die der nächsten Oberkategorie, die welche hat) → gilt für alles darunter. Größe und Typen werden unabhängig voneinander vererbt. Ein Kategorie-Limit **ersetzt** das Instanz-Limit und darf kleiner **oder größer** sein (z. B. 50 GB für „Serien“ bei 5 GB Standard) – beides legt derselbe Admin fest.
  - **Dateitypen = Dateiendungen** (`zip`, `tar.gz`; Buchstaben/Ziffern, Groß-/Kleinschreibung egal). Leere Liste = alles erlaubt; mit Liste sind Dateien ohne Endung nicht erlaubt. Es ist eine Ordnungsregel („hier nur Schematics“), kein Sicherheitsmechanismus: Inhalte werden nie ausgeführt und beim Herunterladen als Anhang ausgeliefert (3.5); der Inhaltstyp wird ohnehin serverseitig bestimmt.
  - **Kontingent je Rolle** (`roles.quota_bytes`, leer = unbegrenzt): Summe aus den Dateien der eigenen Einträge und den eigenen Uploads (auch unfertige, mit voller angekündigter Größe). Gezählt wird, was jemand behält – Deduplizierung spart Platz auf der Platte, nicht Kontingent. Maßgeblich ist die gespeicherte Rolle des Kontos, nicht die der laufenden Sitzung. Ein gesenktes Kontingent löscht nichts, es verhindert nur neue Uploads.
  - **Zwei Prüfzeitpunkte, eine Regel (`uploads.Check`/`CheckQuota`):** (1) Beim **Start des Uploads** – Typ, Größe, Kontingent, bevor ein Byte übertragen wird; das Formular schickt die gewählte Kategorie in den tus-Metadaten mit (`category`), ohne Angabe gelten die Instanz-Regeln. Eine Kategorie, die das Konto nicht sehen darf, zählt wie „keine“. Prüfung und Anlegen laufen in einer Transaktion (kein Überbuchen durch gleichzeitige Uploads). (2) Beim **Speichern des Eintrags** gegen die Regeln der tatsächlich gewählten Kategorie – fängt Uploads ohne Kategorie, einen Kategoriewechsel im Formular und zwischenzeitlich geänderte Regeln ab. Zieht ein Eintrag in eine andere Kategorie um, müssen auch die behaltenen Dateien passen; ohne Umzug werden vorhandene Dateien nie beanstandet (spätere Regeländerungen sperren keinen Eintrag).
  - **Fremde Einträge:** Hängt ein Moderator Dateien an den Eintrag eines anderen, zählen sie beim Besitzer – passt es nicht in dessen Kontingent, wird abgelehnt.
  - **Antworten:** 413 (zu groß, Kontingent voll) bzw. 415 (Typ) mit einem Satz für den Menschen („Larger than the limit of 500 MB per file.“), den die Dropzone neben der Datei zeigt. Die Größe prüft der Browser zusätzlich vorab.
  - **Oberfläche:** Neue Einstellungsseite **Storage** (nur Admin): Instanz-Limit (Anzeige, kommt aus der Config), belegter Platz, erlaubte Dateitypen, Kontingent je Rolle, die hochladen darf. Kategorie-Formular: „Size limit per file“ und „Allowed file types“; der Kategoriebaum zeigt eigene Regeln als Marke. Eintragsformular: Hinweis unter der Dropzone mit Limit und Typen der gewählten Kategorie (wechselt mit der Kategorie per HTMX out-of-band) und – bei Kontingent – „Your storage: 1.2 GB of 20 GB in use.“ Größen tippt man wie gewohnt (`500 MB`, `1.5 GB`).
- **Alternativen:** Kategorie-Limit nur als Verschärfung des Instanz-Limits – verworfen („überschreibbar“; große Medien-Kategorien wären sonst nur über ein hohes globales Limit möglich). Dateityp über den erkannten Inhalt (MIME) – verworfen (Formate wie Schematics/Weltdaten sind nicht erkennbar; Endungen versteht jeder Admin). Sperrliste statt Erlaubnisliste – verworfen (eine Liste, eine Bedeutung). Kontingent nach belegtem Plattenplatz (dedupliziert) – verworfen (schwankt, wenn andere dieselbe Datei löschen; nicht erklärbar). Kontingent je Konto einstellbar – nicht verlangt („pro Rolle“); eigene Rollen decken Sonderfälle ab. Nur beim Speichern prüfen – verworfen (man lädt Gigabytes hoch, um dann abgelehnt zu werden).
- **Folgen:** Der tus-Header `Tus-Max-Size` nennt weiter das Instanz-Limit; fremde tus-Clients, die sich daran halten, nutzen ein höheres Kategorie-Limit nicht. Alte Versionen (3.6) müssen ins Kontingent einfließen (`StorageUsedByUser`). Anzeige des eigenen Verbrauchs in Library/Profil kommt mit 4.6/4.8, die Storage-Seite bekommt in 4.7 ihr endgültiges Aussehen.
- **Annahme?** ja (Kategorie-Limit darf größer sein, Endungen statt MIME, Zählweise des Kontingents, Prüfung auch beim Umzug)

## D-19: Bild-Pipeline – Vorschaubilder je Eintrag, feste Größen als AVIF + WebP, Originale werden nie ausgeliefert (2026-12-16)
- **Kontext:** „libvips: Vorschaubilder in mehreren Größen als AVIF + WebP, 16:10-Zuschnitt für Karten, EXIF entfernen. Video/Audio werden nicht neu kodiert.“ Dazu aus dem Zwischenstand: „Vorschaubilder lädt man selbst hoch.“ Offen waren: Woher kommen die Bilder (eigene Uploads oder Bild-Dateien des Eintrags)? Welche Größen? Wann wird gerechnet? Was passiert mit quadratischen Covern (offener Punkt 8 im Design-Guide)? Was mit dem Original und seinen Metadaten?
- **Entscheidung:**
  - **Bilder sind etwas Eigenes, keine Dateien des Eintrags.** Das Eintragsformular hat neben „Files“ den Bereich „Preview images“ mit eigener Dropzone. Technisch derselbe fortsetzbare Upload (tus) mit der Angabe `purpose image`; beim Speichern werden die IDs (`image`) zu Zeilen in `entry_images` (bis zu 20 je Eintrag). Das erste Bild ist das Cover; im Formular wählbar („Cover“), neue Bilder kommen ans Ende, entfernt wird über „Remove“.
  - **Eigene Regeln für Bilder:** Endungen `jpg, jpeg, png, webp, gif, avif`, höchstens 32 MB (oder das Instanz-Limit, falls kleiner), Kontingent wie bei Dateien. Die Dateityp-Liste und das Limit der Kategorie gelten **nicht** – die beschreiben, was man dort herunterlädt.
  - **Prüfung mit libvips beim letzten Byte:** Ist der Upload vollständig, liest libvips den Kopf (`vipsheader`), bevor der Inhalt in den Dateispeicher kommt. Was sich nicht als Bild lesen lässt oder größer ist als 20 000 px Kantenlänge bzw. 100 Megapixel, wird verworfen (415 mit erklärendem Satz, der Upload ist weg). Breite/Höhe (aufrecht, nach EXIF-Drehung) werden gespeichert, damit Seiten Platz reservieren können. Lader für unsichere Formate bleiben gesperrt (`VIPS_BLOCK_UNTRUSTED`), SVG also auch.
  - **Feste Größen:** Karten im 16:10-Kasten `card-320`, `-640`, `-960`, `-1280` (Listen, Raster, angepinnte Karten, hochauflösende Displays), dazu unbeschnitten `full-960` und `full-1920` für die Galerie. Jede Größe als **AVIF** (Q 52) und **WebP** (Q 78), sRGB, **ohne jegliche Metadaten** (`keep=none`; EXIF-Drehung wird vorher angewendet). Nie vergrößern: kleine Bilder behalten ihre Größe.
  - **Zuschnitt:** Karten werden auf 16:10 geschnitten, um den auffälligsten Bildteil (`--crop attention`). Bilder, die schmaler als 4:3 sind (quadratische Cover, Hochformat-Poster), werden **nicht** beschnitten, sondern ganz in den 16:10-Kasten gesetzt (Seite zeigt sie mit `object-fit: contain` auf `--thumb`). Das Raster bleibt einheitlich 16:10, ohne dass ein Album-Cover ein Drittel verliert – Antwort auf den offenen Punkt 8 des Design-Guides.
  - **Wann gerechnet wird:** Nach dem Speichern eines Eintrags im Hintergrund (alle 12 Varianten je Bild), sonst bei der ersten Anfrage. Höchstens 2 Umrechnungen gleichzeitig, je eine als kurzlebiger Unterprozess mit Zeitlimit (D-5); gleichzeitige Anfragen nach derselben Variante rechnen einmal. Ergebnis liegt unter `DATA_DIR/cache/images/<Hash des Originals>/<variante>.<format>` (erst temporär, dann `rename`). Das Verzeichnis ist ein reiner Cache: löschen kostet nur Rechenzeit, gehört nicht in die Sicherung. Gleiches Bild in mehreren Einträgen = ein Satz Vorschauen. Die stündliche Hausarbeit entfernt Vorschauen von Bildern, die kein Eintrag mehr zeigt.
  - **Auslieferung:** `GET /e/{Eintrag}/images/{Bild}/{variante}.{format}` – nur die festen Varianten, **nie das Original** (das bleibt im Dateispeicher, mit seinen Metadaten, und ist über keine Adresse erreichbar). Wer den Eintrag sehen darf, bekommt seine Bilder; für alle anderen gibt es sie nicht (404, dieselbe zentrale Prüfung wie für die Eintragsseite). `Cache-Control: private, max-age=31536000, immutable` – ein Bild ändert sich unter seiner Adresse nie (Trigger verhindert das Austauschen des Inhalts).
  - **Seiten:** `<picture>` mit AVIF- und WebP-`srcset` plus `sizes`, feste `width`/`height` (kein Layout-Shift), `loading="lazy"` ab dem zweiten Bild, Alternativtext „Picture N of <Titel>“. Vorläufig ein einfaches Raster „Pictures“ auf der Eintragsseite; Galerie (großes Bild + Leiste) kommt mit 4.4, Karten mit Cover im Raster mit 4.3.
  - **Video/Audio:** werden als Dateien gespeichert und unverändert ausgeliefert; die Pipeline fasst sie nicht an.
- **Alternativen:** Bild-Dateien des Eintrags automatisch als Vorschau nehmen – verworfen (eine Textur-Sammlung als Download ist kein Vorschaubild; der Zwischenstand sagt „lädt man selbst hoch“). Alles hart auf 16:10 schneiden – verworfen (Cover, Poster). Varianten frei per URL-Parameter (`?w=…`) – verworfen (beliebig viele Rechenaufträge von außen; feste Namen sind cachebar und prüfbar). Vorschauen beim Upload synchron rechnen – verworfen (AVIF braucht je Variante bis zu einer Sekunde; der Upload soll nicht warten). Vorschauen im Dateispeicher (`blobs`) ablegen – verworfen (sie sind ableitbar; Cache und Sicherung bleiben getrennt). Original nach dem Umrechnen wegwerfen – verworfen (neue Größen oder bessere Formate ließen sich später nicht mehr erzeugen). Nur ein Format – verworfen (Vorgabe AVIF + WebP; WebP ist der sichere Rückfall).
- **Folgen:** Ohne libvips-Kommandozeile (nur außerhalb des Containers denkbar) werden Bild-Uploads mit einem klaren Satz abgelehnt; alles andere läuft weiter. Der erste Abruf einer noch nicht gerechneten Variante dauert spürbar (WebP ~0,2 s, AVIF bis ~1 s bei großen Bildern). Animierte GIFs werden als Standbild (erstes Bild) gezeigt. YouTube-Thumbnails laufen noch nicht durch die Pipeline (4.4). Ein Bild, dessen Inhalt im Dateispeicher fehlt, wird als 404 beantwortet und protokolliert (Prüfung gehört zu 8.1).
- **Annahme?** ja (eigene Bild-Uploads, Größen und Qualitätsstufen, 4:3-Schwelle für „ganz lassen“, 20 Bilder/32 MB/100 MP, Cache statt Dateispeicher, Original bleibt erhalten und unerreichbar)

## D-20: Downloads – Adresse mit Dateiname, Range über die Standardbibliothek, Zählen am Anfang der Datei (2026-12-16)
- **Kontext:** „HTTP Range (fortsetzbar), korrekte Header, Download-Zähler, Prüfung von Rechten + ‚Download ohne Konto‘.“ Offen waren: Wie sieht die Adresse aus? Was genau ist „ein Download“, wenn ein Client in Stücken lädt? Wer darf – und was sieht ein Besucher ohne Konto, der nicht darf? Mit welchem Inhaltstyp werden hochgeladene Dateien ausgeliefert?
- **Entscheidung:**
  - **Adresse:** `GET|HEAD /e/{Eintrag}/files/{Datei}/{Dateiname}`. Der Name steht in der Adresse, damit `wget -c`/`curl -C -` und Browser die Datei richtig benennen; er muss zum gespeicherten Namen passen (sonst 404), eine Datei ist nur über ihren eigenen Eintrag erreichbar.
  - **Rechte an einer Stelle:** `authz.CanDownloadFrom` – wer den Eintrag nicht sehen darf, bekommt 404 (wie die Eintragsseite). Mitglieder laden aus jedem Eintrag, den sie sehen. Besucher ohne Konto (nur im öffentlichen Modus überhaupt unterwegs) nur, wenn der Besitzer am Eintrag „Download ohne Konto“ eingeschaltet hat; sonst Weiterleitung zur Anmeldung mit Rücksprung zur Datei. Der Schalter öffnet nie etwas, das der Besucher nicht sehen darf (privat, Entwurf, Kategorie nur für Mitglieder). Dieselbe Regel entscheidet, ob die Eintragsseite Download-Links zeigt oder den Hinweis „Sign in to download“.
  - **Auslieferung:** `http.ServeContent` direkt aus der Datei im Dateispeicher – gestreamt (256 MB: ~100 KB Speicher), mit `Range` (auch mehrere Bereiche), `If-Range`, `If-None-Match`/`If-Modified-Since`, 416 bei unerfüllbarem Bereich. Header: `Content-Length`, `Accept-Ranges: bytes`, `ETag` = SHA-256 des Inhalts (stark, damit `If-Range` funktioniert), `Last-Modified`, `Content-Disposition: attachment` mit Dateiname (RFC 6266, Nicht-ASCII als `filename*`), `Cache-Control: private, no-cache` (Kopie erlaubt, aber das Recht wird jedes Mal neu geprüft), `X-Robots-Tag: noindex`. Die Route liegt **außerhalb der Kompression**, sonst würden Textdateien komprimiert und Bereiche unbrauchbar.
  - **Inhaltstyp:** der beim Upload serverseitig erkannte Typ – außer bei Typen, die ein Browser ausführen oder als Seite darstellen würde (HTML, XHTML, SVG, XML, JavaScript): die gehen als `application/octet-stream`. Zusammen mit `attachment`, `nosniff` und der globalen CSP wird nichts Hochgeladenes im Kontext der Seite dargestellt.
  - **Zähler:** Ein Download zählt, wenn eine Anfrage den **Anfang der Datei** liefert: `GET` ohne `Range`, mit einem Bereich ab Byte 0 oder mit `If-Range`, das nicht mehr passt (dann kommt die ganze Datei neu). Fortsetzen ab der Mitte, `HEAD` und 304 zählen nicht – ein in zehn Stücken geladener Download ist einer. Gezählt wird beim Start (ein abgebrochener Download zählt), in einer Transaktion an drei Stellen: `entry_files.downloads`, `entries.downloads` und je Tag in `entry_daily_stats` (UTC; Grundlage für die Statistik-Seite 5.8). `updated_at` des Eintrags bleibt unberührt. Schlägt das Zählen fehl, wird trotzdem ausgeliefert (Fehler im Log).
  - **Oberfläche:** In der Dateiliste der Eintragsseite je Datei ein Button „Download“ (normaler Link, von HTMX ausgenommen, `rel="nofollow"`), darunter Größe und Zählerstand („2.9 MB · 12 downloads“). Besucher ohne Recht sehen die Dateien, statt der Buttons einen Satz und „Sign in to download“.
- **Alternativen:** Adresse nur mit IDs und Namen allein im `Content-Disposition` – verworfen (Kommandozeilen-Werkzeuge speichern dann unter der ID). Jede Anfrage zählen – verworfen (Download-Manager mit Teilanfragen würden vervielfachen). Erst am Ende zählen – verworfen (bei fortgesetzten Downloads gibt es „das Ende“ über mehrere Anfragen verteilt; großer Aufwand für eine Kennzahl). Eigenen Besitzer nicht mitzählen oder je IP/Tag entdoppeln – nicht verlangt; die Filterung von Bots/Duplikaten ist in 5.8 für Views vorgesehen. Besucher ohne Recht mit 403 abweisen – verworfen (sie können das mit einem Konto ändern; die Anmeldung ist der hilfreiche nächste Schritt). Immer `application/octet-stream` – verworfen („korrekte Header“; Betriebssysteme nutzen den Typ).
- **Folgen:** Ein Reverse-Proxy vor FlowShelf darf Downloads nicht puffern oder komprimieren, wenn Fortsetzen funktionieren soll (Hinweis für die Betriebsdoku, 8.5). ZIP-Export und Versionen bauen auf derselben Regel auf (3.6, 5.x). Die Download-Box nach Mockup kommt mit 4.4, Zähler in Karten/Listen mit 4.3/4.6.
- **Annahme?** ja (Zählregel „Anfang der Datei“, Adresse mit Namen, Weiterleitung zur Anmeldung, aktive Typen als `octet-stream`)

