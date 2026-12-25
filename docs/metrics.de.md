# Metriken

English version: [metrics.md](metrics.md).

rosdock misst, wie viel CPU, Arbeitsspeicher, Netz und Platte deine Container nutzen, und behält das für die letzten Tage (Abschnitt M1, D-174). Es ist für den schnellen Blick: Was war heute Nacht beschäftigt, welcher Container wächst, warum war ein Host langsam. **rosdock ist kein Ersatz für Prometheus.** Lange Verläufe und Alarme sind Sache von Prometheus und ähnlichen Werkzeugen.

> **Stand der Arbeit:** Die Werte stehen in der Hostliste und auf der Seite eines Hosts, eines Containers und eines Agenten; Schwellen ergeben Funde und werden in einem Formular oder in der `_rosdock.yml` eingestellt.

## Wo du die Werte siehst

- **Hostliste:** Die Spalten *CPU durch Container* und *Speicher durch Container* zeigen, was die Container jedes Hosts von all seinen CPUs und seinem Speicher nutzen, jetzt und als kleine Linie der letzten 24 Stunden. Sortiere danach, um die meistbelasteten Hosts oben zu sehen, oder wähle unter *Auslastung*, nur Hosts über 50 oder 80 % zu zeigen. Meldet ein Host seine CPUs oder seinen Speicher nicht, oder kamen eine Weile keine neuen Werte (drei Messtakte, mindestens 15 Minuten), steht statt des Anteils ein Strich, und der Hinweis sagt, warum.
- **Host:** Reiter *Auslastung*. Dort stehen CPU, Speicher, Lesen und Schreiben und Netz der Container, der Platz, den Docker belegt, und wie viele Container in welchem Zustand waren (läuft, unhealthy, startet neu, pausiert, schläft, gestoppt, mit Fehler beendet). Zugeklappt darunter steht, was rosdock selbst auf dem Host braucht.
- **Container:** Box *Auslastung* auf der Seite des Containers: CPU, Speicher mit seiner Grenze, Lesen und Schreiben, Netz und die Zahl der Prozesse. Die Linie ist das Mittel jedes Schritts, die Fläche darüber reicht bis zur Spitze. Ein Schritt ist 5 Minuten lang, in einem langen Zeitraum länger (10 Minuten bei 7 Tagen), damit ein Diagramm höchstens 1500 davon hat.
- **Agent:** Auf der Seite des Agenten stehen seine eigene CPU, sein Speicher, wie lange eine Messrunde dauert und wie viel Platz sein Puffer belegt.

Oben wählst du den Zeitraum: 1 Stunde, 24 Stunden, 7 Tage oder frei. Mit den Pfeilen gehst du einen Zeitraum früher oder später. Auf dem Handy wischst du über ein Diagramm, mit der Maus ziehst du einen Bereich auf. Solange der Zeitraum bis jetzt reicht, holt die Seite jede Minute die neuen Werte.

Wo nichts gemessen wurde, bleibt eine Lücke, und eine Marke unter der Achse zeigt sie. Das passiert zum Beispiel, wenn der Host nicht erreichbar war oder der Server nicht lief. Die Zustände zeigt rosdock für Zeiträume bis 31 Tage, weil sie für jede Minute gezählt sind. Ein Zeitraum ist höchstens ein Jahr lang; von einem längeren siehst du das letzte Jahr.

## Schwellen

Eine Schwelle macht aus einem Wert, der hoch bleibt, einen Fund, zum Beispiel aus einem Container nah an seiner Speichergrenze. Ohne Schwellen gibt es keine. Du stellst sie unter *Einstellungen → Schwellen der Metriken* für alle Hosts ein, auf der Seite eines Standorts für dessen Hosts oder in den Einstellungen eines Hosts (Zahnrad oben rechts auf seiner Seite) unter *Schwellen der Metriken*. Für jede Schwelle wählst du, was die Ebene darüber festlegt (*Wie für alle Hosts*, *Wie am Standort …* oder *Nicht festgelegt*, wo nichts festgelegt ist), *Eigene Grenzen* mit einer Warnung, einem Fehler oder beidem, oder *Aus*. Speichern macht einen Commit in der `_rosdock.yml`, wo du sie auch von Hand schreiben kannst:

