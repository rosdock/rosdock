package config

import (
	"crypto/x509"
	"encoding/base32"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/textproto"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/rosdock/rosdock/internal/names"
	"github.com/rosdock/rosdock/internal/passhash"
	"github.com/rosdock/rosdock/internal/protocol"
)

// This file is the single source of all ROSDOCK_* variables (prompt 4.4, rule 13).
// docs/configuration.md and docs/configuration.de.md are generated from it:
//
//	go test ./internal/config -run TestDocs -update
//
// A variable enters this list in the stage that uses it (architecture D-35).

// Names of the variables, for use with the typed getters of Config.
const (
	CoreDataDir           = "ROSDOCK_CORE_DATA_DIR"
	CoreHostName          = "ROSDOCK_CORE_HOST_NAME"
	CoreCollectInterval   = "ROSDOCK_CORE_COLLECT_INTERVAL_SECONDS"
	CoreDiskUsageInterval = "ROSDOCK_CORE_DISK_USAGE_INTERVAL_SECONDS"
	CoreMetricsRetention  = "ROSDOCK_CORE_METRICS_RETENTION_DAYS"
	CoreMetricsInterval   = "ROSDOCK_CORE_METRICS_INTERVAL_SECONDS"
	CoreMetricsBuffer     = "ROSDOCK_CORE_METRICS_BUFFER_HOURS"
	HTTPPort              = "ROSDOCK_HTTP_PORT"
	HTTPAgentPort         = "ROSDOCK_HTTP_AGENT_PORT"
	HTTPUIURL             = "ROSDOCK_HTTP_UI_URL"
	HTTPTrustedProxyCIDRs = "ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS"
	AuthMode              = "ROSDOCK_AUTH_MODE"
	AuthPassword          = "ROSDOCK_AUTH_PASSWORD"      // #nosec G101 -- the name of a variable, not its value
	AuthPasswordHash      = "ROSDOCK_AUTH_PASSWORD_HASH" // #nosec G101 -- the name of a variable, not its value
	AuthTOTPSecret        = "ROSDOCK_AUTH_TOTP_SECRET"   // #nosec G101 -- the name of a variable, not its value
	AuthProxyUserHeader   = "ROSDOCK_AUTH_PROXY_USER_HEADER"
	AuthProxyLogoutURL    = "ROSDOCK_AUTH_PROXY_LOGOUT_URL"
	AuthSessionIdleHours  = "ROSDOCK_AUTH_SESSION_IDLE_HOURS"
	AgentServerURLs       = "ROSDOCK_AGENT_SERVER_URLS"
	AgentServerCAFile     = "ROSDOCK_AGENT_SERVER_CA_FILE"
	AgentInviteToken      = "ROSDOCK_AGENT_INVITE_TOKEN" // #nosec G101 -- the name of a variable, not its value
	AgentInsecureHTTP     = "ROSDOCK_AGENT_INSECURE_HTTP_ENABLED"
	AgentInsecureTLS      = "ROSDOCK_AGENT_INSECURE_TLS_ENABLED"
	AgentPollTimeout      = "ROSDOCK_AGENT_POLL_TIMEOUT_SECONDS"
	AgentStaleAfter       = "ROSDOCK_AGENT_STALE_AFTER_SECONDS"
	AgentDeadAfter        = "ROSDOCK_AGENT_DEAD_AFTER_SECONDS"
	DockerHostURL         = "ROSDOCK_DOCKER_HOST_URL"
	DockerStacksDir       = "ROSDOCK_DOCKER_STACKS_DIR"
	RepoRemoteURL         = "ROSDOCK_REPO_REMOTE_URL"
	RepoRemoteToken       = "ROSDOCK_REPO_REMOTE_TOKEN" // #nosec G101 -- the name of a variable, not its value
	RepoRemoteUser        = "ROSDOCK_REPO_REMOTE_USER"
	RepoRemoteCAFile      = "ROSDOCK_REPO_REMOTE_CA_FILE"
	NetDNSCheckCAFile     = "ROSDOCK_NET_DNS_CHECK_CA_FILE"
	RepoBranch            = "ROSDOCK_REPO_BRANCH"
	RepoPollInterval      = "ROSDOCK_REPO_POLL_INTERVAL_MINUTES"
	RepoCommitLanguage    = "ROSDOCK_REPO_COMMIT_LANGUAGE"
	SecretsRepoMode       = "ROSDOCK_SECRETS_REPO_MODE" // #nosec G101 -- the name of a variable, not its value
	SecretsAgeKey         = "ROSDOCK_SECRETS_AGE_KEY"   // #nosec G101 -- the name of a variable, not its value
	AuditRetentionDays    = "ROSDOCK_AUDIT_RETENTION_DAYS"
	LogLevel              = "ROSDOCK_LOG_LEVEL"
	LogFormat             = "ROSDOCK_LOG_FORMAT"
	UIDefaultLanguage     = "ROSDOCK_UI_DEFAULT_LANGUAGE"
	UIDefaultTimezoneMode = "ROSDOCK_UI_DEFAULT_TIMEZONE_MODE"
)

// The values of ROSDOCK_AUTH_MODE (prompt 5.2).
const (
	ModePassword = "password"
	ModeProxy    = "proxy"
)

// MinPasswordChars is the shortest password rosdock accepts (prompt 5.2).
const MinPasswordChars = 16

