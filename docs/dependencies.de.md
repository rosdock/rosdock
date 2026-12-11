# Abhängigkeiten

*English: [dependencies.md](dependencies.md)*

Jede Abhängigkeit braucht einen Grund (Auftrag 4.3): wofür, warum die Standardbibliothek von Go nicht reicht, und ihre Lizenz. Bibliotheken dürfen nur Lizenzen haben, die mit MIT vereinbar sind und rosdock nicht unter eine andere Lizenz zwingen: MIT, BSD-2-Clause, BSD-3-Clause, Apache-2.0, ISC, 0BSD, Unlicense, MPL-2.0 (nur unveränderte Dateien). Die CI prüft das mit `go-licenses`. Programme in den Images werden nur aufgerufen, nie eingebunden; dort sind auch Copyleft-Lizenzen erlaubt.

Die vollständige, erzeugte Liste mit Versionen ist `THIRD_PARTY_LICENSES` (im Repo und in jedem Image).

## Go-Bibliotheken

| Modul | Wofür | Warum nicht die Standardbibliothek | Lizenz | Seit |
|---|---|---|---|---|
| `go.yaml.in/yaml/v4` | `internal/yamlx`: YAML lesen (Compose-Dateien, `_rosdock.yml`) mit Grenzen | Go hat keinen YAML-Parser. Es ist die Bibliothek, die `compose-go` nutzt, also liest rosdock YAML genau wie Compose; eine YAML-Bibliothek statt zwei | Apache-2.0 (mit Teilen unter MIT) | A1 |
