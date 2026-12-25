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

Unter *Einstellungen → Integrationen* lässt *DNS-Einträge prüfen* rosdock einen DNS-Server nach den Hostnamen aller Routen fragen, die es bei deinen Reverse Proxys erkennt (Traefik, Caddy, nginx-proxy, SWAG, Cloudflare Tunnel; aus Labels und aus Dateien), dazu nach jedem Namen aus den Labels von dnsweaver oben. Dafür braucht es kein dnsweaver: Ein Name, der im DNS fehlt, ist auch kaputt, wenn du den Eintrag von Hand angelegt hast. Jedes Ergebnis sagt, woher der Name kommt (*über dnsweaver* oder *Route von Caddy*). Hostnamen, die IP-Adressen sind, brauchen keinen Eintrag und werden nicht gefragt. Von Haus aus ist die Prüfung aus, weil der DNS-Server jeden dieser Namen sieht. rosdock fragt nur, es ändert nie einen Eintrag.

- **Welche DNS-Server:** Ohne eigene Adresse fragt rosdock den des Systems, auf dem es läuft. Docker gibt seinem Container die DNS-Server des Hosts, und die kommen meist von deinem Router. Stattdessen oder zusätzlich kannst du bis zu fünf eintragen, jeden mit einem Namen für die Anzeige, etwa *Heimnetz* und *Öffentlich*:
  - eine IP-Adresse wie `192.168.1.1` oder `192.168.1.1:5353` (Port 53 über UDP, und über TCP, wenn die Antwort gekürzt ist),
  - DNS über TLS als `tls://dns.example.org` oder `tls://9.9.9.9` (Port 853, wenn du keinen anderen nennst),
  - DNS über HTTPS als `https://dns.example.org/dns-query` (dieser Pfad, wenn du keinen anderen nennst).

  Das Zertifikat bei DNS über TLS und HTTPS wird immer geprüft. Für ein Zertifikat deiner eigenen CA nennst du ihre Zertifikate (PEM) mit `ROSDOCK_NET_DNS_CHECK_CA_FILE`. DNS über HTTPS folgt keiner Weiterleitung. *Testen* fragt einen DNS-Server sofort nach einem Namen deiner Wahl, noch vor dem Speichern. Kein öffentlicher Dienst ist voreingestellt: Jeder DNS-Server, den du einträgst, sieht jeden Namen, den rosdock prüft.
