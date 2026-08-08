# Use Cases — schliz/deckel

Hier sind die Anwendungsfälle, die diese Software implementiert, niedergeschrieben. Die Kennzeichnungen lauten wiefolgt:
- [ ] offen: Keine Testfälle
- [~] teilweise getestet
- [x] vollständig getestet (insb. e2e)

## Authentifizierung & Sitzung

- [ ] Erstanmeldung: Ein neuer Benutzer meldet sich über oauth2-proxy an. Das System legt automatisch ein Benutzerkonto mit Name und E-Mail an. Der Benutzer sieht die Getränkekarte.
- [ ] Wiederkehrende Anmeldung: Ein bestehender Benutzer meldet sich an. Seine Profildaten (Name, Admin-Status) werden aktualisiert. Er sieht die Getränkekarte mit seinem aktuellen Guthaben.
- [ ] Deaktivierter Benutzer: Ein deaktivierter Benutzer meldet sich an. Das System blockiert den Zugriff mit einer Fehlermeldung (403).
- [ ] Abmeldung: Ein Benutzer klickt auf "Abmelden" in der Navigation. Er wird über oauth2-proxy abgemeldet.

## Getränkekarte & Bestellung

- [x] Karte ansehen: Ein Benutzer öffnet die Getränkekarte. Er sieht alle Kategorien mit deren Getränken und den für seinen Status (Barteamer/Helfer) gültigen Preisen.
- [x] Getränk bestellen: Ein Benutzer klickt auf ein Getränk, wählt im Modal die Menge (1 bis Maximalwert aus Einstellungen) und bestätigt die Bestellung. Das Guthaben verringert sich um den Gesamtbetrag und eine Erfolgsmeldung erscheint.
- [x] Bestellung bei niedrigem Guthaben: Ein Benutzer bestellt ein Getränk und unterschreitet dabei das Warnlimit. Die Bestellung wird durchgeführt, aber es erscheint eine Warnung ("Ausgabelimit erreicht — bitte bald einzahlen!").
- [x] Bestellung bei Ausgabelimit: Ein Benutzer hat das harte Ausgabelimit erreicht. Die Getränke auf der Karte sind ausgegraut und nicht klickbar. Bestellungen werden serverseitig abgelehnt.
- [x] Bestellung bei deaktiviertem Limit: Ein Benutzer, dessen Ausgabelimit vom Admin aufgehoben wurde, kann trotz negativem Guthaben weiterhin bestellen.

## Eigene Buchung

- [x] Eigene Buchung erstellen: Ein Benutzer klickt auf "Eigene Buchung", gibt eine Beschreibung und einen Betrag (innerhalb der konfigurierten Grenzen) ein und bestätigt. Eine Transaktion wird erstellt und das Guthaben entsprechend angepasst.
- [x] Eigene Buchung Validierungsfehler: Ein Benutzer gibt ungültige Daten ein (leere Beschreibung, ungültiger Betrag, Betrag außerhalb der Grenzen). Das Modal bleibt offen und zeigt die Fehlermeldung inline an.
- Eigene Buchung bei Ausgabelimit: Ein Benutzer mit erreichtem Ausgabelimit kann keine eigene Buchung erstellen — der Button ist deaktiviert.

## Transaktionshistorie

- [x] Transaktionen ansehen: Ein Benutzer öffnet die Transaktionsseite. Er sieht seine Transaktionen (Datum, Beschreibung, Menge, Betrag) paginiert und nach Datum sortiert (neueste zuerst).
- [x] Transaktion stornieren: Ein Benutzer klickt auf den Stornieren-Button einer Transaktion innerhalb des Stornierungszeitraums, bestätigt im Modal. Die Transaktion wird als storniert markiert (durchgestrichen) und eine Gegenbuchung erstellt. Das Guthaben wird wiederhergestellt.
- [ ] Stornierungsfenster abgelaufen: Ein Benutzer sieht bei älteren Transaktionen keinen Stornieren-Button, da das Zeitfenster (konfigurierbar in Minuten) abgelaufen ist.
- [ ] Stornierung einer Stornierung: Stornierungstransaktionen selbst können nicht erneut storniert werden.
- [ ] Anfangsbestand in eigener Historie: Ein Benutzer mit anonymisierten Buchungen öffnet seine Transaktionsseite. Auf der letzten Seite erscheint eine Zeile "Anfangsbestand" mit dem übertragenen Saldo.