// MinTOTPSecretBytes is the shortest TOTP secret rosdock accepts: 160 bits (prompt 5.2).
const MinTOTPSecretBytes = 20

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
		Name:     CoreDataDir,
		Area:     "CORE",
		Kind:     Dir,
		Default:  "/data",
		Programs: Server | Agent,
		DescEN:   "Data directory. Server: database, repository, keys and job logs. Agent: its key, its name and the pinned server key; use a named volume, never a directory inside the stacks directory. Mount a volume here. rosdock creates its files with mode 0600 and refuses a directory that others may write to.",
		DescDE:   "Datenordner. Server: Datenbank, Repo, Schlüssel und Job-Logs. Agent: sein Schlüssel, sein Name und der festgehaltene Schlüssel des Servers; ein benanntes Volume nehmen, nie einen Ordner im Stack-Ordner. Hier ein Volume einhängen. rosdock legt seine Dateien mit Modus 0600 an und lehnt einen Ordner ab, in den andere schreiben dürfen.",
	},
	{
		Name:     CoreHostName,
		Area:     "CORE",
		Kind:     String,
		Required: true,
		Check:    checkHostName,
		Programs: Server,
		DescEN:   "Name of the server's own host, a lowercase DNS name such as `rosdock.example.org`. The server shows and manages it like an agent; no agent can have this name.",
		DescDE:   "Name des eigenen Hosts des Servers, ein DNS-Name in Kleinbuchstaben wie `rosdock.example.org`. Der Server zeigt und verwaltet ihn wie einen Agenten; kein Agent kann diesen Namen bekommen.",
	},
	{
		Name:     CoreCollectInterval,
		Area:     "CORE",
		Kind:     Int,
		Default:  "30",
		Min:      5,
		Max:      3600,
		Programs: Server,
		DescEN:   "How often every agent, and the server for its own host, reads containers, networks, volumes and images from Docker. Changes that Docker reports as events are sent at once in addition. The server gives the value to the agents.",
		DescDE:   "Wie oft jeder Agent, und der Server für seinen eigenen Host, Container, Netze, Volumes und Images aus Docker liest. Änderungen, die Docker als Ereignis meldet, gehen zusätzlich sofort raus. Der Server gibt den Wert an die Agenten weiter.",
	},
	{
		Name:     CoreDiskUsageInterval,
		Area:     "CORE",
		Kind:     Int,
		Default:  "3600",
		Min:      60,
		Max:      604800,
		Programs: Server,
		DescEN:   "How often the sizes of volumes and images are read (Docker's `system/df`). This call is costly on hosts with many volumes. The server gives the value to the agents.",
		DescDE:   "Wie oft die Größen von Volumes und Images gelesen werden (`system/df` von Docker). Dieser Aufruf ist auf Hosts mit vielen Volumes teuer. Der Server gibt den Wert an die Agenten weiter.",
	},
	{
		Name:     CoreMetricsRetention,
		Area:     "CORE",
		Kind:     Int,
		Default:  "7",
		Min:      1,
		Max:      3650,
		Programs: Server,
		DescEN:   "Days the server keeps the metrics and the history of container starts and stops. Old days go as a whole.",
		DescDE:   "Tage, die der Server die Metriken und den Verlauf der Starts und Stopps von Containern behält. Alte Tage gehen als Ganzes.",
	},
	{
		Name:     CoreMetricsInterval,
		Area:     "CORE",
		Kind:     Int,
		Default:  "60",
		Min:      10,
		Max:      3600,
		Programs: Server,
		DescEN:   "How often every agent, and the server for its own host, measures CPU, memory, network and disk of the containers (Docker's `stats`). The values of the containers are kept as the mean and maximum of 5 minutes. The server gives the value to the agents.",
		DescDE:   "Wie oft jeder Agent, und der Server für seinen eigenen Host, CPU, Speicher, Netz und Platte der Container misst (`stats` von Docker). Die Werte der Container werden als Mittel und Maximum von 5 Minuten behalten. Der Server gibt den Wert an die Agenten weiter.",
	},
	{
		Name:     CoreMetricsBuffer,
		Area:     "CORE",
		Kind:     Int,
		Default:  "24",
		Min:      1,
		Max:      87600,
		Programs: Server,
		DescEN:   "Hours an agent keeps its measured values on its own disk while it cannot reach the server; it sends them later, oldest first. At most the days of ROSDOCK_CORE_METRICS_RETENTION_DAYS. The buffer of an agent never grows past 64 MiB. The server gives the value to the agents.",
		DescDE:   "Stunden, die ein Agent seine Messwerte auf seiner eigenen Platte behält, solange er den Server nicht erreicht; er schickt sie später nach, die ältesten zuerst. Höchstens die Tage aus ROSDOCK_CORE_METRICS_RETENTION_DAYS. Der Puffer eines Agenten wird nie größer als 64 MiB. Der Server gibt den Wert an die Agenten weiter.",
	},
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
		Name:     HTTPAgentPort,
		Area:     "HTTP",
		Kind:     Int,
		Default:  "0",
		Min:      0,
		Max:      65535,
		Programs: Server,
		DescEN:   "Optional second TCP port that serves only the agent endpoints `/agent/v1/` and nothing else, under every host name. Point agent-only addresses of the reverse proxy here (VPN names, LAN addresses). `0` switches it off.",
		DescDE:   "Optionaler zweiter TCP-Port, der nur die Agent-Endpunkte `/agent/v1/` bedient und sonst nichts, unter jedem Hostnamen. Adressen des Reverse-Proxys nur für Agenten hierher leiten (VPN-Namen, LAN-Adressen). `0` schaltet ihn aus.",
	},
	{
		Name:     HTTPUIURL,
		Area:     "HTTP",
		Kind:     URL,
		Required: true,
		Schemes:  []string{"https", "http"},
		Check:    checkUIURL,
		Programs: Server,
		DescEN:   "Address of the UI as the browser sees it, for example `https://rosdock.example.com`. The UI port answers only requests for this host name (except `/healthz` and the agent endpoints), and the browser's `Origin` must match it. `http://` only for `localhost` and loopback addresses.",
		DescDE:   "Adresse der Oberfläche, wie der Browser sie sieht, z. B. `https://rosdock.example.com`. Der UI-Port beantwortet nur Anfragen für diesen Hostnamen (außer `/healthz` und den Agent-Endpunkten), und `Origin` des Browsers muss dazu passen. `http://` nur für `localhost` und Loopback-Adressen.",
	},
	{
		Name:     HTTPTrustedProxyCIDRs,
		Area:     "HTTP",
		Kind:     CIDRList,
		Programs: Server,
		DescEN:   "Addresses of the reverse proxy or login proxy in front of rosdock, comma-separated (`172.18.0.5` or `172.18.0.0/16`). Only from these addresses rosdock reads `X-Forwarded-For` for the client address and, in mode `proxy`, the user header. Required in mode `proxy`. Use the proxy's single address: anything else in a wider range can set these headers too.",
		DescDE:   "Adressen des Reverse-Proxys oder Login-Proxys vor rosdock, durch Komma getrennt (`172.18.0.5` oder `172.18.0.0/16`). Nur von diesen Adressen liest rosdock `X-Forwarded-For` für die Adresse des Clients und im Modus `proxy` die Kopfzeile mit dem Benutzernamen. Pflicht im Modus `proxy`. Am besten die einzelne Adresse des Proxys: Alles andere in einem weiteren Bereich kann diese Kopfzeilen ebenfalls setzen.",
	},
	{
		Name:     AuthMode,
		Area:     "AUTH",
		Kind:     Enum,
		Default:  ModePassword,
		Values:   []string{ModePassword, ModeProxy},
		Programs: Server,
		DescEN:   "How users log in: `password` (rosdock's own login with one password and optional TOTP) or `proxy` (a login proxy such as Authentik, Authelia or oauth2-proxy in front of rosdock passes the user name in a header).",
		DescDE:   "Wie man sich anmeldet: `password` (eigene Anmeldung von rosdock mit einem Passwort und optional TOTP) oder `proxy` (ein Login-Proxy wie Authentik, Authelia oder oauth2-proxy vor rosdock reicht den Benutzernamen in einer Kopfzeile weiter).",
	},
	{
		Name:     AuthPassword,
		Area:     "AUTH",
		Kind:     String,
		Secret:   true,
		Check:    checkPassword,
		Programs: Server,
		DescEN:   "The login password, at least 16 characters. rosdock hashes it at start and keeps only the hash. Set exactly one of this and `ROSDOCK_AUTH_PASSWORD_HASH`. Mode `password` only; in mode `proxy` the login proxy protects rosdock (D-111).",
		DescDE:   "Das Passwort für die Anmeldung, mindestens 16 Zeichen. rosdock bildet beim Start den Hash und behält nur ihn. Genau eines von dieser und `ROSDOCK_AUTH_PASSWORD_HASH` setzen. Nur im Modus `password`; im Modus `proxy` schützt der Login-Proxy rosdock (D-111).",
	},
	{
		Name:     AuthPasswordHash,
		Area:     "AUTH",
		Kind:     String,
		Secret:   true,
		Check:    checkPasswordHash,
		Programs: Server,
		DescEN:   "Hash of the login password instead of the password itself: argon2id or bcrypt, created with `rosdock-server password-hash`.",
		DescDE:   "Hash des Passworts statt des Passworts selbst: argon2id oder bcrypt, erzeugt mit `rosdock-server password-hash`.",
	},
	{
		Name:     AuthTOTPSecret,
		Area:     "AUTH",
		Kind:     String,
		Secret:   true,
		Check:    checkTOTPSecret,
		Programs: Server,
		DescEN:   "TOTP secret (Base32, at least 160 bits), created with `rosdock-server totp-secret`. If set, login and reconfirmation also need a one-time code. Strongly recommended. Mode `password` only; in mode `proxy` the second factor belongs to the login proxy (D-111).",
		DescDE:   "TOTP-Geheimnis (Base32, mindestens 160 Bit), erzeugt mit `rosdock-server totp-secret`. Ist es gesetzt, brauchen Anmeldung und erneute Bestätigung zusätzlich einen Einmal-Code. Dringend empfohlen. Nur im Modus `password`; im Modus `proxy` gehört der zweite Faktor zum Login-Proxy (D-111).",
	},
	{
		Name:     AuthProxyUserHeader,
		Area:     "AUTH",
		Kind:     String,
		Check:    checkHeaderName,
		Programs: Server,
		DescEN:   "Header in which the login proxy passes the user name, for example `X-authentik-username` (Authentik) or `Remote-User` (Authelia). Required in mode `proxy`, no default. A request without it gets 403.",
		DescDE:   "Kopfzeile, in der der Login-Proxy den Benutzernamen weiterreicht, z. B. `X-authentik-username` (Authentik) oder `Remote-User` (Authelia). Pflicht im Modus `proxy`, ohne Standardwert. Eine Anfrage ohne sie bekommt 403.",
	},
	{
		Name:     AuthProxyLogoutURL,
		Area:     "AUTH",
		Kind:     URL,
		Schemes:  []string{"https", "http"},
		Check:    checkLogoutURL,
		Programs: Server,
		DescEN:   "Sign-out address of the login proxy, for example `https://rosdock.example.com/outpost.goauthentik.io/sign_out` (Authentik), `https://rosdock.example.com/oauth2/sign_out` (oauth2-proxy) or `https://auth.example.com/logout` (Authelia). `http://` only for `localhost`. Mode `proxy` only. If set, the UI shows a sign-out button: it ends the session in rosdock, then opens this address. Without it there is no button (D-111).",
		DescDE:   "Abmelde-Adresse des Login-Proxys, z. B. `https://rosdock.example.com/outpost.goauthentik.io/sign_out` (Authentik), `https://rosdock.example.com/oauth2/sign_out` (oauth2-proxy) oder `https://auth.example.com/logout` (Authelia). `http://` nur für `localhost`. Nur im Modus `proxy`. Ist sie gesetzt, zeigt die Oberfläche einen Knopf zum Abmelden: Er beendet die Sitzung in rosdock und öffnet danach diese Adresse. Ohne sie gibt es keinen Knopf (D-111).",
	},
	{
		Name:     AuthSessionIdleHours,
		Area:     "AUTH",
		Kind:     Int,
		Default:  "12",
		Min:      1,
		Max:      720,
		Programs: Server,
		DescEN:   "A session ends after this many hours without activity. Shorter is safer: a stolen session cookie can reveal hidden values and open a shell without reconfirmation.",
		DescDE:   "Eine Sitzung endet nach so vielen Stunden ohne Aktivität. Kürzer ist sicherer: Mit einem gestohlenen Sitzungs-Cookie lassen sich verdeckte Werte aufdecken und eine Shell öffnen, ohne erneute Bestätigung.",
	},
	{
		Name:     AgentServerURLs,
		Area:     "AGENT",
		Kind:     URLList,
		Schemes:  []string{"https", "http"},
		Check:    checkServerURLs,
		Programs: Server | Agent,
		DescEN:   "Addresses of the server, comma-separated, the preferred one first. Agent: required; it uses the first address that works and goes back to an earlier one when it works again. Server: the list that goes into new invites; without it, `ROSDOCK_HTTP_UI_URL`. `http://` only with `ROSDOCK_AGENT_INSECURE_HTTP_ENABLED`.",
		DescDE:   "Adressen des Servers, durch Komma getrennt, die bevorzugte zuerst. Agent: Pflicht; er nimmt die erste Adresse, die funktioniert, und geht zu einer früheren zurück, sobald sie wieder geht. Server: die Liste für neue Einladungen; ohne Angabe `ROSDOCK_HTTP_UI_URL`. `http://` nur mit `ROSDOCK_AGENT_INSECURE_HTTP_ENABLED`.",
	},
	{
		Name:      AgentServerCAFile,
		Area:      "AGENT",
		Kind:      File,
		CheckFile: checkPEMCerts,
		Programs:  Agent,
		DescEN:    "Certificates of a private CA (PEM) that the agent accepts for the server's addresses, in addition to the public ones. The cleaner way for addresses such as `https://192.168.88.1` than switching the check off.",
		DescDE:    "Zertifikate einer eigenen CA (PEM), die der Agent für die Adressen des Servers zusätzlich zu den öffentlichen annimmt. Der sauberere Weg für Adressen wie `https://192.168.88.1`, als die Prüfung abzuschalten.",
	},
	{
		Name:          AgentInviteToken,
		Area:          "AGENT",
		Kind:          String,
		Secret:        true,
		FileMayVanish: true,
		Check:         checkInviteToken,
		Programs:      Agent,
		DescEN:        "Invite token from the server (`rdi1.…`), only for the first start. Once the agent is enrolled it is no longer used: delete the file and remove the variable; while it is set, the agent warns at start. A missing file is no error then.",
		DescDE:        "Einladungs-Token vom Server (`rdi1.…`), nur für den ersten Start. Ist der Agent angemeldet, wird es nicht mehr gebraucht: Datei löschen und Variable entfernen; solange sie gesetzt ist, warnt der Agent beim Start. Eine fehlende Datei ist dann kein Fehler.",
	},
	{
		Name:     AgentInsecureHTTP,
		Area:     "AGENT",
		Kind:     Bool,
		Default:  "false",
		Programs: Agent,
		DescEN:   "Allow `http://` addresses of the server. Every message stays signed and encrypted, but anyone on the way sees paths, sizes and times. Only for tests; the agent warns at start and every hour.",
		DescDE:   "`http://`-Adressen des Servers erlauben. Jede Nachricht bleibt signiert und verschlüsselt, aber jeder auf dem Weg sieht Pfade, Größen und Zeiten. Nur für Tests; der Agent warnt beim Start und jede Stunde.",
	},
	{
		Name:     AgentInsecureTLS,
		Area:     "AGENT",
		Kind:     Bool,
		Default:  "false",
		Programs: Agent,
		DescEN:   "Do not check the certificate of the server's addresses, for example for a self-signed certificate at `https://192.168.88.1`. No protection depends on it: every message is signed and encrypted with the pinned server key. Anyone on the way sees paths, sizes and times and can block. The agent warns at start and every hour; `ROSDOCK_AGENT_SERVER_CA_FILE` is the cleaner way.",
		DescDE:   "Das Zertifikat der Adressen des Servers nicht prüfen, z. B. bei einem selbst signierten Zertifikat unter `https://192.168.88.1`. Kein Schutz hängt daran: Jede Nachricht ist mit dem festgehaltenen Schlüssel des Servers signiert und verschlüsselt. Wer auf dem Weg sitzt, sieht Pfade, Größen und Zeiten und kann blockieren. Der Agent warnt beim Start und jede Stunde; `ROSDOCK_AGENT_SERVER_CA_FILE` ist der sauberere Weg.",
	},
	{
		Name:     AgentPollTimeout,
		Area:     "AGENT",
		Kind:     Int,
		Default:  "55",
		Min:      10,
		Max:      300,
		Programs: Server,
		DescEN:   "How long the server holds an agent's long poll open when there is nothing to do. Keep it below the timeouts of proxies and NAT on the way; the server tells every agent the value.",
		DescDE:   "Wie lange der Server den Long-Poll eines Agenten offen hält, wenn nichts zu tun ist. Unter den Zeitlimits von Proxys und NAT auf dem Weg halten; der Server teilt jedem Agenten den Wert mit.",
	},
	{
		Name:     AgentStaleAfter,
		Area:     "AGENT",
		Kind:     Int,
		Default:  "120",
		Min:      30,
		Max:      86400,
		Programs: Server,
		DescEN:   "An agent without contact for this long counts as delayed. Must be longer than the poll timeout plus 15 seconds.",
		DescDE:   "Ein Agent ohne Kontakt seit so vielen Sekunden gilt als verzögert. Muss länger sein als die Wartezeit des Long-Polls plus 15 Sekunden.",
	},
	{
		Name:     AgentDeadAfter,
		Area:     "AGENT",
		Kind:     Int,
		Default:  "300",
		Min:      60,
		Max:      604800,
		Programs: Server,
		DescEN:   "An agent without contact for this long counts as unreachable: red, at the top of the overview and counted in the navigation. Also the grace period after a server start. Must be longer than `ROSDOCK_AGENT_STALE_AFTER_SECONDS`.",
		DescDE:   "Ein Agent ohne Kontakt seit so vielen Sekunden gilt als nicht erreichbar: rot, ganz oben in der Übersicht und in der Navigation gezählt. Zugleich die Schonfrist nach einem Start des Servers. Muss länger sein als `ROSDOCK_AGENT_STALE_AFTER_SECONDS`.",
	},
	{
		Name:     DockerHostURL,
		Area:     "DOCKER",
		Kind:     URL,
		Default:  "unix:///var/run/docker.sock",
		Schemes:  []string{"unix"},
		Programs: Server | Agent,
		DescEN:   "Docker socket. Only local Unix sockets (`unix:///path`): rosdock never talks to Docker over the network. The server reads its own host (`ROSDOCK_CORE_HOST_NAME`) through it.",
		DescDE:   "Docker-Socket. Nur lokale Unix-Sockets (`unix:///pfad`): rosdock spricht nie über das Netz mit Docker. Der Server liest darüber seinen eigenen Host (`ROSDOCK_CORE_HOST_NAME`).",
	},
	{
		Name:     DockerStacksDir,
		Area:     "DOCKER",
		Kind:     Dir,
		Default:  "/opt/docker",
		Programs: Server | Agent,
		DescEN:   "The folder of the host that holds your stacks, one folder with a Compose file for each, as `/opt/docker/<stack>/compose.yaml`. Mount it at the same path: `/opt/docker:/opt/docker`. rosdock shows the files there, compares them with its repository and deploys into it; mounted read-only (`:ro`) it does not deploy; without the mount it shows only what Docker tells. It must not contain the data directory, nor lie in it.",
		DescDE:   "Der Ordner des Hosts mit deinen Stacks, je Stack ein Ordner mit einer Compose-Datei, also `/opt/docker/<stack>/compose.yaml`. Unter demselben Pfad einbinden: `/opt/docker:/opt/docker`. rosdock zeigt die Dateien dort, vergleicht sie mit seinem Repo und rollt dorthin aus; nur lesbar eingebunden (`:ro`) rollt es nicht aus; ohne ihn zeigt es nur, was Docker weiß. Er darf den Datenordner nicht enthalten und nicht in ihm liegen.",
	},
	{
		Name:     RepoRemoteURL,
		Area:     "REPO",
		Kind:     URL,
		Schemes:  []string{"https"},
		Check:    checkRemoteURL,
		Programs: Server,
		DescEN:   "Optional Git remote of the repository, `https://` only, for example `https://git.example.org/ops/rosdock.git`. The server fetches from it and pushes to it; agents never talk to it. Needs a token: `ROSDOCK_REPO_REMOTE_TOKEN_FILE`, or `ROSDOCK_REPO_REMOTE_TOKEN`.",
		DescDE:   "Optionales Git-Remote des Repos, nur `https://`, z. B. `https://git.example.org/ops/rosdock.git`. Der Server holt von dort ab und schiebt dorthin; Agenten sprechen nie damit. Braucht ein Token: `ROSDOCK_REPO_REMOTE_TOKEN_FILE` oder `ROSDOCK_REPO_REMOTE_TOKEN`.",
	},
	{
		Name:     RepoRemoteToken,
		Area:     "REPO",
		Kind:     String,
		Secret:   true,
		Check:    checkToken,
		Programs: Server,
		DescEN:   "Access token for the Git remote with the right to read and write the repository. It reaches git only as a header of the one call, never in arguments, files or logs.",
		DescDE:   "Zugangs-Token für das Git-Remote mit dem Recht, das Repo zu lesen und zu schreiben. Es erreicht git nur als Kopfzeile des einen Aufrufs, nie in Argumenten, Dateien oder Logs.",
	},
	{
		Name:     RepoRemoteUser,
		Area:     "REPO",
		Kind:     String,
		Default:  "rosdock",
		Check:    checkRemoteUser,
		Programs: Server,
		DescEN:   "User name sent with the token. Most Git hosts ignore it for access tokens; GitLab deploy tokens need their own user name.",
		DescDE:   "Benutzername, der mit dem Token geschickt wird. Die meisten Git-Hosts ignorieren ihn bei Zugangs-Tokens; Deploy-Tokens von GitLab brauchen ihren eigenen Benutzernamen.",
	},
	{
		Name:      RepoRemoteCAFile,
		Area:      "REPO",
		Kind:      File,
		CheckFile: checkPEMCerts,
		Programs:  Server,
		DescEN:    "Certificates of a private CA (PEM) for a Git remote whose certificate no public CA issued. The certificate of the remote is always checked.",
		DescDE:    "Zertifikate einer eigenen CA (PEM) für ein Git-Remote, dessen Zertifikat keine öffentliche CA ausgestellt hat. Das Zertifikat des Remotes wird immer geprüft.",
	},
	{
		Name:     RepoBranch,
		Area:     "REPO",
		Kind:     String,
		Default:  "main",
		Check:    checkBranchName,
		Programs: Server,
		DescEN:   "Branch of the repository that rosdock works on. Only this branch is fetched from the remote.",
		DescDE:   "Branch des Repos, auf dem rosdock arbeitet. Nur dieser Branch wird vom Remote abgeholt.",
	},
	{
		Name:     RepoPollInterval,
		Area:     "REPO",
		Kind:     Int,
		Default:  "15",
		Min:      0,
		Max:      1440,
		Programs: Server,
		DescEN:   "Every this many minutes the server fetches changes from the remote; `0` only on demand (\"Fetch now\" in the UI) and before every commit. Changes from the remote, also revocations by deleting a key file there, take effect only after a fetch; actions in the UI and the API take effect at once.",
		DescDE:   "Alle so vielen Minuten holt der Server Änderungen vom Remote ab; `0` nur auf Anforderung („Jetzt abrufen“ in der Oberfläche) und vor jedem Commit. Änderungen aus dem Remote, auch Sperren durch Löschen einer Schlüsseldatei dort, wirken erst nach einem Abruf; Aktionen in der Oberfläche und der API wirken sofort.",
	},
	{
		Name:     RepoCommitLanguage,
		Area:     "REPO",
		Kind:     String,
		Default:  "en",
		Check:    checkLanguage,
		Programs: Server,
		DescEN:   "Language of the commit messages rosdock writes, from the same translation files as the UI, for example `de`.",
		DescDE:   "Sprache der Commit-Nachrichten, die rosdock schreibt, aus denselben Übersetzungsdateien wie die Oberfläche, z. B. `de`.",
	},
	{
		Name:     SecretsRepoMode,
		Area:     "SECRETS",
		Kind:     Enum,
		Default:  "encrypted",
		Values:   []string{"encrypted", "off", "plaintext"},
		Programs: Server,
		DescEN:   "How `.env` files are kept in the repository. `encrypted`: encrypted with sops and age, the names stay readable (recommended; set up under *Settings → Encryption*). `off`: rosdock does not put them into the repository, and so it does not deploy a stack whose `.env` is only on the host: rosdock passes Compose only the `.env` from the repository (`--env-file`), so the stack would get none of its variables. `plaintext`: readable for everybody who can read the repository; only for tests.",
		DescDE:   "Wie `.env`-Dateien im Repo liegen. `encrypted`: mit sops und age verschlüsselt, die Namen bleiben lesbar (empfohlen; einrichten unter *Einstellungen → Verschlüsselung*). `off`: rosdock legt sie nicht ins Repo und rollt darum keinen Stack aus, dessen `.env` nur auf dem Host liegt: rosdock gibt Compose nur die `.env` aus dem Repo (`--env-file`), der Stack bekäme also keine ihrer Variablen. `plaintext`: lesbar für alle, die das Repo lesen können; nur zum Testen.",
	},
	{
		Name:     SecretsAgeKey,
		Area:     "SECRETS",
		Kind:     String,
		Secret:   true,
		Check:    checkAgeKey,
		Programs: Server,
		DescEN:   "The age key that decrypts the `.env` files of the repository (`AGE-SECRET-KEY-PQ-1…`). Only needed to use a key of your own or to put it into a file of your choice. Without it, rosdock creates a key on the page *Settings → Encryption* and keeps it as `keys/age.key` in the data directory.",
		DescDE:   "Der age-Schlüssel, der die `.env`-Dateien des Repos entschlüsselt (`AGE-SECRET-KEY-PQ-1…`). Nur nötig für einen eigenen Schlüssel oder einen anderen Ablageort. Ohne ihn erzeugt rosdock einen Schlüssel auf der Seite *Einstellungen → Verschlüsselung* und legt ihn als `keys/age.key` in den Datenordner.",
	},
	{
		Name:     AuditRetentionDays,
		Area:     "AUDIT",
		Kind:     Int,
		Default:  "7",
		Min:      0,
		Max:      36500,
		Programs: Server,
		DescEN:   "Days the audit log keeps its entries; `0` keeps them forever. Old entries are removed at start and once a day. Ended jobs stay as long, those of the DNS check by the agents only one to two days. The Git history is not touched.",
		DescDE:   "Tage, die das Protokoll seine Einträge behält; `0` behält sie für immer. Alte Einträge werden beim Start und einmal am Tag entfernt. Beendete Aufträge bleiben ebenso lange, die der DNS-Prüfung durch die Agenten nur ein bis zwei Tage. Die Git-Historie bleibt unberührt.",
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
		Name:      NetDNSCheckCAFile,
		Area:      "NET",
		Kind:      File,
		CheckFile: checkPEMCerts,
		Programs:  Server,
		DescEN:    "Certificates of a private CA (PEM) for DNS servers of the DNS check that are asked over TLS or HTTPS with a certificate no public CA issued. Their certificate is always checked.",
		DescDE:    "Zertifikate einer eigenen CA (PEM) für DNS-Server der DNS-Prüfung, die über TLS oder HTTPS gefragt werden und deren Zertifikat keine öffentliche CA ausgestellt hat. Ihr Zertifikat wird immer geprüft.",
	},
	{
		Name:     UIDefaultLanguage,
		Area:     "UI",
		Kind:     String,
		Default:  "en",
		Check:    checkLanguage,
		Programs: Server,
		DescEN:   "Language of the UI when the browser asks for none that rosdock has. Each user can switch the language in the UI. The value must name a language file of the UI, such as `en` or `de`.",
		DescDE:   "Sprache der Oberfläche, wenn der Browser keine verlangt, die rosdock hat. Jeder kann die Sprache in der Oberfläche umschalten. Der Wert muss eine Sprachdatei der Oberfläche nennen, z. B. `en` oder `de`.",
	},
	{
		Name:     UIDefaultTimezoneMode,
		Area:     "UI",
		Kind:     Enum,
		Default:  "browser",
		Values:   []string{"browser", "server", "host"},
		Programs: Server,
		DescEN:   "Time zone in which the UI shows times, until someone chooses another one in the UI: `browser`, `server` (from `TZ`, UTC without it) or `host` (`timezone` in `_rosdock.yml`, else the UTC offset that Docker reports). Stored and sent is always UTC.",
		DescDE:   "Zeitzone, in der die Oberfläche Zeiten zeigt, bis jemand in der Oberfläche eine andere wählt: `browser`, `server` (aus `TZ`, ohne `TZ` UTC) oder `host` (`timezone` in `_rosdock.yml`, sonst die UTC-Abweichung, die Docker meldet). Gespeichert und übertragen wird immer UTC.",
	},
}