- **Jeder DNS-Server** kann ein eigenes Ziel haben, das vor dem Ziel eines Namens gilt: Ein öffentlicher DNS-Server führt deine Namen oft zur Adresse deines Internetanschlusses, nicht zu der in deinem Heimnetz. Von Haus aus ergibt nur der erste DNS-Server Funde; bei den anderen ist der Schalter *Funde* aus, ihre Antworten werden nur gezeigt, und ein öffentlicher meldet einen Namen, den es nur im Heimnetz gibt, nicht als fehlend. Antworten die DNS-Server unterschiedlich, sagt das die Seite des Containers (*unterschiedliche Antworten, Split-DNS*); das ist kein Fund.
- **Wie oft:** von Haus aus jede Stunde, einstellbar von alle 5 Minuten bis alle 24 Stunden, über die Zeit verteilt; neue Namen fragt rosdock bald. *Jetzt prüfen* fragt sofort neu, höchstens einmal je Minute.
- **Womit verglichen wird:** mit dem Ziel aus dem Label, wenn es eins hat, sonst mit der Zieladresse aus den Einstellungen des Hosts (etwa der deines Reverse Proxys); ohne beides zählt nur, ob es eine Antwort gibt. Namen von Cloudflare Tunnel führen zu Cloudflare, nicht zu deinem Host: Bei ihnen zählt nur, ob es eine Antwort gibt.
- **Ergebnisse** stehen auf der Seite des Containers: *stimmt*, *fehlt*, *führt woanders hin*, *keine Antwort* oder *nicht geprüft* (Platzhalter wie `*.example.org` und andere Arten als A, AAAA und CNAME). Erst wenn ein DNS-Server mit eingeschalteten Funden zweimal hintereinander *fehlt* oder *führt woanders hin* antwortet, gibt es einen Fund: `dns.missing` oder `dns.other-target`. Bis dahin fragt rosdock nach 5 Minuten noch einmal, danach im üblichen Takt. Eine Runde ohne Antwort nimmt einen Fund nicht zurück. Einen DNS-Server, der zehnmal hintereinander nicht antwortet, lässt rosdock bis zur nächsten Runde in Ruhe. Die Ergebnisse liegen nur im Arbeitsspeicher.
- **Je Host:** In den Einstellungen eines Hosts kann die Prüfung dem globalen Schalter folgen oder nur für diesen Host an oder aus sein, und der Host kann einzelne DNS-Server auslassen. Gestoppte Container prüft rosdock nicht: Ihre Routen führen ohnehin nirgends hin, und dnsweaver löscht ihre Einträge. Die von Sablier schlafen gelegten prüft es schon, weil sie ohne Eintrag niemand weckt. Eine Route zählt bei dem Container, dessen Labels sie beschreiben, bei einer Route aus einer Datei bei ihrem Ziel auf dem Host, sonst beim Proxy.
- **Auch von den Agenten aus:** Mit *Auch von den Agenten aus prüfen* im selben Kasten, von Haus aus aus, fragt jeder Agent den DNS-Server seines eigenen Hosts nach den Namen aller Hosts an seinem Standort, so oft wie oben eingestellt (ein Host ohne Standort zählt als eigener Standort; weitere Agenten je Name stellst du auf der Seite *Domains* ein, siehe unten); *Jetzt prüfen* fragt auch sie. So siehst du, ob ein Name auch dort stimmt, wo deine Container laufen, etwa an einem zweiten Standort mit eigenem DNS-Server. Ein Agent fragt nur den DNS-Server, den `/etc/resolv.conf` in seinem Container nennt (in einem eigenen Docker-Netz ist das der DNS von Docker, der die Frage weitergibt); rosdock nennt ihm nie eine andere Adresse. Die Ergebnisse stehen als *Sicht von* und dem Host neben denen der DNS-Server. Sie werden nur gezeigt, außer du schaltest auch *Funde aus der Sicht der Agenten* ein: Dann wird aus einem Namen, der bei einem Agenten zweimal hintereinander fehlt oder woanders hinführt, `dns.missing-at-agent` oder `dns.other-target-at-agent`. Ein Agent fragt höchstens 500 Namen je Runde, 4 auf einmal, je 5 Sekunden. Ein Host mit älterem rosdock sagt das (*der Agent ist zu alt für diese Prüfung*), bis er aktualisiert ist. In den Einstellungen eines Hosts mit Agent folgt *DNS-Prüfung durch den Agenten* diesem Schalter oder ist nur für diesen Host an oder aus. Der Host, auf dem rosdock selbst läuft, hat keinen eigenen Agenten: Er fragt die oben eingestellten DNS-Server.

### Alle Domains auf einen Blick

Die Seite *Domains* (unter *Hosts*, Link oben in der Liste der Hosts) zeigt jeden Namen aller Hosts, nach dem die DNS-Prüfung fragt oder fragen würde: die Hostnamen der Routen, die Namen aus den Labels von dnsweaver und die von Hand eingetragenen. Zu jedem Namen stehen die Herkunft, der Container (oder *von Hand*), Host und Standort, wohin er führen soll, die Antwort jedes DNS-Servers und wie viele Agenten „stimmt“ sagen, mit den Hosts der Agenten, bei denen er fehlt oder woanders hinführt. Du kannst nach Text, Standort und Host filtern oder nur Namen mit Problem zeigen. Ist die Prüfung aus, stehen die Namen trotzdem da, nur ohne Antworten. Dieselbe Liste für einen einzelnen Host steht im Reiter *Domains* auf seiner Seite.

Mit dem Plus-Knopf (*Weitere Agenten wählen …*) an einem Namen wählst du Agenten, die ihn zusätzlich prüfen, etwa die eines anderen Standorts. So siehst du, was deren DNS-Server zu dem Namen sagen. Die Agenten am Standort des Hosts prüfen ihn ohnehin. Die Auswahl steht unter `dns_check.also_from` in `/_rosdock.yml`, je Änderung ein Commit. Nennt kein Host einen Namen mehr, steht seine Auswahl unten auf der Seite unter *Einstellungen ohne Domain*: Sie gilt wieder, wenn der Name zurückkommt, und *Entfernen* löscht sie.

## Beide zusammen

Von Haus aus löscht dnsweaver den DNS-Eintrag, wenn ein Container stoppt. Legt Sablier den Container schlafen, führt sein Name dann ins Leere, und niemand kann ihn mehr wecken. Setze bei dnsweaver `DNSWEAVER_CLEANUP_ON_STOP=false`, oder nimm einen DNS-Eintrag für die ganze Domain (`*.example.org`).
