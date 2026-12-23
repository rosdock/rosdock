package compose

import (
	"context"
	"log/slog"
	"os"
	"time"

	"github.com/rosdock/rosdock/internal/execx"
)

// DockerCLI is the path of the Docker CLI in rosdock's images; Compose is its plugin.
const DockerCLI = "/usr/local/bin/docker"

// Time limits of the steps (prompt 6.9).
const (
	ConfigTimeout  = time.Minute
	CheckTimeout   = 30 * time.Second // config of a check before saving (D-183)
	PullTimeout    = 30 * time.Minute
	BuildTimeout   = time.Hour
	UpTimeout      = 30 * time.Minute
	RestartTimeout = 10 * time.Minute
)

// Runner calls the Compose CLI with an environment of its own: nothing of rosdock's is passed
// on (execx), so variables in the Compose files come from the .env of the stack only.
type Runner struct {
	CLI    string // DockerCLI if ""
	Host   string // DOCKER_HOST, such as unix:///var/run/docker.sock
	Config string // DOCKER_CONFIG: a folder of rosdock's own, without the credentials of anybody else
	Log    *slog.Logger
}

// Call is one call of Compose for the project in the folder Dir, which is also its project
// directory. Files are the Compose files for --file, in their order (D-182), so that
// COMPOSE_FILE in a .env has no effect (threat model M-DOCKER-05). Project is the project name;
// "" only for the config that tells which name Compose picks.
type Call struct {
	Dir     string
	Files   []string
	Project string
	// EnvFile is the project env file for --env-file, the .env of the payload, checked with
	// CheckEnv; "" gives /dev/null, so that Compose never reads a .env that only the host has.
	EnvFile string
	Args    []string // the command and its arguments, such as up -d
	Timeout time.Duration
	Live    func(stderr bool, p []byte) // the output as it comes; nil keeps it only in the result
	// MaxOutput bounds what the result keeps of stdout and of stderr; 0 is execx's default.
	MaxOutput int
}

// Run runs the call. A non-zero exit code is an error, and the result is returned anyway.
func (r Runner) Run(ctx context.Context, c Call) (execx.Result, error) {
	cli := r.CLI
	if cli == "" {
		cli = DockerCLI
	}
	envFile := c.EnvFile
	if envFile == "" {
		envFile = os.DevNull
	}
	args := []string{"compose", "--ansi", "never", "--progress", "plain", "--project-directory", c.Dir, "--env-file", envFile}
	if c.Project != "" {
		args = append(args, "--project-name", c.Project)
	}
	for _, f := range c.Files {
		args = append(args, "--file", f)
	}
	args = append(args, c.Args...)
	env := []string{
		"PATH=/usr/local/bin:/usr/bin:/bin",
		"HOME=" + r.Config,
		"DOCKER_CONFIG=" + r.Config,
		"BUILDKIT_PROGRESS=plain",
		"DOCKER_CLI_HINTS=false",
		"COMPOSE_MENU=false",
	}
	if r.Host != "" {
		env = append(env, "DOCKER_HOST="+r.Host)
	}
	log := r.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	return execx.Run(ctx, log, execx.Cmd{Path: cli, Args: args, Env: env, Dir: c.Dir, Timeout: c.Timeout,
		MaxOutput: c.MaxOutput, Live: c.Live})
}