// checkUIURL allows only an origin: scheme, host and optional port. http only for loopback,
// because the session cookie is Secure and browsers send it over http only to localhost.
func checkUIURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("not a valid URL")
	}
	if u.Hostname() == "" {
		return errors.New("needs a host name, for example https://rosdock.example.com")
	}
	if (u.Path != "" && u.Path != "/") || u.RawPath != "" {
		return errors.New("must not contain a path: rosdock is served at the root of its host name")
	}
	if u.Scheme == "http" && !isLoopback(u.Hostname()) {
		return errors.New("http:// only for localhost; use https:// with the reverse proxy in front of rosdock")
	}
	return nil
}

// checkLogoutURL: the sign-out address of the login proxy needs a host name; http:// only
// for localhost, as for the UI (D-111).
func checkLogoutURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("not a valid URL")
	}
	if u.Hostname() == "" {
		return errors.New("needs a host name, for example https://auth.example.com/logout")
	}
	if u.Scheme == "http" && !isLoopback(u.Hostname()) {
		return errors.New("http:// only for localhost; use https://")
	}
	return nil
}

func isLoopback(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	a, err := netip.ParseAddr(host)
	return err == nil && a.IsLoopback()
}

func checkPassword(raw string) error {
	if utf8.RuneCountInString(raw) < MinPasswordChars {
		return errors.New("shorter than 16 characters")
	}
	if !utf8.ValidString(raw) {
		return errors.New("not valid UTF-8")
	}
	return nil
}

