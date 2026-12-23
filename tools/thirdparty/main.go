// Command thirdparty keeps the licence information of rosdock's images complete
// (prompt 4.3, 5.12).
//
//	thirdparty list                  print THIRD_PARTY_LICENSES (Go modules, the npm
//	                                 packages of the web UI, programs, Alpine packages)
//	thirdparty write                 write THIRD_PARTY_LICENSES; Renovate runs it after
//	                                 an update (renovate.json, postUpgradeTasks)
//	thirdparty copy -o DIR PKG...    copy the licence texts of every Go module linked into
//	                                 PKG (and of Go itself) into DIR; used by the image build
//	thirdparty check-alpine FILE     check the package list of an image (packages.tsv)
//	                                 against build/alpine-packages.tsv and build/licenses
//
// It reads the module graph with "go list" and needs no network. It uses only the standard
// library (TestStandardLibraryOnly): Renovate runs it in a checkout that already holds the
// new versions, and so no code of a dependency runs there.
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"text/tabwriter"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "list":
		err = list(os.Stdout, ".")
	case "write":
		if len(os.Args) != 2 {
			usage()
		}
		err = write(".")
	case "copy":
		fs := flag.NewFlagSet("copy", flag.ExitOnError)
		out := fs.String("o", "", "output directory")
		_ = fs.Parse(os.Args[2:])
		if *out == "" || fs.NArg() == 0 {
			usage()
		}
		err = copyLicenses(*out, fs.Args())
	case "check-alpine":
		if len(os.Args) != 3 {
			usage()
		}
		err = checkAlpine(os.Args[2], ".")
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "thirdparty:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: thirdparty list | write | copy -o DIR PKG... | check-alpine FILE")
	os.Exit(2)
}

// write writes THIRD_PARTY_LICENSES in root. Renovate runs commands without a shell, so the
// tool writes the file itself instead of a redirection.
func write(root string) error {
	var buf bytes.Buffer
	if err := list(&buf, root); err != nil {
		return err
	}
	return replaceFile(filepath.Join(root, "THIRD_PARTY_LICENSES"), buf.Bytes())
}

// replaceFile writes a file through a temporary file and a rename: a failure leaves the old
// file as it was.
func replaceFile(path string, b []byte) error {
	tmp := path + ".new"
	if err := os.WriteFile(tmp, b, 0o644); err != nil { // #nosec G306 -- a public file of the repository
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// Programs in the images. Their versions come from the ARGs of the Dockerfile, those of gitleaks
// and buildx from the modules they are built from.
var programs = []struct {
	name, arg, licence, images, licenceDir string
}{
	{"Docker CLI (docker)", "DOCKER_CLI_VERSION", "Apache-2.0", "server, agent", "docker-cli"},
	{"Docker Compose (docker compose)", "COMPOSE_VERSION", "Apache-2.0", "server, agent", "docker-compose"},
	{"Docker Buildx (docker buildx)", "BUILDX_VERSION", "Apache-2.0", "server, agent", "docker-buildx"},
	{"sops", "SOPS_VERSION", "MPL-2.0", "server", "sops"},
	{"gitleaks", "GITLEAKS_VERSION", "MIT", "server", "gitleaks"},
	{"git (Alpine package)", "GIT_VERSION", "GPL-2.0-only", "server", "git"},
	{"CA certificates (Alpine package ca-certificates-bundle)", "CA_CERTIFICATES_VERSION", "MPL-2.0 AND MIT", "server, agent", "ca-certificates-bundle"},
}

var cmds = []struct{ name, pkg string }{
	{"server", "./cmd/rosdock-server"},
	{"agent", "./cmd/rosdock-agent"},
}

type module struct {
	Path    string
	Version string
	Dir     string
	Main    bool
	Replace *module
}

type pkgInfo struct {
	ImportPath string
	Standard   bool
	Module     *module
}

// modules returns the modules linked into the packages, for Linux.
func modules(root string, pkgs []string, linux bool) ([]module, error) {
	args := append([]string{"list", "-deps", "-json=ImportPath,Standard,Module"}, pkgs...)
	cmd := exec.Command("go", args...) // #nosec G204 -- fixed program, package paths from the caller
	cmd.Dir = root
	cmd.Env = os.Environ()
	if linux {
		cmd.Env = append(cmd.Env, "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0")
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %v: %s", err, stderr.String())
	}
	seen := map[string]module{}
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p pkgInfo
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, err
		}
		if p.Standard || p.Module == nil || p.Module.Main {
			continue
		}
		m := *p.Module
		if m.Replace != nil {
			m.Dir = m.Replace.Dir
		}
		seen[m.Path] = m
	}
	out2 := make([]module, 0, len(seen))
	for _, m := range seen {
		out2 = append(out2, m)
	}
	sort.Slice(out2, func(i, j int) bool { return out2[i].Path < out2[j].Path })
	return out2, nil
}