## Profil

- [x] Profil ansehen: Ein Benutzer öffnet die Profilseite. Er sieht seinen Namen, seine E-Mail, seinen Status (Barteamer/Helfer), das Mitgliedsdatum und sein aktuelles Guthaben.
- [ ] Daten exportieren: Ein Benutzer klickt auf "Daten exportieren". Er erhält eine ZIP-Datei mit seinen Profildaten (JSON) und seiner Transaktionshistorie (CSV).

## Header & Navigation

- [x] Guthabenanzeige: Nach dem Laden jeder Seite sieht der Benutzer in der Kopfzeile sein Guthaben, das Gesamtguthaben aller Benutzer und seinen Rang. Admins sehen zusätzlich die Summe aller negativen Guthaben.
- Warnhinweis bei niedrigem Guthaben: Ein Benutzer mit niedrigem Guthaben sieht einen Warnhinweis-Banner unterhalb der Navigation.
- [x] Navigation: Ein Benutzer sieht die Navigationslinks Karte, Transaktionen und Profil. Ein Admin sieht zusätzlich das Admin-Untermenü (Karte, Nutzer, Transaktionen, Statistiken, Einstellungen).
- [x] Themenumschaltung: Ein Benutzer klickt auf das Sonnen-/Mond-Icon. Das Farbschema wechselt zwischen Hell und Dunkel und wird im Browser gespeichert.

## Admin: Kartenverwaltung

- [x] Kategorie erstellen: Ein Admin gibt auf der Kartenverwaltungsseite einen Kategorienamen ein und bestätigt. Die Kategorie erscheint in der Liste.
- [x] Kategorie umbenennen: Ein Admin klickt auf "Bearbeiten" bei einer Kategorie, ändert den Namen im Modal und bestätigt. Der Name wird aktualisiert.
- [x] Kategorie löschen: Ein Admin klickt auf "Löschen" bei einer leeren Kategorie und bestätigt. Die Kategorie wird entfernt. Kategorien mit Getränken können nicht gelöscht werden.
- Kategorie sortieren: Ein Admin klickt auf die Hoch-/Runter-Pfeile einer Kategorie. Die Reihenfolge der Kategorien ändert sich entsprechend.
- [x] Getränk hinzufügen: Ein Admin gibt in einer Kategorie Name, Barteamer-Preis und Helfer-Preis ein und bestätigt. Das Getränk erscheint in der Kategorie.
- [x] Getränk bearbeiten: Ein Admin klickt auf "Bearbeiten" bei einem Getränk, ändert Name und/oder Preise im Modal und bestätigt. Die Änderungen werden übernommen.
- [x] Getränk entfernen: Ein Admin klickt auf "Löschen" bei einem Getränk und bestätigt. Das Getränk wird als gelöscht markiert (Soft-Delete) und verschwindet von der Karte, bleibt aber in der Transaktionshistorie erhalten.
- [ ] Getränk sortieren: Ein Admin klickt auf die Hoch-/Runter-Pfeile eines Getränks. Die Reihenfolge innerhalb der Kategorie ändert sich.

## Admin: CSV-Stapelbearbeitung

- [ ] CSV exportieren: Ein Admin öffnet die Stapelbearbeitungsseite, wählt optional eine Kategorie und klickt "Exportieren". Er erhält eine CSV-Datei (Semikolon-getrennt) mit allen Getränken (ID, Kategorie, Name, Barteamer-Preis, Helfer-Preis).
- [ ] CSV hochladen und Vorschau: Ein Admin lädt eine bearbeitete CSV-Datei hoch. Das System zeigt eine Vorschau der Änderungen (Diff) mit Hervorhebung der geänderten Felder und eventuellen Warnungen an.
- [ ] Änderungen anwenden: Ein Admin prüft die Vorschau und klickt "Anwenden". Alle Änderungen werden transaktional übernommen. Ein Ergebnis mit Erfolgsmeldung wird angezeigt.
- [ ] CSV mit Fehlern: Ein Admin lädt eine CSV mit ungültigen Daten hoch (falsches Format, fehlende Spalten, ungültige Preise). Das System zeigt Validierungsfehler an, und keine Änderungen werden übernommen.