```yaml
metrics:
  threshold_minutes: 5        # wie lange ein Wert darüber bleiben muss, standardmäßig 5 Minuten
  thresholds:
    container_memory_percent_of_limit: { warning: 90, error: 98 }
    containers_memory_percent_of_host: { warning: 80, error: 90 }
    host_cpu_percent: { warning: 85, error: 95 }
    docker_disk_bytes: { warning: 200GB }
    docker_disk_growth_per_day_bytes: { warning: 20GB }
```

- **Speicher eines Containers an seiner Grenze:** das Mittel je 5 Minuten als Anteil an der Grenze des Containers. Ein Container ohne eigene Grenze wird nicht geprüft.
- **Speicher und CPU durch Container:** was alle Container des Hosts zusammen nutzen, von seinem Speicher und von allen CPUs. Weil Docker die CPU des ganzen Hosts nicht nennt, ist auch `host_cpu_percent` die CPU durch Container.
- **Platz von Docker:** Images, Container, Volumes und Build-Cache zusammen, etwa 200GB, immer mit der Einheit (GB sind Potenzen von 1000, wie Docker sie zeigt; GiB Potenzen von 1024).
- **Wachstum eines Tages:** um wie viel dieser Platz gegenüber 24 Stunden davor gewachsen ist. Weil rosdock den freien Platz der Platte nicht kennt, ist das die beste Warnung, bevor eine Platte vollläuft. Es braucht einen Wert von einem Tag davor und beginnt deshalb einen Tag, nachdem ein Host dazukam.