func checkPasswordHash(raw string) error {
	_, err := passhash.Parse(raw)
	return err
}

// NormalizeTOTPSecret removes spaces and padding and upper-cases a Base32 secret, so that
// the grouped form authenticator apps show is accepted too.
func NormalizeTOTPSecret(raw string) string {
	s := strings.ToUpper(strings.ReplaceAll(raw, " ", ""))
	return strings.TrimRight(s, "=")
}

// DecodeTOTPSecret returns the bytes of a TOTP secret.
func DecodeTOTPSecret(raw string) ([]byte, error) {
	b, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(NormalizeTOTPSecret(raw))
	if err != nil {
		return nil, errors.New("not valid Base32")
	}
	return b, nil
}

func checkTOTPSecret(raw string) error {
	b, err := DecodeTOTPSecret(raw)
	if err != nil {
		return err
	}
	if len(b) < MinTOTPSecretBytes {
		return errors.New("shorter than 160 bits; create one with rosdock-server totp-secret")
	}
	if len(b) > 128 {
		return errors.New("longer than 1024 bits")
	}
	return nil
}

// reservedHeaders are headers that cannot carry a user name: the HTTP machinery and the
// proxy headers rosdock reads itself.
var reservedHeaders = []string{
	"Authorization", "Connection", "Content-Length", "Content-Type", "Cookie", "Forwarded", "Host",
	"Origin", "Proxy-Authorization", "Referer", "Transfer-Encoding", "Upgrade", "User-Agent",
	"X-Csrf-Token", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-Ip",
}