var licenceFile = regexp.MustCompile(`(?i)^(licen[cs]e|copying|notice|patents|unlicense)([.-].*)?$`)

func licenceFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		if e.Type().IsRegular() && licenceFile.MatchString(e.Name()) {
			out = append(out, e.Name())
		}
	}
	return out, nil
}

// classify names the licences in a licence text. It knows only the licences allowed for
// libraries (prompt 4.3); anything else yields nothing.
func classify(text string) []string {
	t := strings.Join(strings.Fields(strings.ToLower(text)), " ")
	var ids []string
	if strings.Contains(t, "apache license") && strings.Contains(t, "version 2.0") {
		ids = append(ids, "Apache-2.0")
	}
	if strings.Contains(t, "redistribution and use in source and binary forms") {
		if strings.Contains(t, "neither the name") || strings.Contains(t, "may be used to endorse or promote") {
			ids = append(ids, "BSD-3-Clause")
		} else {
			ids = append(ids, "BSD-2-Clause")
		}
	}
	if strings.Contains(t, "permission is hereby granted, free of charge") {
		ids = append(ids, "MIT")
	}
	if strings.Contains(t, "permission to use, copy, modify, and/or distribute this software for any purpose") {
		ids = append(ids, "ISC")
	}
	if strings.Contains(t, "mozilla public license version 2.0") || strings.Contains(t, "mozilla public license, v. 2.0") {
		ids = append(ids, "MPL-2.0")
	}
	if strings.Contains(t, "this is free and unencumbered software released into the public domain") {
		ids = append(ids, "Unlicense")
	}
	return ids
}

