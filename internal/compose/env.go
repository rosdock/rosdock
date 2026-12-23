package compose

import (
	"fmt"
	"regexp"
	"strings"
)

// ownKeys are the settings of Compose that a .env may hold: they choose the name, the profiles
// and, for older setups, the files, which --file overrides (D-182), or only tune the client.
var ownKeys = map[string]bool{"COMPOSE_PROJECT_NAME": true, "COMPOSE_PROFILES": true, "COMPOSE_FILE": true,
	"COMPOSE_PATH_SEPARATOR": true, "COMPOSE_HTTP_TIMEOUT": true, "COMPOSE_PARALLEL_LIMIT": true}

// dockerKeys are the settings of the Docker client that would send Compose to another daemon,
// another builder or other credentials. Other DOCKER_ names are common variables of stacks.
var dockerKeys = map[string]bool{"DOCKER_HOST": true, "DOCKER_CONTEXT": true, "DOCKER_CONFIG": true,
	"DOCKER_CERT_PATH": true, "DOCKER_TLS": true, "DOCKER_TLS_VERIFY": true, "DOCKER_API_VERSION": true, "BUILDKIT_HOST": true}

// envKey finds what Compose's dotenv parser could take as a key: at the start of a line, after
// export and any blank, after a blank or a quote (a second assignment on the same line), before
// = or :. It finds more than the parser does, never less.
var envKey = regexp.MustCompile(`(?:^|[\s"'])(?:export\s+)?([A-Za-z_][A-Za-z0-9_.]*)\s*[=:]`)

// CheckEnv checks the project env file of a stack before Compose reads it (D-183). Compose and
// the Docker CLI take their own settings from it: COMPOSE_REMOVE_ORPHANS would remove
// containers that rosdock never removes (M-DOCKER-05), and others name files, another daemon or
// another builder. So a setting of Compose is refused, except those of ownKeys, as are the
// settings of dockerKeys and any BUILDX_ setting.
func CheckEnv(b []byte) error {
	for _, m := range envKey.FindAllStringSubmatch(string(b), -1) {
		key := strings.ToUpper(m[1])
		if (strings.HasPrefix(key, "COMPOSE_") && !ownKeys[key]) || dockerKeys[key] || strings.HasPrefix(key, "BUILDX_") {
			return fmt.Errorf("compose: the .env sets %s, a setting of Compose or Docker itself; rosdock does not take it", key)
		}
	}
	return nil
}