var headerName = regexp.MustCompile(`^[A-Za-z0-9!#$%&'*+.^_|~-]{1,64}$`)

func checkHeaderName(raw string) error {
	if !headerName.MatchString(raw) {
		return errors.New("not a header name")
	}
	if slices.Contains(reservedHeaders, textproto.CanonicalMIMEHeaderKey(raw)) {
		return errors.New("this header cannot carry the user name; use the header your login proxy sets, for example Remote-User")
	}
	return nil
}

var languageTag = regexp.MustCompile(`^[a-z]{2,3}(-[A-Z]{2})?$`)

func checkLanguage(raw string) error {
	if !languageTag.MatchString(raw) {
		return errors.New("must be a language code such as en, de or pt-BR")
	}
	return nil
}

// HostOfURL returns the host of ROSDOCK_HTTP_UI_URL as it appears in a Host header: the
// port is left out when it is the default of the scheme.
func HostOfURL(raw string) (scheme, host string) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", ""
	}
	h, port := strings.ToLower(u.Hostname()), u.Port()
	if port == "" || (u.Scheme == "https" && port == "443") || (u.Scheme == "http" && port == "80") {
		if strings.Contains(h, ":") {
			return u.Scheme, "[" + h + "]"
		}
		return u.Scheme, h
	}
	return u.Scheme, net.JoinHostPort(h, port)
}