func moduleLicence(m module) (string, error) {
	files, err := licenceFiles(m.Dir)
	if err != nil {
		return "", err
	}
	var ids []string
	for _, f := range files {
		if strings.HasPrefix(strings.ToLower(f), "notice") || strings.HasPrefix(strings.ToLower(f), "patents") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(m.Dir, f)) // #nosec G304 -- module cache
		if err != nil {
			return "", err
		}
		for _, id := range classify(string(b)) {
			if !slices.Contains(ids, id) {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return "", fmt.Errorf("%s %s: no known licence found", m.Path, m.Version)
	}
	slices.Sort(ids)
	return strings.Join(ids, " AND "), nil
}

// allowedLicences are the licences allowed for libraries (prompt 4.3). The same list is
// ALLOWED_LICENSES of the CI and "allowed" in web/scripts/licenses.mjs.
var allowedLicences = []string{"MIT", "BSD-2-Clause", "BSD-3-Clause", "Apache-2.0", "ISC", "0BSD", "Unlicense", "MPL-2.0"}

// Fonts may also be under the SIL Open Font License, which covers only the font (prompt 4.3,
// architecture D-107); only the Fontsource packages of the UI hold fonts. The same rule is
// in web/scripts/licenses.mjs.
var fontPackage = regexp.MustCompile(`^@fontsource(-variable)?/`)

const fontLicence = "OFL-1.1"

// npmLicenceAllowed is licenceAllowed, plus the font licence for a font package.
func npmLicenceAllowed(name, expr string) bool {
	return licenceAllowed(expr) || (fontPackage.MatchString(name) && strings.TrimSpace(expr) == fontLicence)
}

// licenceAllowed accepts an SPDX expression of allowed licences: "A OR B" needs one of
// them, "A AND B" both. Parentheses are ignored, as in web/scripts/licenses.mjs.
func licenceAllowed(expr string) bool {
	e := strings.TrimSpace(strings.NewReplacer("(", " ", ")", " ").Replace(expr))
	if e == "" {
		return false
	}
	if strings.Contains(e, " OR ") {
		for _, alt := range strings.Split(e, " OR ") {
			if licenceAllowed(alt) {
				return true
			}
		}
		return false
	}
	for _, id := range strings.Split(e, " AND ") {
		if !slices.Contains(allowedLicences, strings.TrimSpace(id)) {
			return false
		}
	}
	return true
}

type npmPackage struct{ name, version, licence string }

type lockEntry struct {
	Version              string            `json:"version"`
	License              string            `json:"license"`
	Dependencies         map[string]string `json:"dependencies"`
	OptionalDependencies map[string]string `json:"optionalDependencies"`
	PeerDependencies     map[string]string `json:"peerDependencies"`
	PeerDependenciesMeta map[string]struct {
		Optional bool `json:"optional"`
	} `json:"peerDependenciesMeta"`
}

// npmPackages reads web/package-lock.json and returns the libraries the web UI depends on:
// every package reachable from the dependencies in package.json, over dependencies,
// optional dependencies and peer dependencies that are not optional, resolved as Node does.
// Development tools are left out, and so are the platform packages of tools that npm marks
// only optional. The UI bundle holds only the parts it uses; the image build copies the
// licence texts of all of them. web/scripts/licenses.mjs follows the same rule.
func npmPackages(root string) ([]npmPackage, error) {
	b, err := os.ReadFile(filepath.Join(root, "web", "package-lock.json")) // #nosec G304 -- fixed path in the repository
	if err != nil {
		return nil, err
	}
	var lock struct {
		LockfileVersion int                  `json:"lockfileVersion"`
		Packages        map[string]lockEntry `json:"packages"`
	}
	if err := json.Unmarshal(b, &lock); err != nil {
		return nil, fmt.Errorf("web/package-lock.json: %w", err)
	}
	rootEntry, ok := lock.Packages[""]
	if lock.LockfileVersion < 2 || !ok {
		return nil, errors.New("web/package-lock.json: lockfileVersion 2 or later with a packages list expected")
	}
	// resolve finds the path of dependency name as seen from the package at path from:
	// its own node_modules, then those of each parent.
	resolve := func(from, name string) (string, bool) {
		for dir := from; ; {
			p := "node_modules/" + name
			if dir != "" {
				p = dir + "/" + p
			}
			if _, ok := lock.Packages[p]; ok {
				return p, true
			}
			if dir == "" {
				return "", false
			}
			if i := strings.LastIndex(dir, "/node_modules/"); i >= 0 {
				dir = dir[:i]
			} else {
				dir = ""
			}
		}
	}
	type edge struct {
		from, name string
		optional   bool
	}
	var queue []edge
	for _, d := range sortedKeys(rootEntry.Dependencies) {
		queue = append(queue, edge{"", d, false})
	}
	reached := map[string]bool{} // path -> reached only through optional dependencies
	for len(queue) > 0 {
		e := queue[0]
		queue = queue[1:]
		path, ok := resolve(e.from, e.name)
		if !ok {
			if e.optional {
				continue
			}
			return nil, fmt.Errorf("web/package-lock.json: %s, needed by %q, is missing", e.name, e.from)
		}
		if opt, seen := reached[path]; seen && (e.optional || !opt) {
			continue
		}
		reached[path] = e.optional
		p := lock.Packages[path]
		for _, d := range sortedKeys(p.Dependencies) {
			queue = append(queue, edge{path, d, e.optional})
		}
		for _, d := range sortedKeys(p.OptionalDependencies) {
			queue = append(queue, edge{path, d, true})
		}
		for _, d := range sortedKeys(p.PeerDependencies) {
			if !p.PeerDependenciesMeta[d].Optional {
				queue = append(queue, edge{path, d, e.optional})
			}
		}
	}
	var out []npmPackage
	// Several installed copies of the same version are one entry of the list.
	seen := map[npmPackage]bool{}
	for path := range reached {
		p := lock.Packages[path]
		name := path[strings.LastIndex(path, "node_modules/")+len("node_modules/"):]
		if !npmLicenceAllowed(name, p.License) {
			return nil, fmt.Errorf("web/package-lock.json: %s %s has licence %q, which is not allowed (prompt 4.3)", name, p.Version, p.License)
		}
		pkg := npmPackage{name, p.Version, p.License}
		if !seen[pkg] {
			seen[pkg] = true
			out = append(out, pkg)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].name != out[j].name {
			return out[i].name < out[j].name
		}
		return out[i].version < out[j].version
	})
	return out, nil
}