Ein Fund kommt erst, wenn **jeder** Wert der letzten Minuten über der Grenze liegt, ohne Lücke (länger als eineinhalb Messtakte und 10 Sekunden kein Wert; bei einem Container ist der Takt sein Fenster von 5 Minuten), damit eine kurze Spitze nicht zählt; das Wachstum vergleicht zwei Werte und braucht keine Minuten. Ein Fund, der schon da ist, bleibt nach einer Lücke, etwa wenn der Host kurz offline war, solange die Werte seitdem über der Grenze liegen; ein Wert, der noch nicht bekannt ist, wie der Platz von Docker in den ersten Minuten nach einem Neustart des Agenten, zählt dabei als Lücke. Der Fund geht, wenn ein Wert wieder darunter liegt oder der Host eine Weile keine neuen bekannten Werte geschickt hat (drei Messtakte, mindestens 15 Minuten). Der Fehler geht vor der Warnung. Jede Schwelle kommt von der genauesten Stelle, die sie schreibt: dem Host, dann seinem Standort, dann der Datei für alle Hosts; `{}` schaltet sie dort ab. Die Schlüssel im Einzelnen stehen in [repository.de.md](repository.de.md#schwellen-der-metriken-m1), die Funde in [findings.de.md](findings.de.md#schwellen-der-metriken). Alarme, die dich nachts wecken, sind Sache von Prometheus und Alertmanager, nicht von rosdock.

## Woher die Werte kommen

Nur aus der Docker-API, die rosdock ohnehin liest. Kein Zugriff auf `/proc` oder `/sys`, keine zusätzlichen Einbindungen, kein `privileged`, keine Programme auf dem Host.

Einmal je Takt (standardmäßig alle 60 Sekunden) fragt der Agent Docker nach den Zählern jedes laufenden Containers (`stats`, einmalig, nicht als Stream). Aus zwei Runden rechnet er aus, was dazwischen passiert ist. Ein Wert ist also das Mittel über die ganze Minute, nicht ein Schnappschuss einer Sekunde.

### Was gemessen wird

| Für | Wert | Wie |
|---|---|---|
| Container | CPU | in Tausendstel einer CPU: 1500 heißt anderthalb CPUs beschäftigt |
| Container | Arbeitsspeicher mit Grenze | ohne den Seiten-Cache, dieselbe Zahl wie bei `docker stats`; ein Container ohne eigene Grenze zeigt keine |
| Container | Netz empfangen und gesendet | über alle seine Netze, je Sekunde |
| Container | Platte gelesen und geschrieben | je Sekunde, so summiert wie bei `docker stats` |
| Container | Prozesse | die meisten gesehenen |
| Host | CPU durch Container | die Summe der Container als Anteil an allen CPUs |
| Host | Speicher durch Container | die Summe der Container als Anteil am Speicher des Hosts |
| Host | Netz und Platte durch Container | die Summen der Container |
| Host | Platz, den Docker belegt | Images, Container, Volumes, Build-Cache, aus `system/df` von Docker |
| Agent | eigene CPU und eigener Speicher, Dauer einer Runde, Größe seines Puffers | aus dem eigenen Prozess |
| Host | wie viele Container in welchem Zustand sind: läuft, ungesund, startet neu, pausiert, schläft (Sablier startet sie bei Bedarf), gestoppt, mit Fehler beendet | vom Server jede Minute gezählt aus dem, was der Host zuletzt gemeldet hat; solange der Host nicht erreichbar ist, bleibt es eine Lücke |

Die Werte eines Containers werden als **Mittel und Maximum je 5 Minuten** behalten, die des Hosts jede Minute.

### Was nicht gemessen wird

Die Docker-API liefert das nicht, darum zeigt rosdock es nicht und schätzt es auch nicht:

- **Die CPU des ganzen Hosts.** Docker nennt nur die CPU-Zeit der Container. Was sonst auf dem Host läuft (das System, eine Sicherung, eine VM), steckt nicht darin. Darum heißt es immer *CPU durch Container*.
- Freier Arbeitsspeicher, Swap und Last des Hosts.
- **Freier Plattenplatz.** rosdock kann nicht vor einer vollen Platte warnen. Das Wachstum des Platzes, den Docker belegt, ist der beste Hinweis, den es hat.
- Netz je Schnittstelle des Hosts, Temperaturen, Zeit seit dem letzten Neustart.

Dafür betreibst du ein Werkzeug wie [node_exporter](https://github.com/prometheus/node_exporter) neben rosdock. rosdock fragt solche Werkzeuge nicht selbst ab.

## Wenn der Server nicht erreichbar ist

Der Agent misst weiter und hält die Werte auf seiner Platte, in `metrics/` seines Datenordners. Antwortet der Server wieder, schickt er die neuesten Werte sofort, damit die Diagramme gleich wieder aktuell sind, und den Rückstand gedrosselt dahinter, die ältesten zuerst, etwa 1 MiB auf einmal: bei wenigen Hosts alle zwei Sekunden, wenn viele Hosts gleichzeitig nachliefern seltener, jeder mindestens einmal je Minute. Was der Server schon hat, übergeht er; Werte, die älter sind als seine Aufbewahrung, behält er nicht. Lücken bleiben in den Diagrammen Lücken: rosdock zieht nie eine Linie über eine Zeit, die es nicht kennt.

- **Wie lange:** so lange, wie der Server sagt (`ROSDOCK_CORE_METRICS_BUFFER_HOURS`, standardmäßig 24 Stunden, höchstens die Aufbewahrung). Der Agent merkt sich den letzten Wert und nutzt ihn nach einem Neustart, auch bevor er den Server erreicht.
- **Wie viel:** höchstens **64 MiB**, eine feste Grenze, die die Platte des Hosts schützt. Ist sie voll, gehen die ältesten Werte zuerst.

Wie weit 64 MiB reichen:

| Container auf dem Host | Puffer je Tag | 64 MiB reichen |
|---|---|---|
| 30 | etwa 3,4 MiB | etwa 19 Tage |
| 100 | etwa 10 MiB | etwa 6 Tage |
| 400 | etwa 38 MiB | etwa 1,7 Tage |

Mit den standardmäßigen 24 Stunden spielt die Grenze also erst auf Hosts mit mehreren hundert Containern eine Rolle.

## Platz auf dem Server

Der Server behält die Werte `ROSDOCK_CORE_METRICS_RETENTION_DAYS` Tage lang (standardmäßig 7), in seiner Datenbank, eine Tabelle je Tag für die Hosts und eine für die Container (`metrics_host_JJJJMMTT`, `metrics_container_JJJJMMTT`, Tage in UTC). Jede Stunde löscht er die Tage hinter der Aufbewahrung als ganze Tabellen; das geht schnell, egal wie viel darin steht. Seinen eigenen Host misst er wie ein Agent, ohne Puffer. Eine Schätzung für **1000 Agenten mit je 30 Containern** (der Lasttest misst sie nach und berichtigt sie):

| | Zeilen | Platz |
|---|---|---|
| Werte der Hosts, eine Zeile je Minute | 1,44 Millionen am Tag | etwa 190 MB am Tag |
| Werte der Container, eine Zeile je 5 Minuten | 8,6 Millionen am Tag | etwa 860 MB am Tag |
| Zusammen, 7 Tage | | **etwa 7 GB** |

Das sind etwa 17 Zeilen der Hosts und 100 der Container je Sekunde, in Paketen geschrieben.