## Admin: Benutzerverwaltung

- [x] Benutzerliste ansehen: Ein Admin öffnet die Benutzerverwaltungsseite. Er sieht alle Benutzer paginiert, sortiert nach Guthaben (aufsteigend), mit Name, E-Mail, Guthaben, Status und Aktionen.
- [x] Einzahlung buchen: Ein Admin klickt auf "Einzahlung" bei einem Benutzer, gibt einen Betrag und optional eine Notiz ein und bestätigt. Das Guthaben des Benutzers erhöht sich um diesen Betrag.
- [x] Benutzer deaktivieren: Ein Admin klickt auf den Aktiv-Toggle eines Benutzers und bestätigt im Modal. Der Benutzer wird deaktiviert und kann sich nicht mehr anmelden. Ein Admin kann sich nicht selbst deaktivieren.
- [x] Benutzer aktivieren: Ein Admin klickt auf den Aktiv-Toggle eines deaktivierten Benutzers und bestätigt. Der Benutzer kann sich wieder anmelden.
- [x] Barteamer-Status umschalten: Ein Admin klickt auf den Barteamer-Toggle und bestätigt. Der Benutzer wechselt zwischen Barteamer und Helfer, was seine Getränkepreise beeinflusst.
- [ ] Ausgabelimit aufheben: Ein Admin klickt auf den Limit-Override-Toggle und bestätigt. Der Benutzer ist vom harten Ausgabelimit befreit und kann trotz negativem Guthaben bestellen.
- [ ] Ausgabelimit wiederherstellen: Ein Admin klickt erneut auf den Limit-Override-Toggle und bestätigt. Das Ausgabelimit gilt wieder für den Benutzer.
- [ ] Benutzer löschen: Ein Admin klickt auf "Löschen" bei einem deaktivierten Benutzer mit Saldo 0 und ohne zugeordnete Buchungen und bestätigt im Modal. Der Benutzer wird endgültig gelöscht und seine Zeile verschwindet aus der Liste.
- [ ] Benutzer löschen blockiert: Ein Admin klickt auf "Löschen" bei einem deaktivierten Benutzer, dessen Saldo ungleich 0 ist oder dem noch Buchungen zugeordnet sind. Das Bestätigungs-Modal zeigt einen entsprechenden Hinweis statt eines Bestätigen-Buttons an.

## Admin: Transaktionsverwaltung

- [ ] Alle Transaktionen ansehen: Ein Admin öffnet die Transaktionsverwaltung. Er sieht alle Transaktionen aller Benutzer paginiert mit Datum, Benutzer, Beschreibung, Betrag, Typ und Status.
- [ ] Transaktion stornieren (Admin): Ein Admin klickt auf "Stornieren" bei einer Transaktion innerhalb des Zeitfensters und bestätigt. Die Transaktion wird storniert und eine Gegenbuchung erstellt.
- [ ] Anonymisierte Transaktion anzeigen: Ein Admin öffnet die Transaktionsverwaltung. Bei anonymisierten Transaktionen steht statt Name und E-Mail des Benutzers das Abzeichen "Anonymisiert"; Betrag, Artikel, Menge und Datum bleiben unverändert sichtbar.
- [ ] Transaktionen eines Benutzers ansehen: Ein Admin klickt in der Benutzerliste auf "Buchungen" bei einem Benutzer. Er sieht dessen Transaktionen paginiert mit Datum, Beschreibung, Betrag, Typ, Status und Storno-Aktion.
- [ ] Anfangsbestand nach Anonymisierung: Ein Admin öffnet die Transaktionsansicht eines Benutzers mit anonymisierten Buchungen. Auf der letzten Seite erscheint eine Zeile "Anfangsbestand" mit dem übertragenen Saldo; ohne anonymisierte Buchungen fehlt die Zeile.
- [ ] Storno in der Benutzeransicht: Ein Admin storniert eine Transaktion in der Transaktionsansicht eines Benutzers. Die Liste bleibt auf derselben Seite und das im Kopf angezeigte Guthaben des Benutzers wird sofort aktualisiert.
- [ ] Ungültige Seitenzahl: Ein Benutzer oder Admin ruft eine Transaktionsliste mit einer Seitenzahl jenseits der letzten Seite auf. Es wird die letzte Seite mit ihren Transaktionen angezeigt, keine leere Liste.