// dockerfileArgs reads ARG NAME=value lines of the Dockerfile.
func dockerfileArgs(root string) (map[string]string, error) {
	b, err := os.ReadFile(filepath.Join(root, "Dockerfile")) // #nosec G304 -- fixed path in the repository
	if err != nil {
		return nil, err
	}
	args := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "ARG "); ok {
			if k, v, ok := strings.Cut(rest, "="); ok {
				args[k] = v
			}
		}
	}
	if args["GITLEAKS_VERSION"], err = buildVersion(root, "gitleaks", "github.com/zricethezav/gitleaks/v8"); err != nil {
		return nil, err
	}
	args["BUILDX_VERSION"], err = buildVersion(root, "buildx", "github.com/docker/buildx")
	return args, err
}

// buildVersion returns the version of the module mod in build/<dir>/go.mod, the module a
// program of the images is built from, for example v8.30.1 for gitleaks.
func buildVersion(root, dir, mod string) (string, error) {
	b, err := os.ReadFile(filepath.Join(root, "build", dir, "go.mod")) // #nosec G304 -- fixed paths in the repository
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(strings.TrimPrefix(strings.TrimSpace(line), "require "))
		if len(f) >= 2 && f[0] == mod {
			return f[1], nil
		}
	}
	return "", fmt.Errorf("build/%s/go.mod does not require %s", dir, mod)
}

// goToolchain returns the toolchain of go.mod, for example go1.27.5.
func goToolchain(root string) (string, error) {
	b, err := os.ReadFile(filepath.Join(root, "go.mod")) // #nosec G304 -- fixed path in the repository
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "toolchain "); ok {
			return v, nil
		}
	}
	return "", errors.New("go.mod has no toolchain line")
}

