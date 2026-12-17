# Backups und Wiederherstellung

FlowShelf macht selbst Backups seiner Datenbank. Dieses Dokument beschreibt, was ein Backup enthält, wie man eines wiederherstellt und was man zusätzlich sichern sollte.

## Was ein Backup ist

- **Ort:** `DATA_DIR/backups/<name>/` (im Container `/data/backups/`), ein Ordner je Backup. Der Name ist die Uhrzeit in UTC, z. B. `20261217-031500`.
- **Inhalt:** `database.sqlite` (eine konsistente Kopie der Datenbank, im laufenden Betrieb mit SQLite `VACUUM INTO` gezogen), `files.json` (Index der gespeicherten Dateien, die diese Datenbank braucht: SHA-256 und Größe) und `backup.json` (Zeitpunkt, Anlass, Schema-Version, Zahlen).
- **Nicht enthalten:** Sitzungen, offene Uploads, Vorschaubild-Cache – und die **Dateien selbst**. Gespeicherte Dateien sind inhaltsadressiert und ändern sich nie; der Speicher löscht keine Datei, die ein aufbewahrtes Backup noch braucht (Tabelle `backup_files`). Ein Backup ist deshalb klein.
- **Zeitplan:** `backup_interval` (Standard `24h`, `0` schaltet ab). Läuft der Server zur fälligen Zeit nicht, wird das Backup direkt nach dem nächsten Start nachgeholt.
- **Aufbewahrung:** `backup_keep` (Standard 7) – die neuesten N Backups bleiben, ältere werden gelöscht. Auch von Hand gemachte Backups zählen mit.

Ein Backup schützt vor einer beschädigten Datenbank und vor Fehlern (gelöschte Einträge, missglückter Import). Es schützt **nicht** vor dem Verlust der Festplatte – dafür siehe „Kopie außer Haus“.

## Bedienung

| Was | Wie |
|---|---|
| Übersicht, letztes/nächstes Backup, Liste | Weboberfläche: *Settings › Backups* (nur Admins) |
| Backup sofort | Button *Back up now* oder `flowshelf backup` (Server darf laufen) |
| Backups auflisten | `flowshelf backups` |
| Backup wiederherstellen | `flowshelf restore-backup <name>` (Server muss gestoppt sein) |

Mit Docker Compose (im Ordner mit der `docker-compose.yml`, im Repo `deploy/`; so durchgespielt):

```sh
docker compose run --rm flowshelf backups
docker compose exec flowshelf flowshelf backup      # während der Server läuft
```

## Wiederherstellen

```sh
docker compose stop flowshelf
docker compose run --rm flowshelf backups                    # Namen nachsehen
docker compose run --rm flowshelf restore-backup 20261217-031500
docker compose start flowshelf
```

Ohne Docker: Server stoppen, dann `flowshelf restore-backup <name>` mit derselben Konfiguration (`-config` bzw. `FLOWSHELF_DATA_DIR`).

Was dabei passiert:

1. Es wird geprüft, ob alle Dateien des Backups noch im Datenordner liegen (mit passender Größe). Fehlt eine, bricht der Befehl ab, **ohne etwas zu ändern**.
2. Vom aktuellen Stand wird ein Backup mit dem Anlass „before restore“ gemacht. Die Wiederherstellung lässt sich damit genauso rückgängig machen (`restore-backup <name des neuen Backups>`).
3. Die Datenbankkopie wird geprüft (`integrity_check`), auf die Schema-Version dieser FlowShelf-Version gebracht und in **einer** Transaktion an die Stelle der Tabellen gesetzt. Schlägt etwas fehl, bleibt die Datenbank unverändert.
4. Alle Sitzungen enden: jeder meldet sich neu an.

Läuft der Server noch, verweigert `restore-backup` die Arbeit („the data directory is in use …“). Dafür hält der Server eine Sperre auf `DATA_DIR/flowshelf.lock`; sie wirkt auch über Container-Grenzen, solange beide denselben Datenordner auf demselben Host nutzen. Aus demselben Grund startet kein zweiter Server auf demselben Datenordner.

## Der geheime Schlüssel gehört dazu

Gespeicherte Zugangstokens für den Repo-Sync sind mit dem geheimen Schlüssel verschlüsselt. Er steht in `DATA_DIR/secret.key` (beim ersten Start erzeugt) oder in der Einstellung `secret_key` / `FLOWSHELF_SECRET_KEY`.

- Wiederherstellen auf **demselben** Server: nichts zu tun, der Schlüssel liegt weiter im Datenordner.
- Umzug oder Neuaufbau: den Schlüssel mitnehmen. Ohne ihn sind die gespeicherten Sync-Tokens unlesbar (die betroffenen Einträge müssen ihren Token neu bekommen); alles andere funktioniert.
- Der Schlüssel liegt bewusst **nicht** im Backup-Ordner: wer den Ordner kopiert, soll nicht automatisch die Tokens entschlüsseln können. Ihn getrennt und sicher aufbewahren.

## Kopie außer Haus

Die Backups liegen auf derselben Platte wie alles andere. Für eine Kopie, die einen Plattenausfall übersteht, eine dieser Möglichkeiten:

1. **Ganzer Datenordner** (empfohlen): Server stoppen, das Volume kopieren, Server starten. Enthält Datenbank, Dateien, Backups und `secret.key`.

   ```sh
   cd deploy
   docker compose stop flowshelf
   docker run --rm -v deploy_flowshelf-data:/data -v "$PWD":/out ubuntu:24.04 \
     tar czf /out/flowshelf-data.tar.gz -C /data .
   docker compose start flowshelf
   ```

   Der Volume-Name setzt sich aus dem Compose-Projekt (dem Ordnernamen, hier `deploy`) und `flowshelf-data` zusammen; `docker volume ls` zeigt ihn. Zurückspielen in ein leeres Volume mit `tar xzf /out/flowshelf-data.tar.gz -C /data` in die umgekehrte Richtung, dann starten.
2. **Instanz-Export:** *Settings › Export › Download instance export* – eine ZIP-Datei mit Datenbank und allen Dateien, ohne `secret.key`. Einspielen auf einer neuen Instanz über die Einrichtungsseite oder `flowshelf restore <datei.zip>`. Die Datei enthält alle Passwort-Hashes: vertraulich behandeln.

## Update von FlowShelf und Backups

Vor einem Update lohnt ein `flowshelf backup`. Ein Backup einer älteren Version lässt sich mit einer neueren wiederherstellen (das Schema wird beim Wiederherstellen nachgezogen); ein Backup einer **neueren** Version lehnt eine ältere ab.
