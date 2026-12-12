package config

import (
	"encoding/base32"
	"errors"
	"net"
	"net/netip"
	"net/textproto"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/rosdock/rosdock/internal/passhash"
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
	HTTPPort              = "ROSDOCK_HTTP_PORT"
	HTTPUIURL             = "ROSDOCK_HTTP_UI_URL"
	HTTPTrustedProxyCIDRs = "ROSDOCK_HTTP_TRUSTED_PROXY_CIDRS"
	AuthMode              = "ROSDOCK_AUTH_MODE"
	AuthPassword          = "ROSDOCK_AUTH_PASSWORD"      // #nosec G101 -- the name of a variable, not its value
	AuthPasswordHash      = "ROSDOCK_AUTH_PASSWORD_HASH" // #nosec G101 -- the name of a variable, not its value
	AuthTOTPSecret        = "ROSDOCK_AUTH_TOTP_SECRET"   // #nosec G101 -- the name of a variable, not its value
	AuthProxyUserHeader   = "ROSDOCK_AUTH_PROXY_USER_HEADER"
	AuthSessionIdleHours  = "ROSDOCK_AUTH_SESSION_IDLE_HOURS"
	DockerHostURL         = "ROSDOCK_DOCKER_HOST_URL"
	AuditRetentionDays    = "ROSDOCK_AUDIT_RETENTION_DAYS"
	LogLevel              = "ROSDOCK_LOG_LEVEL"
	LogFormat             = "ROSDOCK_LOG_FORMAT"
	UIDefaultLanguage     = "ROSDOCK_UI_DEFAULT_LANGUAGE"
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
		Programs: Server,
		DescEN:   "Data directory of the server: database, later the repository, keys and job logs. Mount a volume here. rosdock creates its files with mode 0600 and refuses a directory that others may write to.",
		DescDE:   "Datenordner des Servers: Datenbank, später Repo, Schlüssel und Job-Logs. Hier ein Volume einhängen. rosdock legt seine Dateien mit Modus 0600 an und lehnt einen Ordner ab, in den andere schreiben dürfen.",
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
		DescEN:   "The login password, at least 16 characters. rosdock hashes it at start and keeps only the hash. Set exactly one of this and `ROSDOCK_AUTH_PASSWORD_HASH` in mode `password`; in mode `proxy` it is used only to reconfirm dangerous actions.",
		DescDE:   "Das Passwort für die Anmeldung, mindestens 16 Zeichen. rosdock bildet beim Start den Hash und behält nur ihn. Im Modus `password` genau eines von dieser und `ROSDOCK_AUTH_PASSWORD_HASH` setzen; im Modus `proxy` dient es nur der erneuten Bestätigung gefährlicher Aktionen.",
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
		DescEN:   "TOTP secret (Base32, at least 160 bits), created with `rosdock-server totp-secret`. If set, login and reconfirmation also need a one-time code. Strongly recommended, and in mode `proxy` the real protection of dangerous actions.",
		DescDE:   "TOTP-Geheimnis (Base32, mindestens 160 Bit), erzeugt mit `rosdock-server totp-secret`. Ist es gesetzt, brauchen Anmeldung und erneute Bestätigung zusätzlich einen Einmal-Code. Dringend empfohlen, und im Modus `proxy` der eigentliche Schutz gefährlicher Aktionen.",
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
		Name:     DockerHostURL,
		Area:     "DOCKER",
		Kind:     URL,
		Default:  "unix:///var/run/docker.sock",
		Schemes:  []string{"unix"},
		Programs: Agent,
		DescEN:   "Docker socket. Only local Unix sockets (`unix:///path`): rosdock never talks to Docker over the network.",
		DescDE:   "Docker-Socket. Nur lokale Unix-Sockets (`unix:///pfad`): rosdock spricht nie über das Netz mit Docker.",
	},
	{
		Name:     AuditRetentionDays,
		Area:     "AUDIT",
		Kind:     Int,
		Default:  "7",
		Min:      0,
		Max:      36500,
		Programs: Server,
		DescEN:   "Days the audit log keeps its entries; `0` keeps them forever. Old entries are removed at start and once a day. The Git history is not touched.",
		DescDE:   "Tage, die das Protokoll seine Einträge behält; `0` behält sie für immer. Alte Einträge werden beim Start und einmal am Tag entfernt. Die Git-Historie bleibt unberührt.",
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
		Name:     UIDefaultLanguage,
		Area:     "UI",
		Kind:     String,
		Default:  "en",
		Check:    checkLanguage,
		Programs: Server,
		DescEN:   "Language of the UI when the browser asks for none that rosdock has. Each user can switch the language in the UI. The value must name a language file of the UI, such as `en` or `de`.",
		DescDE:   "Sprache der Oberfläche, wenn der Browser keine verlangt, die rosdock hat. Jeder kann die Sprache in der Oberfläche umschalten. Der Wert muss eine Sprachdatei der Oberfläche nennen, z. B. `en` oder `de`.",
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