func list(w io.Writer, root string) error {
	type row struct{ path, version, licence string }
	used := map[string][]string{}
	rows := map[string]row{}
	for _, c := range cmds {
		mods, err := modules(root, []string{c.pkg}, true)
		if err != nil {
			return err
		}
		for _, m := range mods {
			lic, err := moduleLicence(m)
			if err != nil {
				return err
			}
			rows[m.Path] = row{m.Path, m.Version, lic}
			used[m.Path] = append(used[m.Path], c.name)
		}
	}
	tc, err := goToolchain(root)
	if err != nil {
		return err
	}
	args, err := dockerfileArgs(root)
	if err != nil {
		return err
	}
	alpine, err := readAlpineList(root)
	if err != nil {
		return err
	}
	npm, err := npmPackages(root)
	if err != nil {
		return err
	}

	fmt.Fprintln(w, "Third-party components of rosdock")
	fmt.Fprintln(w, "Generated by \"go run ./tools/thirdparty write\". Do not edit.")
	fmt.Fprintln(w, "rosdock itself is licensed under the MIT licence (LICENSE).")
	fmt.Fprintln(w, "Licence texts in the images: /usr/share/licenses/.")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Go libraries, compiled into the programs")
	fmt.Fprintln(w)
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "MODULE\tVERSION\tLICENCE\tPROGRAMS")
	fmt.Fprintf(tw, "Go standard library\t%s\tBSD-3-Clause\tserver, agent\n", tc)
	paths := make([]string, 0, len(rows))
	for p := range rows {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	for _, p := range paths {
		r := rows[p]
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", r.path, r.version, r.licence, strings.Join(used[p], ", "))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "JavaScript libraries of the web UI, embedded into rosdock-server")
	fmt.Fprintln(w, "From web/package-lock.json without the development tools. The UI holds only the parts")
	fmt.Fprintln(w, "it uses (the Vue compiler, for example, only runs during the build).")
	fmt.Fprintln(w)
	tw = tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "PACKAGE\tVERSION\tLICENCE")
	for _, p := range npm {
		fmt.Fprintf(tw, "%s\t%s\t%s\n", p.name, p.version, p.licence)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Programs in the images, called but not linked")
	fmt.Fprintln(w)
	tw = tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "PROGRAM\tVERSION\tLICENCE\tIMAGES")
	for _, p := range programs {
		v, ok := args[p.arg]
		if !ok {
			return fmt.Errorf("the Dockerfile has no ARG %s", p.arg)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", p.name, v, p.licence, p.images)
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Alpine packages in rosdock-server: git, its libraries and the CA certificates.")
	fmt.Fprintln(w, "Their versions follow the security updates of Alpine 3.25; each image lists them")
	fmt.Fprintln(w, "in /usr/share/licenses/alpine/packages.tsv. Sources: SOURCE files next to the licences.")
	fmt.Fprintln(w)
	tw = tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "PACKAGE\tLICENCE")
	for _, name := range sortedKeys(alpine) {
		fmt.Fprintf(tw, "%s\t%s\n", name, alpine[name])
	}
	return tw.Flush()
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// readAlpineList reads build/alpine-packages.tsv: name TAB licence.
func readAlpineList(root string) (map[string]string, error) {
	f, err := os.Open(filepath.Join(root, "build", "alpine-packages.tsv")) // #nosec G304 -- fixed path
	if err != nil {
		return nil, err
	}
	defer f.Close()
	out := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, lic, ok := strings.Cut(line, "\t")
		if !ok || name == "" || lic == "" {
			return nil, fmt.Errorf("build/alpine-packages.tsv: bad line %q", line)
		}
		out[name] = lic
	}
	return out, sc.Err()
}

// checkAlpine checks the packages.tsv of an image (name TAB version TAB licence): every
// package must be in build/alpine-packages.tsv with the same licence and have licence texts.
func checkAlpine(file, root string) error {
	want, err := readAlpineList(root)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(file) // #nosec G304 G703 -- path from the CI job
	if err != nil {
		return err
	}
	var problems []string
	n := 0
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		parts := strings.Split(line, "\t")
		if len(parts) != 3 {
			problems = append(problems, fmt.Sprintf("bad line %q", line))
			continue
		}
		n++
		name, lic := parts[0], parts[2]
		w, ok := want[name]
		switch {
		case !ok:
			problems = append(problems, fmt.Sprintf("%s is in the image but not in build/alpine-packages.tsv", name))
		case w != lic:
			problems = append(problems, fmt.Sprintf("%s: licence %q in the image, %q in build/alpine-packages.tsv", name, lic, w))
		}
		if err := hasTexts(root, name); err != nil {
			problems = append(problems, err.Error())
		}
	}
	if n == 0 {
		problems = append(problems, "no packages in "+file)
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "\n"))
	}
	return nil
}

var packageName = regexp.MustCompile(`^[a-z0-9][a-z0-9._+-]*$`)

func hasTexts(root, name string) error {
	if !packageName.MatchString(name) || strings.Contains(name, "..") {
		return fmt.Errorf("%q is not a valid package name", name)
	}
	entries, err := os.ReadDir(filepath.Join(root, "build", "licenses", name))
	if err != nil || len(entries) == 0 {
		return fmt.Errorf("%s: no licence texts in build/licenses/%s", name, name)
	}
	return nil
}

// copyLicenses copies the licence texts of Go and of every module linked into pkgs into
// out/<module path>/. The target platform comes from the environment (GOOS, GOARCH).
func copyLicenses(out string, pkgs []string) error {
	mods, err := modules(".", pkgs, false)
	if err != nil {
		return err
	}
	goroot, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		return err
	}
	if err := copyFiles(strings.TrimSpace(string(goroot)), filepath.Join(out, "go")); err != nil {
		return fmt.Errorf("licences of Go: %w", err)
	}
	for _, m := range mods {
		if err := copyFiles(m.Dir, filepath.Join(out, filepath.FromSlash(m.Path))); err != nil {
			return fmt.Errorf("%s: %w", m.Path, err)
		}
	}
	return nil
}

func copyFiles(src, dst string) error {
	files, err := licenceFiles(src)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		return errors.New("no licence file")
	}
	if err := os.MkdirAll(dst, 0o755); err != nil { // #nosec G301 -- licence texts are public
		return err
	}
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(src, f)) // #nosec G304 -- module cache
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dst, f), b, 0o644); err != nil { // #nosec G306 G703 -- licence texts are public; dst comes from the build script
			return err
		}
	}
	return nil
}