// checkHostName: a lowercase DNS name, and not the name the protocol uses for the server.
func checkHostName(raw string) error {
	if err := names.Agent(raw); err != nil {
		return errors.New("must be a lowercase DNS name such as rosdock.example.org")
	}
	if raw == protocol.ServerName {
		return fmt.Errorf("%q is reserved", protocol.ServerName)
	}
	return nil
}

// checkServerURLs allows only origins: scheme, host and optional port, no path.
func checkServerURLs(raw string) error {
	for _, item := range splitList(raw) {
		u, err := url.Parse(item)
		if err != nil || u.Hostname() == "" {
			return fmt.Errorf("%q needs a host name, for example https://rosdock.example.com", item)
		}
		if (u.Path != "" && u.Path != "/") || u.RawPath != "" {
			return fmt.Errorf("%q must not contain a path: the agent endpoints are at the root of the address", item)
		}
	}
	return nil
}

func checkRemoteURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return errors.New("needs a host name, for example https://git.example.org/ops/rosdock.git")
	}
	if strings.TrimPrefix(u.Path, "/") == "" {
		return errors.New("needs the path of the repository, for example /ops/rosdock.git")
	}
	if strings.ContainsAny(raw, " \t\n\"'\\") {
		return errors.New("must not contain spaces, quotes or backslashes")
	}
	return nil
}

