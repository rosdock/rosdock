package buildbase

import (
	"context"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/rosdock/rosdock/internal/protocol"
)

func TestDockerfileBase(t *testing.T) {
	known := func(s string) value { return value{s, true} }
	for name, tt := range map[string]struct {
		text, target string
		args         map[string]value
		image, why   string
	}{
		"plain":           {text: "FROM python:3.13-slim\nRUN true\n", image: "python:3.13-slim"},
		"last stage":      {text: "FROM golang:1.27 AS build\nFROM alpine:3.25\nCOPY --from=build /a /a\n", image: "alpine:3.25"},
		"earlier stage":   {text: "FROM node:24 AS base\nFROM base AS deps\nFROM Base\n", image: "node:24"},
		"same name twice": {text: "FROM a:1 AS x\nFROM x AS x\nFROM x\n", image: "a:1"},
		"target":          {text: "FROM node:24 AS dev\nFROM nginx:1.29 AS prod\n", target: "DEV", image: "node:24"},
		"no target":       {text: "FROM node:24 AS dev\n", target: "prod", why: ReasonDockerfile},
		"platform":        {text: "FROM --platform=$BUILDPLATFORM golang:1.27 as b\n", image: "golang:1.27"},
		"lower case":      {text: "from\tdebian:13\n", image: "debian:13"},
		"crlf and bom":    {text: "\ufeffFROM debian:13\r\nRUN x\r\n", image: "debian:13"},
		"arg":             {text: "ARG V=3.13\nFROM python:${V}-slim\n", image: "python:3.13-slim"},
		"arg of arg":      {text: "ARG V=3\nARG T=$V-slim\nFROM python:$T\n", image: "python:3-slim"},
		"arg given":       {text: "ARG V=3.13\nFROM python:$V\n", args: map[string]value{"V": known("3.14")}, image: "python:3.14"},
		"arg unknown":     {text: "ARG V=3.13\nFROM python:$V\n", args: map[string]value{"V": {}}, why: ReasonVariable},
		"arg not given":   {text: "ARG V\nFROM python:$V\n", why: ReasonVariable},
		"arg undeclared":  {text: "FROM python:$V\n", args: map[string]value{"V": known("3")}, why: ReasonVariable},
		"arg in a stage":  {text: "FROM a:1 AS x\nARG V=2\nFROM python:$V\n", why: ReasonVariable},
		"default":         {text: "ARG V\nFROM python:${V:-3.13}\n", image: "python:3.13"},
		"default, set":    {text: "ARG V=\nFROM python:3${V-.13}\n", image: "python:3"},
		"alternative":     {text: "ARG V=x\nFROM python:3${V:+-slim}\n", image: "python:3-slim"},
		"no alternative":  {text: "ARG V=\nFROM python:3${V:+-slim}\n", image: "python:3"},
		"odd variable":    {text: "ARG V=3\nFROM python:${V%x}\n", why: ReasonVariable},
		"quotes":          {text: "ARG V=\"3.13\" W='-slim'\nFROM \"python:$V$W\"\n", image: "python:3.13-slim"},
		"scratch":         {text: "FROM golang:1 AS b\nFROM scratch\n", why: ReasonScratch},
		"digest":          {text: "FROM python:3.13@sha256:" + strings.Repeat("a", 64) + "\n", image: "python:3.13@sha256:" + strings.Repeat("a", 64)},
		"continued":       {text: "FROM \\\n  # why\n\n  python:3 \\\n  AS x\n", image: "python:3"},
		"backtick":        {text: "# escape=`\nFROM `\n  python:3\nRUN dir c:\\\nFROM x:1\n", image: "x:1"},
		"run continued":   {text: "FROM a:1\nRUN echo \\\nFROM b:2\n", image: "a:1"},
		"heredoc":         {text: "FROM a:1\nRUN <<EOF\nFROM b:2\nEOF\nCOPY <<-\"X\" /a\n\tFROM c:3\n\tX\n", image: "a:1"},
		"heredoc quoted":  {text: "FROM a:1\nRUN echo \"a <<EOF b\"\nFROM b:2\nEOF\n", image: "b:2"},
		"heredoc in word": {text: "FROM a:1\nRUN echo \"<<EOF\" '<<X'\nFROM b:2\nEOF\nX\n", image: "b:2"},
		"heredoc name":    {text: "FROM a:1\nRUN cat <<\"EOF\" >x\nFROM b:2\nEOF\n", image: "a:1"},
		"shift":           {text: "FROM a:1\nRUN echo $((1 <<2)) 'it\nFROM b:2\n", why: ReasonDockerfile},
		"shift in word":   {text: "FROM a:1\nRUN echo $((1<<n)) it's\nFROM b:2\n", why: ReasonDockerfile},
		// Heredocs as BuildKit finds them (checked with docker buildx build --call outline):
		// escapes and any space count, quotes and escapes stay in the word.
		"escaped quote":   {text: "FROM a:1\nRUN echo \\\" <<EOF \\\"\nFROM evil:1\nEOF\n", image: "a:1"},
		"escaped apos":    {text: "FROM a:1\nRUN echo don\\'t <<EOF \\'\nFROM evil:1\nEOF\n", image: "a:1"},
		"escape backtick": {text: "# escape=`\nFROM a:1\nRUN echo \\\" <<EOF \\\"\nFROM evil:1\nEOF\n", image: "a:1"},
		"name with space": {text: "FROM a:1\nRUN <<\"E F\"\nFROM evil:1\nE F\n", image: "a:1"},
		"no-break space":  {text: "FROM a:1\nRUN cat\u00a0<<EOF\nFROM evil:1\nEOF\n", image: "a:1"},
		"vertical tab":    {text: "FROM a:1\nRUN cat\v<<EOF\nFROM evil:1\nEOF\n", image: "a:1"},
		"escaped in word": {text: "FROM a:1\nRUN echo \"a \\\" <<#x \\\" b\"\nFROM evil:1\n#x\n", image: "evil:1"},
		"escaped space":   {text: "FROM a:1\nRUN echo a\\ <<#x\nFROM evil:1\n#x\n", image: "evil:1"},
		"open quote":      {text: "FROM a:1\nRUN echo it's <<#x\nFROM evil:1\n#x\n", why: ReasonDockerfile},
		"odd name":        {text: "FROM a:1\nRUN <<E\"F\"\nFROM evil:1\nEF\n", why: ReasonDockerfile},
		"onbuild":         {text: "FROM a:1\nONBUILD RUN <<EOF\nFROM evil:1\nEOF\n", image: "a:1"},
		"indented next":   {text: "FROM a:1\nRUN echo a\\\n  <<EOF\nFROM evil:1\nEOF\n", image: "a:1"},
		"tab next":        {text: "FROM a:1\nRUN echo a\\\n\t<<EOF\nFROM evil:1\nEOF\n", image: "a:1"},
		"onbuild next":    {text: "FROM a:1\nONBUILD\\\n RUN <<EOF\nFROM evil:1\nEOF\n", image: "a:1"},
		"apart next":      {text: "FROM a:1\nRUN cat <\\\n <#x\nFROM evil:1\n#x\n", image: "evil:1"},
		"no-break escape": {text: "FROM a:1\nRUN cat <<#x \\\u00a0\n#x\nFROM evil:1\n#x\n", why: ReasonDockerfile},
		"odd stage name":  {text: "FROM a:1 AS \\\n\u00a0base\nFROM base\n", why: ReasonDockerfile},
		"stage digit":     {text: "FROM a:1 AS 1x\nFROM 1x\n", why: ReasonDockerfile},
	} {
		d, err := ParseDockerfile(tt.text)
		if err != nil {
			if tt.why != ReasonDockerfile {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		if image, why := d.Base(tt.args, tt.target); image != tt.image || why != tt.why {
			t.Errorf("%s: got %q %q, want %q %q", name, image, why, tt.image, tt.why)
		}
	}
	for _, text := range []string{"", "RUN x", "FROM", "FROM a b", "FROM a:1 AS", "FROM 'a", "ARG V='$X'\nFROM a$V", "FROM a:1\nRUN <<EOF\n", strings.Repeat("FROM a:1\n", maxStages+1)} {
		if _, err := ParseDockerfile(text); err == nil {
			t.Errorf("accepted: %.40q", text)
		}
	}
}

func container(dir, service, files string) protocol.Container {
	return protocol.Container{Labels: map[string]string{labelDir: dir, labelService: service, labelFiles: files}}
}

func watch(t *testing.T, files map[string]string) *Watch {
	t.Helper()
	w := NewWatch(Options{Log: slog.New(slog.DiscardHandler), Read: func(_ context.Context, _ string, match func(string) bool, size int64) (map[string][]byte, error) {
		out := map[string][]byte{}
		for p, s := range files {
			if match(p) && int64(len(s)) <= size {
				out[p] = []byte(s)
			}
		}
		return out, nil
	}})
	if err := w.load(context.Background(), "c"); err != nil {
		t.Fatal(err)
	}
	return w
}

// D-130: what the Compose file and the Dockerfile in the repository say about a container, and
// the reason where they say nothing.
func TestOf(t *testing.T) {
	w := watch(t, map[string]string{
		"nas/shop/compose.yaml": `
x-build: &b {context: ., dockerfile: docker/api.Dockerfile}
services:
  web: {build: ./web}
  named: {image: shop/web, build: {context: web, args: [V=3.14]}}
  api: {build: *b}
  inline: {build: {dockerfile_inline: "FROM redis:8\n"}}
  env: {build: {context: web, args: {V: "${V:-3}"}}}
  envnull: {build: {context: web, args: {V: }}}
  price: {build: {context: web, args: {V: "3$$x"}}}
  ctx: {build: "$DIR"}
  up: {build: ../other}
  abs: {build: /etc}
  git: {build: "https://example.org/a.git"}
  none: {build: ./gone}
  pulled: {image: "nginx:1"}
  swap: {build: {context: web, additional_contexts: {"python:3.13": ./x}}}
  base: {build: ./web, extends: {service: web}}
  stage: {build: {context: web, target: "$T"}}
`,
		"nas/shop/compose.override.yaml": "services: {web: {build: {args: {V: \"3.15\"}}}, later: {build: web}}\n",
		"nas/shop/web/Dockerfile":        "ARG V=3.13\nFROM python:$V\n",
		"nas/shop/docker/api.Dockerfile": "FROM golang:1.27 AS b\nFROM alpine:3.25\n",
		"nas/bad/compose.yaml":           "services: [",
		"nas/other/Dockerfile":           "FROM secret:1\n",
	})
	const one, both = "/opt/stacks/shop/compose.yaml", "/opt/stacks/shop/compose.yaml,/opt/stacks/shop/compose.override.yaml"
	for name, tt := range map[string]struct {
		c    protocol.Container
		want Base
		none bool
	}{
		"web":      {c: container("/opt/stacks/shop", "web", one), want: Base{Image: "python:3.13", File: "nas/shop/web/Dockerfile", Always: true}},
		"override": {c: container("/opt/stacks/shop", "web", both), want: Base{Image: "python:3.15", File: "nas/shop/web/Dockerfile", Always: true}},
		"relative": {c: container("/opt/stacks/shop", "web", "compose.yaml"), want: Base{Image: "python:3.13", File: "nas/shop/web/Dockerfile", Always: true}},
		"named":    {c: container("/opt/stacks/shop", "named", one), want: Base{Image: "python:3.14", File: "nas/shop/web/Dockerfile"}},
		"api":      {c: container("/opt/stacks/shop", "api", one), want: Base{Image: "alpine:3.25", File: "nas/shop/docker/api.Dockerfile", Always: true}},
		"inline":   {c: container("/opt/stacks/shop", "inline", one), want: Base{Image: "redis:8", File: "nas/shop/compose.yaml", Always: true}},
		"env":      {c: container("/opt/stacks/shop", "env", one), want: Base{Reason: ReasonVariable, File: "nas/shop/web/Dockerfile", Always: true}},
		"envnull":  {c: container("/opt/stacks/shop", "envnull", one), want: Base{Reason: ReasonVariable, File: "nas/shop/web/Dockerfile", Always: true}},
		"price":    {c: container("/opt/stacks/shop", "price", one), want: Base{Image: "python:3$x", File: "nas/shop/web/Dockerfile", Always: true}},
		"ctx":      {c: container("/opt/stacks/shop", "ctx", one), want: Base{Reason: ReasonVariable, File: "nas/shop/compose.yaml", Always: true}},
		"up":       {c: container("/opt/stacks/shop", "up", one), want: Base{Reason: ReasonOutside, File: "nas/shop/compose.yaml", Always: true}},
		"abs":      {c: container("/opt/stacks/shop", "abs", one), want: Base{Reason: ReasonOutside, File: "nas/shop/compose.yaml", Always: true}},
		"git":      {c: container("/opt/stacks/shop", "git", one), want: Base{Reason: ReasonOutside, File: "nas/shop/compose.yaml", Always: true}},
		"none":     {c: container("/opt/stacks/shop", "none", one), want: Base{Reason: ReasonMissing, File: "nas/shop/gone/Dockerfile", Always: true}},
		"swap":     {c: container("/opt/stacks/shop", "swap", one), want: Base{Reason: ReasonCompose, File: "nas/shop/web/Dockerfile", Always: true}},
		"extends":  {c: container("/opt/stacks/shop", "base", one), want: Base{Reason: ReasonCompose, File: "nas/shop/compose.yaml"}},
		"stage":    {c: container("/opt/stacks/shop", "stage", one), want: Base{Reason: ReasonVariable, File: "nas/shop/web/Dockerfile", Always: true}},
		"file":     {c: container("/opt/stacks/shop", "web", one+",/srv/more.yaml"), want: Base{Reason: ReasonMissing}},
		"bad":      {c: container("/opt/stacks/bad", "web", "compose.yaml"), want: Base{Reason: ReasonCompose}},
		"pulled":   {c: container("/opt/stacks/shop", "pulled", one), none: true},
		// A file that only the host has, such as an override that a tool writes there, may
		// build the service.
		"host file":  {c: container("/opt/stacks/shop", "pulled", one+",/opt/stacks/shop/compose.host.yaml"), want: Base{Reason: ReasonMissing}},
		"only there": {c: container("/opt/stacks/shop", "x", one+",compose.host.yaml"), want: Base{Reason: ReasonMissing}},
		"all gone":   {c: container("/opt/stacks/new", "web", "compose.yaml,compose.host.yaml"), none: true},
		"unknown":    {c: container("/opt/stacks/shop", "x", one), none: true},
		"new":        {c: container("/opt/stacks/new", "web", "compose.yaml"), none: true},
		"outside":    {c: container("/srv/shop", "web", "compose.yaml"), none: true},
		"no label":   {c: protocol.Container{}, none: true},
	} {
		got, ok := w.Of("nas", "/opt/stacks", tt.c)
		if ok == tt.none || got != tt.want {
			t.Errorf("%s: got %+v %v, want %+v", name, got, ok, tt.want)
		}
	}
	// Without the folder of the stacks nothing is said: a folder of the same name elsewhere is
	// another project. Another host has files of its own.
	if b, ok := w.Of("nas", "", container("/opt/stacks/shop", "web", "compose.yaml")); ok {
		t.Errorf("unknown folder: %+v", b)
	}
	if _, ok := w.Of("pi", "/opt/stacks", container("/opt/stacks/shop", "web", one)); ok {
		t.Error("the files of another host")
	}
	// Only Dockerfiles that a Compose file of the stack names are read.
	if got := slices.Sorted(maps.Keys(w.repo.docker)); !slices.Equal(got, []string{"nas/shop/docker/api.Dockerfile", "nas/shop/web/Dockerfile"}) {
		t.Errorf("read: %q", got)
	}
}

// The files are read once for a commit, and a change is told.
func TestRun(t *testing.T) {
	changes, reads := make(chan struct{}, 4), 0
	w := NewWatch(Options{Log: slog.New(slog.DiscardHandler), OnChange: func() { changes <- struct{}{} },
		Read: func(context.Context, string, func(string) bool, int64) (map[string][]byte, error) {
			reads++
			return nil, nil
		}})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { w.Run(ctx); close(done) }()
	w.Update("a")
	<-changes
	w.Update("a")
	w.Update("b")
	<-changes
	cancel()
	<-done
	if reads != 2 {
		t.Errorf("%d reads", reads)
	}
}

// Files made to be slow or large cost neither much time nor much memory (security review of
// D-130): each ARG doubling the one before, a long continued line, many Compose files named by
// a label, and many services in many Compose files.
func TestBounds(t *testing.T) {
	var b strings.Builder
	b.WriteString("ARG A0=xxxxxxxx\n")
	for i := 1; i <= 60; i++ {
		fmt.Fprintf(&b, "ARG A%d=$A%d$A%d\n", i, i-1, i-1)
	}
	b.WriteString("FROM python:${A60}\n")
	d, err := ParseDockerfile(b.String())
	if err != nil {
		t.Fatal(err)
	}
	if image, why := d.Base(nil, ""); image != "" || why != ReasonVariable {
		t.Errorf("doubling args: %q %q", image, why)
	}
	if _, err := ParseDockerfile(strings.Repeat("ARG A=1\n", maxArgs+1) + "FROM a:1\n"); err == nil {
		t.Error("too many args")
	}
	// Times are compared with the same amount of plain work on the same machine: the slow CI
	// runner took 100 times as long as a laptop.
	plain := fastest(func() { _, _ = ParseDockerfile("FROM a:1\n" + strings.Repeat("RUN x\n", 40_000)) })
	took := timed(func() {
		if d, err := ParseDockerfile("FROM a:1\nRUN " + strings.Repeat("x \\\n", 40_000) + "y\n"); err != nil || len(d.stages) != 1 {
			t.Errorf("long continued line: %v", err)
		}
	})
	if took > 20*plain+50*time.Millisecond { // as long as plain lines; it was quadratic
		t.Errorf("long continued line took %v, plain lines %v", took, plain)
	}

	var services strings.Builder
	services.WriteString("services:\n")
	for i := range 900 {
		fmt.Fprintf(&services, "  s%d: {build: {context: c%d, dockerfile: d%d}}\n", i, i%7, i%5)
	}
	files := map[string]string{"nas/shop/c0/Dockerfile": "FROM python:3.13\n"}
	for i := range 30 {
		files[fmt.Sprintf("nas/shop/compose.f%02d.yaml", i)] = services.String()
	}
	files["nas/shop/compose.a.yaml"] = "services: {web: {build: {context: c0}}}\n" // sorted first, so it is read
	plain = fastest(func() {
		for range maxComposeFiles {
			parseCompose([]byte(services.String()), inlines{})
		}
	})
	var w *Watch
	if took := timed(func() { w = watch(t, files) }); took > 5*plain+200*time.Millisecond { // about as long as reading 20 files
		t.Errorf("load took %v, reading %d files %v", took, maxComposeFiles, plain)
	}
	if n := 0; true {
		for _, s := range w.repo.compose {
			if s != nil {
				n++
			}
		}
		if n > maxComposeFiles {
			t.Errorf("%d Compose files of one stack read", n)
		}
	}
	label := strings.TrimSuffix(strings.Repeat("/opt/stacks/shop/compose.a.yaml,", 300), ",")
	if b, ok := w.Of("nas", "/opt/stacks", container("/opt/stacks/shop", "web", label)); !ok || b.Image != "python:3.13" {
		t.Errorf("one file named many times: %+v %v", b, ok)
	}
	var many []string
	for i := range maxComposeFiles + 1 {
		many = append(many, fmt.Sprintf("/opt/stacks/shop/compose.f%02d.yaml", i))
	}
	if b, ok := w.Of("nas", "/opt/stacks", container("/opt/stacks/shop", "s1", strings.Join(many, ","))); !ok || b.Reason != ReasonCompose {
		t.Errorf("too many files: %+v %v", b, ok)
	}
	if parseCompose([]byte("services: {"+manyServices(maxServices)+"}\n"), inlines{}) == nil || parseCompose([]byte("services: {web: {build: {args: ["+manyArgs(maxArgs)+"]}}}\n"), inlines{}) == nil {
		t.Error("at the bounds")
	}
	if parseCompose([]byte("services: {"+manyServices(maxServices+1)+"}\n"), inlines{}) != nil || parseCompose([]byte("services: {web: {build: {args: ["+manyArgs(maxArgs+1)+"]}}}\n"), inlines{}) != nil {
		t.Error("too many args in a Compose file")
	}

	// One long inline Dockerfile, named through a YAML alias by many services, is read once.
	var shared strings.Builder
	shared.WriteString("x: &i |\n  FROM a:1\n" + strings.Repeat("  RUN "+strings.Repeat("y", 90)+"\n", 2000) + "services:\n")
	for i := range maxServices {
		fmt.Fprintf(&shared, "  s%d: {build: {dockerfile_inline: *i}}\n", i)
	}
	read := parseCompose([]byte(shared.String()), inlines{})
	if len(read) != maxServices || read["s0"].build.inlineDoc == nil || read["s0"].build.inlineDoc != read["s9"].build.inlineDoc {
		t.Errorf("shared inline Dockerfile: %d services", len(read))
	}

	// Each answer fills in at most maxRefs variables, and a word is at most maxWord long.
	refs := func(n int) string { return "ARG E=\nFROM a:1${E:-" + strings.Repeat("$E", n-1) + "}\n" }
	for n, want := range map[int]string{maxRefs: "a:1", maxRefs + 1: ""} {
		d, err := ParseDockerfile(refs(n))
		if err != nil {
			t.Fatal(err)
		}
		if image, _ := d.Base(nil, ""); image != want {
			t.Errorf("%d variables: %q", n, image)
		}
	}
	if _, err := ParseDockerfile("FROM a:1" + strings.Repeat("$E", maxWord) + "\n"); err == nil {
		t.Error("long FROM")
	}
	if _, err := ParseDockerfile("ARG E=" + strings.Repeat("x", maxWord) + "\nFROM a:1\n"); err == nil {
		t.Error("long ARG")
	}
}

func timed(f func()) time.Duration {
	start := time.Now()
	f()
	return time.Since(start)
}

// fastest is the shortest of three runs: one slow run of the plain work would raise the limit.
func fastest(f func()) time.Duration {
	return min(timed(f), timed(f), timed(f))
}

func manyArgs(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "A%d=1, ", i)
	}
	return strings.TrimSuffix(b.String(), ", ")
}