## Admin: Statistiken

- [x] Statistiken ansehen: Ein Admin öffnet die Statistikseite. Er sieht für den aktuellen Monat: Gesamtumsatz, Einzahlungen, Transaktionsanzahl, Top-10-Getränke nach Anzahl, Top-10-Getränke nach Umsatz und Umsatz nach Kategorie.
- [x] Zeitraum filtern: Ein Admin wählt einen vordefinierten Zeitraum (Heute, Letzte Woche, Letzter Monat) oder gibt einen benutzerdefinierten Datumsbereich ein. Die Statistiken werden für den gewählten Zeitraum aktualisiert.

## Admin: Einstellungen

- [x] Einstellungen ansehen: Ein Admin öffnet die Einstellungsseite. Er sieht alle konfigurierbaren Werte in Gruppen: Limits, Buchungs- und Bestelloptionen, SMTP-Konfiguration und E-Mail-Vorlage.
- [x] Einstellungen speichern: Ein Admin ändert einen oder mehrere Werte und klickt "Speichern". Die Einstellungen werden aktualisiert und wirken sich sofort auf das System aus.
- [ ] Erinnerungs-E-Mails senden: Ein Admin klickt auf "Erinnerungen senden" und bestätigt. Das System sendet an alle aktiven Benutzer eine E-Mail mit ihrem aktuellen Guthaben gemäß der konfigurierten Vorlage.
- [ ] Anonymisierung ausführen: Ein Admin klickt auf der Einstellungsseite auf "Anonymisierung ausführen" und bestätigt im Vorschau-Modal, das die Anzahl betroffener Transaktionen und Nutzer anzeigt. Die betroffenen Transaktionen werden anonymisiert, die Salden aller Benutzer bleiben unverändert, und der Lauf wird in einem Protokoll festgehalten.
- [ ] Anonymisierungsfrist einstellen: Ein Admin ändert die Anonymisierungsfrist (in Monaten) in den Einstellungen und speichert. Nur Transaktionen, die älter als die Frist sind, werden bei einem Lauf berücksichtigt; bei Frist 0 ist die Anonymisierung deaktiviert und der Ausführen-Button ausgeblendet.

## Kiosk-Modus

- [ ] Kiosk-Anmeldung: Ein Kiosk-Benutzer meldet sich an. Er wird automatisch zur Kiosk-Ansicht weitergeleitet.
- [ ] Getränk am Kiosk bestellen: Am Kiosk wird ein Getränk ausgewählt, dann ein Benutzer. Eine Bestätigungsseite zeigt Getränk, Benutzer, Preis und Guthaben. Nach Bestätigung wird die Buchung erstellt.
- [x] Kiosk-Bestellung bei niedrigem Guthaben: Eine Bestellung wird für einen Benutzer mit niedrigem Guthaben am Kiosk durchgeführt. Die Buchung wird erstellt, aber eine Warnung erscheint.
- [x] Kiosk-Bestellung bei Ausgabelimit: Am Kiosk wird ein Benutzer mit erreichtem Ausgabelimit ausgewählt. Die Bestätigung ist nicht möglich, ein Hinweis erscheint.
- [ ] Kiosk-Bestellung mit Kiosk-Konto als Ziel: Am Kiosk wird versucht, eine Bestellung für ein Kiosk-Benutzerkonto als Ziel zu buchen (z. B. durch manipulierte Anfrage). Die Buchung wird serverseitig abgelehnt.
- [ ] Kiosk-Stornierung: Am Kiosk wird eine selbst erstellte Buchung innerhalb des Zeitfensters storniert. Die Transaktion wird rückgängig gemacht.
- [ ] Kiosk-Stornierung fremder Buchungen: Am Kiosk kann nur eine vom Kiosk erstellte Buchung storniert werden, nicht die Buchungen der Benutzer selbst.