// checkToken accepts printable ASCII without spaces, as access tokens of Git hosts are.
func checkToken(raw string) error {
	if len(raw) > 1024 {
		return errors.New("longer than 1024 characters")
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] <= ' ' || raw[i] > '~' {
			return errors.New("may contain only printable ASCII characters without spaces")
		}
	}
	return nil
}

func checkRemoteUser(raw string) error {
	if len(raw) > 128 || strings.ContainsAny(raw, ":\r\n") {
		return errors.New("at most 128 characters, no colon and no line break")
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] < ' ' || raw[i] > '~' {
			return errors.New("may contain only printable ASCII characters")
		}
	}
	return nil
}

var branchPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,99}$`)

func checkBranchName(raw string) error {
	bad := !branchPattern.MatchString(raw) || strings.Contains(raw, "..") || strings.Contains(raw, "//") ||
		strings.HasSuffix(raw, "/") || strings.HasSuffix(raw, ".") || raw == "HEAD"
	// The rules of git check-ref-format for each part of the name.
	for part := range strings.SplitSeq(raw, "/") {
		bad = bad || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock")
	}
	if bad {
		return errors.New("not a valid branch name, for example main")
	}
	return nil
}

func checkInviteToken(raw string) error {
	if _, err := protocol.ParseInviteToken(raw); err != nil {
		return errors.New("not an invite token; copy it from the invite in the rosdock UI (rdi1.…)")
	}
	return nil
}

// checkPEMCerts accepts a file of one or more PEM certificates and nothing else. Text before
// a block is skipped, as bundles such as curl's cacert.pem carry headings; text after the
// last block is refused, because it is what a cut-off certificate leaves.
func checkPEMCerts(content []byte) error {
	n := 0
	rest := content
	for {
		var b *pem.Block
		b, rest = pem.Decode(rest)
		if b == nil {
			break
		}
		if b.Type != "CERTIFICATE" {
			return fmt.Errorf("contains a PEM block %q; only certificates are allowed", b.Type)
		}
		if _, err := x509.ParseCertificate(b.Bytes); err != nil {
			return errors.New("contains a certificate that cannot be parsed")
		}
		n++
	}
	if n == 0 || strings.TrimSpace(string(rest)) != "" {
		return errors.New("must contain PEM certificates (-----BEGIN CERTIFICATE-----) and nothing else")
	}
	return nil
}

// checkAgeKey checks the form of an age key file: identities, empty lines and comments. The
// server reads the identities themselves (internal/server/secrets), because the agent must not
// contain the age library (M-SUP-04).
func checkAgeKey(raw string) error {
	found := false
	for i, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "" || strings.HasPrefix(line, "#"):
		case strings.HasPrefix(line, "AGE-SECRET-KEY-"):
			found = true
		default:
			return fmt.Errorf("line %d is no age key; it must start with AGE-SECRET-KEY-PQ-1", i+1)
		}
	}
	if !found {
		return errors.New("holds no age key; it must start with AGE-SECRET-KEY-PQ-1")
	}
	return nil
}