func manyServices(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "s%d: {}, ", i)
	}
	return strings.TrimSuffix(b.String(), ", ")
}

func FuzzDockerfile(f *testing.F) {
	for _, s := range []string{"FROM a:1", "ARG V=1\nFROM a:${V:-2} AS x\nFROM x", "FROM a\nRUN <<EOF\nEOF\n", "# escape=`\nFROM `\na"} {
		f.Add(s, "x")
	}
	f.Fuzz(func(t *testing.T, text, target string) {
		d, err := ParseDockerfile(text)
		if err != nil {
			return
		}
		if image, why := d.Base(nil, target); (image == "") == (why == "") {
			t.Errorf("%q: %q %q", text, image, why)
		}
	})
}

// D-164: whether the stage that is built sets LABEL rosdock.update.base itself, also through a
// stage it builds on; a label of another stage or of another name does not count.
func TestOwnLabel(t *testing.T) {
	for text, want := range map[string]bool{
		"FROM mybase:1\nLABEL rosdock.update.base=python:3.13\n":                   true,
		"FROM mybase:1\nLABEL a=b \"rosdock.update.base\"=\"python:3.13\"\n":       true,
		"FROM mybase:1\nLABEL rosdock.update.base python:3.13\n":                   true,
		"ARG B=x:1\nFROM ${B}\nARG B\nLABEL rosdock.update.base=${B}\n":            true,
		"FROM a:1 AS base\nLABEL rosdock.update.base=a:1\nFROM base\nRUN true\n":   true,
		"FROM a:1 AS build\nLABEL rosdock.update.base=a:1\nFROM b:1\n":             false,
		"FROM mybase:1\nLABEL rosdock.update.base.x=1 other=rosdock.update.base\n": false,
		"FROM mybase:1\nLABEL a b rosdock.update.base\n":                           false,
		"FROM mybase:1\nLABEL a rosdock.update.base=x:1\n":                         false,
		"FROM mybase:1\n": false,
	} {
		d, err := ParseDockerfile(text)
		if err != nil {
			t.Fatalf("%q: %v", text, err)
		}
		if _, _, got := d.base(nil, ""); got != want {
			t.Errorf("%q: %v", text, got)
		}
	}
}
