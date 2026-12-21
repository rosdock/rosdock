# Integrationen

English version: [integrations.md](integrations.md).

Manche Dienste steuerst du über Labels an deinen Containern. rosdock liest die Labels von zweien davon mit und zeigt, was sie bewirken (D-147):

- **[Sablier](https://sablierapp.dev/)** stoppt Container, die niemand benutzt, und startet sie beim nächsten Aufruf.
- **[dnsweaver](https://maxfield-allison.github.io/dnsweaver/)** legt DNS-Einträge für deine Dienste an.

rosdock liest nur Labels. Es spricht nicht mit diesen Diensten, braucht keine Zugangsdaten und ändert nichts an ihnen.

## Ausschalten

Beide sind von Anfang an an und zeigen nur dort etwas, wo ihre Labels stehen. Unter *Einstellungen → Integrationen* schaltest du sie aus, für alle Hosts. Die Einstellung steht in `/_rosdock.yml`:

```yaml
integrations:
  sablier: false
```

Ist Sablier aus, gilt ein Container, den Sablier gestoppt hat, als gestoppt, auch bei den Funden.

### Für einen einzelnen Host

In den Einstellungen eines Hosts (Zahnrad auf seiner Seite) hat jede Integration drei Stellungen: *Wie global* folgt der Einstellung für alle Hosts, *An* und *Aus* gelten nur für diesen Host. So bleibt eine Integration für alle an und ist auf einem Host aus, oder umgekehrt. Die Einstellung steht in der Datei des Hosts, etwa `nas/_rosdock.yml`:

```yaml
integrations:
  dnsweaver: false   # nur auf diesem Host aus
```

Was dort fehlt, folgt der Einstellung für alle Hosts. *Einstellungen → Integrationen* zeigt, wie viele Hosts eine eigene Einstellung haben. Willst du eine Integration überall aus haben, prüfe deshalb auch diese Zahl: Ein Host mit *An* liest ihre Labels weiter.

## Sablier

Ein Container gehört zu Sablier, wenn er das Label `sablier.enable=true` hat oder wenn eine Route mit der Middleware von Sablier zu ihm führt oder ihn nennt. Solange er gestoppt ist, zeigt rosdock ihn als *schläft*; das ist kein Fehler.

Die Seite des Containers hat einen Kasten *Sablier*:

| Angezeigt | Woher |
|---|---|
| Gruppe | `sablier.group`; mehrere mit Komma, ohne das Label `default` |
| Bleibt wach | `sablier.running-hours` (etwa `22:00-06:00`) und `sablier.running-days` (etwa `Mon,Tue`). Sablier startet den Container am Anfang und lässt ihn bis zum Ende laufen. Es gilt die Uhrzeit von Sablier, also UTC, wenn du dort nicht `TZ` setzt |
| Wach nach einem Aufruf | `sessionDuration` der Traefik-Middleware |
| Geweckt über | die Routen mit einer Middleware von Sablier, deren `group` oder `names` den Container enthält |

rosdock liest die Middleware von Traefik, aus Labels und aus Dateien. Die Plugins für Caddy und nginx liest es nicht.

### Wenn ein Container nicht aufwacht

Drei Funde sagen es dir, bevor jemand vor einer Fehlerseite steht ([findings.de.md](findings.de.md#sablier)):

- **Route verschwindet beim Schlafen:** Traefik vergisst die Routen in den Labels eines gestoppten Containers. Mit `traefik.docker.allownonrunning=true` am Container behält es sie (ab Traefik 3.6).
- **Sablier weckt niemanden:** Die Gruppe der Middleware und die Gruppe des Containers passen nicht zusammen, oft wegen eines Tippfehlers.
- **Container wird nie geweckt:** Sablier darf ihn stoppen, aber nichts startet ihn wieder.

### Ein Beispiel

```yaml
services:
  wiki:
    image: example/wiki
    labels:
      sablier.enable: "true"
      sablier.group: wiki
      traefik.enable: "true"
      traefik.docker.allownonrunning: "true"
      traefik.http.routers.wiki.rule: Host(`wiki.example.org`)
      traefik.http.routers.wiki.middlewares: wiki-sablier
      traefik.http.middlewares.wiki-sablier.plugin.sablier.group: wiki
      traefik.http.middlewares.wiki-sablier.plugin.sablier.sessionDuration: 30m
```

## dnsweaver

Läuft dnsweaver auf einem Host (Image `maxamill/dnsweaver` oder `ghcr.io/maxfield-allison/dnsweaver`), tragen die Routen von Traefik aus Labels das Zeichen *DNS über dnsweaver*: Es legt für ihre Hostnamen einen DNS-Eintrag an. `dnsweaver.enabled=false` an einem Container nimmt ihn aus.

Einträge aus den eigenen Labels von dnsweaver stehen auf der Seite des Containers:

| Label | Bedeutung |
|---|---|
| `dnsweaver.hostname`, `dnsweaver.hostnames` | ein Name oder mehrere mit Komma |
| `dnsweaver.records.<name>.hostname`, `.type`, `.target` | ein Eintrag mit seiner Art und seinem Ziel |
| `dnsweaver.records.<name>.enabled=false` | dieser Eintrag wird nicht angelegt |

dnsweaver liest diese Labels nur, wenn `DNSWEAVER_SOURCES` auch `dnsweaver` enthält.

**Ob es den Eintrag wirklich gibt,** sagt dir die DNS-Prüfung, wenn du sie einschaltest (unten). Die Einstellungen von dnsweaver stehen in seinen Umgebungsvariablen, und deren Werte sieht rosdock nie.

### DNS-Prüfung

Unter *Einstellungen → Integrationen* lässt *DNS-Einträge prüfen* rosdock einen DNS-Server nach jedem Namen oben fragen, dazu nach den Hostnamen der Routen mit dem Zeichen *DNS über dnsweaver*. Von Haus aus ist sie aus, weil der DNS-Server jeden dieser Namen sieht. rosdock fragt nur, es ändert nie einen Eintrag.

- **Welcher DNS-Server:** Ohne eigene Adresse fragt rosdock den des Systems, auf dem es läuft. Docker gibt seinem Container die DNS-Server des Hosts, und die kommen meist von deinem Router. Du kannst stattdessen eine Adresse eintragen, etwa `192.168.1.1` oder `192.168.1.1:5353`, mit einem Namen für die Anzeige.
- **Wie oft:** von Haus aus jede Stunde, einstellbar von alle 5 Minuten bis alle 24 Stunden, über die Zeit verteilt; neue Namen fragt rosdock bald. *Jetzt prüfen* fragt sofort neu, höchstens einmal je Minute.
- **Womit verglichen wird:** mit dem Ziel aus dem Label, wenn es eins hat; sonst zählt nur, ob es eine Antwort gibt.
- **Ergebnisse** stehen auf der Seite des Containers: *stimmt*, *fehlt*, *führt woanders hin*, *keine Antwort* oder *nicht geprüft* (Platzhalter wie `*.example.org` und andere Arten als A, AAAA und CNAME). Erst wenn der DNS-Server zweimal hintereinander *fehlt* oder *führt woanders hin* antwortet, gibt es einen Fund: `dns.missing` oder `dns.other-target`. Bis dahin fragt rosdock nach 5 Minuten noch einmal, danach im üblichen Takt. Eine Runde ohne Antwort nimmt einen Fund nicht zurück. Einen DNS-Server, der zehnmal hintereinander nicht antwortet, lässt rosdock bis zur nächsten Runde in Ruhe. Die Ergebnisse liegen nur im Arbeitsspeicher.
- **Je Host:** In den Einstellungen eines Hosts kann die Prüfung dem globalen Schalter folgen oder nur für diesen Host an oder aus sein. Gestoppte Container prüft rosdock nicht, weil dnsweaver ihre Einträge löscht; die von Sablier schlafen gelegten schon.

## Beide zusammen

Von Haus aus löscht dnsweaver den DNS-Eintrag, wenn ein Container stoppt. Legt Sablier den Container schlafen, führt sein Name dann ins Leere, und niemand kann ihn mehr wecken. Setze bei dnsweaver `DNSWEAVER_CLEANUP_ON_STOP=false`, oder nimm einen DNS-Eintrag für die ganze Domain (`*.example.org`).
