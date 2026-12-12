package config

import "slices"

// This file is the single source of all ROSDOCK_* variables (prompt 4.4, rule 13).
// docs/configuration.md and docs/configuration.de.md are generated from it:
//
//	go test ./internal/config -run TestDocs -update
//
// A variable enters this list in the stage that uses it (architecture D-35).

// Names of the variables, for use with the typed getters of Config.
const (
	HTTPPort      = "ROSDOCK_HTTP_PORT"
	LogLevel      = "ROSDOCK_LOG_LEVEL"
	LogFormat     = "ROSDOCK_LOG_FORMAT"
	DockerHostURL = "ROSDOCK_DOCKER_HOST_URL"
)

// Areas is the fixed list of areas from prompt 4.4, rule 1. A new area needs a reason in
// docs/configuration.md.
var Areas = []string{
	"CORE", "HTTP", "AUTH", "AGENT", "DOCKER", "REPO", "SECRETS", "QUEUE", "AUDIT", "LOG",
	"UPDATE", "REGISTRY", "NET", "VIEW", "UI", "PROMETHEUS",
}

// Vars returns all variables in the order of the documentation, as a deep copy.
func Vars() []Var {
	out := make([]Var, len(vars))
	for i, v := range vars {
		v.Values = slices.Clone(v.Values)
		v.Schemes = slices.Clone(v.Schemes)
		out[i] = v
	}
	return out
}

var vars = []Var{
	{
		Name:     HTTPPort,
		Area:     "HTTP",
		Kind:     Int,
		Default:  "8080",
		Min:      1,
		Max:      65535,
		Programs: Server,
		DescEN:   "TCP port of the UI, the APIs, `/healthz` and the agent endpoints. Plain HTTP: TLS is done by the reverse proxy in front of rosdock.",
		DescDE:   "TCP-Port der Oberfläche, der APIs, von `/healthz` und der Agent-Endpunkte. Reines HTTP: TLS macht der Reverse-Proxy vor rosdock.",
	},
	{
		Name:     LogLevel,
		Area:     "LOG",
		Kind:     Enum,
		Default:  "warn",
		Values:   []string{"error", "warn", "info", "debug"},
		Programs: Server | Agent,
		DescEN:   "Lowest level written to the console. `warn` prints one start line and then only warnings and errors. `debug` follows every step and is shown in the start line, so that it does not stay on by accident.",
		DescDE:   "Niedrigste Stufe, die auf der Konsole erscheint. `warn` schreibt eine Startzeile und danach nur Warnungen und Fehler. `debug` zeigt jeden Schritt und steht in der Startzeile, damit es nicht aus Versehen an bleibt.",
	},
	{
		Name:     LogFormat,
		Area:     "LOG",
		Kind:     Enum,
		Default:  "text",
		Values:   []string{"text", "json"},
		Programs: Server | Agent,
		DescEN:   "Format of the console lines: `text` (key=value) or `json` (one object per line).",
		DescDE:   "Format der Konsolenzeilen: `text` (Schlüssel=Wert) oder `json` (ein Objekt pro Zeile).",
	},
	{
		Name:     DockerHostURL,
		Area:     "DOCKER",
		Kind:     URL,
		Default:  "unix:///var/run/docker.sock",
		Schemes:  []string{"unix"},
		Programs: Agent,
		DescEN:   "Docker socket. Only local Unix sockets (`unix:///path`): rosdock never talks to Docker over the network.",
		DescDE:   "Docker-Socket. Nur lokale Unix-Sockets (`unix:///pfad`): rosdock spricht nie über das Netz mit Docker.",
	},
}
