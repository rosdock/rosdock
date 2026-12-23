package compose

import (
	"fmt"
	"strings"
)

// ownKeys are the settings of Compose that a .env may hold: they choose the name, the profiles
// and, for older setups, the files, which --file overrides (D-182).
var ownKeys = map[string]bool{"COMPOSE_PROJECT_NAME": true, "COMPOSE_PROFILES": true, "COMPOSE_FILE": true,
	"COMPOSE_PATH_SEPARATOR": true}

// CheckEnv checks the project env file of a stack before Compose reads it (D-183). Compose and
// the Docker CLI take their own settings from it: COMPOSE_REMOVE_ORPHANS would remove
// containers that rosdock never removes (M-DOCKER-05), and others name files or another
// daemon. So a key that starts with COMPOSE_, DOCKER_, BUILDKIT_ or BUILDX_ is refused, except
// those of ownKeys.
func CheckEnv(b []byte) error {
	for line := range strings.SplitSeq(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimSpace(strings.TrimPrefix(line, "export "))
		key, _, _ := strings.Cut(line, "=")
		key = strings.ToUpper(strings.TrimSpace(key))
		for _, pre := range []string{"COMPOSE_", "DOCKER_", "BUILDKIT_", "BUILDX_"} {
			if strings.HasPrefix(key, pre) && !ownKeys[key] {
				return fmt.Errorf("compose: the .env sets %s, a setting of Compose or Docker itself; rosdock does not take it", key)
			}
		}
	}
	return nil
}
