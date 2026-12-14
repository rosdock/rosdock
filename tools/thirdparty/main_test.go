package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const root = "../.."

func TestClassify(t *testing.T) {
	cases := map[string][]string{
		"Apache License\n Version 2.0, January 2004":                                       {"Apache-2.0"},
		"Permission is hereby granted, free of charge, to any person":                      {"MIT"},
		"Redistribution and use in source and binary forms ... Neither the name of Google": {"BSD-3-Clause"},
		"Redistribution and use in source and binary forms, with or without modification":  {"BSD-2-Clause"},
		"Mozilla Public License Version 2.0":                                               {"MPL-2.0"},
		"GNU GENERAL PUBLIC LICENSE Version 2":                                             nil,
	}
	for text, want := range cases {
		if got := classify(text); !slices.Equal(got, want) {
			t.Errorf("classify(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestLicenceAllowed(t *testing.T) {
	for expr, want := range map[string]bool{
		"MIT":                           true,
		"Apache-2.0 AND BSD-3-Clause":   true,
		"(MIT OR GPL-3.0-or-later)":     true,
		"MIT AND GPL-3.0-only":          false,
		"BlueOak-1.0.0":                 false,
		"GPL-2.0-only OR LGPL-2.1-only": false,
		"":                              false,
		"SEE LICENSE IN LICENSE.md":     false,
	} {
		if got := licenceAllowed(expr); got != want {
			t.Errorf("licenceAllowed(%q) = %v, want %v", expr, got, want)
		}
	}
}

// TestNpmPackages: what package.json depends on, followed through the lockfile as Node
// resolves it; development tools and optional peers are left out, and a shipped package with
// a licence that is not allowed stops the list.
func TestNpmPackages(t *testing.T) {
	dir := t.TempDir()
	write := func(lock string) {
		if err := os.MkdirAll(filepath.Join(dir, "web"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "web", "package-lock.json"), []byte(lock), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"lockfileVersion": 3, "packages": {
		"": {"name": "rosdock-web", "dependencies": {"vue": "3.5.0", "router": "5.0.0"}, "devDependencies": {"eslint": "10.0.0"}},
		"node_modules/vue": {"version": "3.5.0", "license": "MIT", "dependencies": {"c": "^1"}},
		"node_modules/c": {"version": "2.0.0", "license": "MIT"},
		"node_modules/vue/node_modules/c": {"version": "1.0.0", "license": "ISC"},
		"node_modules/router": {"version": "5.0.0", "license": "MIT",
			"dependencies": {"vue": "^3"}, "optionalDependencies": {"fsevents": "^2", "gone": "^1"},
			"peerDependencies": {"vite": "*", "p": "*"}, "peerDependenciesMeta": {"vite": {"optional": true}}},
		"node_modules/fsevents": {"version": "2.3.3", "license": "MIT", "optional": true},
		"node_modules/p": {"version": "1.0.0", "license": "0BSD"},
		"node_modules/vite": {"version": "8.0.0", "license": "MIT", "dev": true, "optionalDependencies": {"bin": "1"}},
		"node_modules/bin": {"version": "1.0.0", "license": "GPL-3.0-only", "optional": true},
		"node_modules/eslint": {"version": "10.0.0", "license": "MIT", "dev": true},
		"node_modules/minimatch": {"version": "10.0.0", "license": "BlueOak-1.0.0", "devOptional": true}}}`)
	got, err := npmPackages(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []npmPackage{{"c", "1.0.0", "ISC"}, {"fsevents", "2.3.3", "MIT"}, {"p", "1.0.0", "0BSD"}, {"router", "5.0.0", "MIT"}, {"vue", "3.5.0", "MIT"}}
	if !slices.Equal(got, want) {
		t.Errorf("npmPackages = %v, want %v", got, want)
	}
	for _, bad := range []string{
		`{"lockfileVersion": 3, "packages": {"": {"dependencies": {"x": "1"}}, "node_modules/x": {"version": "1", "license": "GPL-3.0-only"}}}`,
		`{"lockfileVersion": 3, "packages": {"": {"dependencies": {"x": "1"}}, "node_modules/x": {"version": "1"}}}`,
		`{"lockfileVersion": 3, "packages": {"": {"dependencies": {"x": "1"}}}}`,
		`{"lockfileVersion": 1, "dependencies": {}}`,
	} {
		write(bad)
		if _, err := npmPackages(dir); err == nil {
			t.Errorf("accepted: %s", bad)
		}
	}
}

// TestThirdPartyLicensesUpToDate checks that THIRD_PARTY_LICENSES matches the module
// graph, web/package-lock.json, the Dockerfile and build/alpine-packages.tsv (prompt 4.3: generated, in the repo).
func TestThirdPartyLicensesUpToDate(t *testing.T) {
	var buf bytes.Buffer
	if err := list(&buf, root); err != nil {
		t.Fatal(err)
	}
	have, err := os.ReadFile(filepath.Join(root, "THIRD_PARTY_LICENSES"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(have, buf.Bytes()) {
		t.Errorf("THIRD_PARTY_LICENSES is out of date; run: go run ./tools/thirdparty write")
	}
}

// TestStandardLibraryOnly: Renovate runs this tool after every update (renovate.json,
// postUpgradeTasks) in a checkout that already holds the new versions. With only the
// standard library no code of a dependency runs there, whatever an update brings.
func TestStandardLibraryOnly(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", ".").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range strings.Fields(string(out)) {
		if p != "github.com/rosdock/rosdock/tools/thirdparty" {
			t.Errorf("tools/thirdparty imports %s; it may use only the standard library", p)
		}
	}
}

// TestReplaceFile: the file is replaced whole, and no temporary file stays.
func TestReplaceFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "THIRD_PARTY_LICENSES")
	if err := os.WriteFile(path, []byte("old\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := replaceFile(path, []byte("new\n")); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "new\n" {
		t.Fatalf("got %q, %v", b, err)
	}
	if _, err := os.Stat(path + ".new"); !os.IsNotExist(err) {
		t.Errorf("the temporary file stayed: %v", err)
	}
	if err := replaceFile(filepath.Join(dir, "missing", "x"), []byte("x")); err == nil {
		t.Error("a file in a missing folder was written")
	}
}

// TestLicenceTexts: every program and every Alpine package has its licence texts.
func TestLicenceTexts(t *testing.T) {
	for _, p := range programs {
		if err := hasTexts(root, p.licenceDir); err != nil {
			t.Error(err)
		}
	}
	alpine, err := readAlpineList(root)
	if err != nil {
		t.Fatal(err)
	}
	for name := range alpine {
		if err := hasTexts(root, name); err != nil {
			t.Error(err)
		}
	}
	// GPL and LGPL packages say where their source is.
	for name, lic := range alpine {
		if strings.Contains(lic, "GPL") {
			if _, err := os.Stat(filepath.Join(root, "build", "licenses", name, "SOURCE")); err != nil {
				t.Errorf("%s (%s) has no SOURCE note", name, lic)
			}
		}
	}
}

func TestCheckAlpine(t *testing.T) {
	dir := t.TempDir()
	write := func(content string) string {
		p := filepath.Join(dir, "packages.tsv")
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if err := checkAlpine(write("git\t2.56.1-r0\tGPL-2.0-only\nmusl\t1.2.6-r7\tMIT\n"), root); err != nil {
		t.Errorf("valid list: %v", err)
	}
	for _, bad := range []string{
		"busybox\t1.37.0-r0\tGPL-2.0-only\n", // not in the list
		"git\t2.56.1-r0\tMIT\n",              // other licence
		"",                                   // empty
		"git 2.56.1-r0 GPL-2.0-only\n",       // wrong format
		"../../etc\t1\tMIT\n",                // path in the name
	} {
		if err := checkAlpine(write(bad), root); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// The font licence holds only for the font packages of the UI (prompt 4.3, D-107).
func TestFontLicenceOnlyForFonts(t *testing.T) {
	for _, c := range []struct {
		name, licence string
		want          bool
	}{
		{"@fontsource-variable/inter", "OFL-1.1", true},
		{"@fontsource/ibm-plex-mono", "OFL-1.1", true},
		{"@fontsource/ibm-plex-mono", "MIT", true},
		{"left-pad", "OFL-1.1", false},
		{"@fontsource-evil/x", "OFL-1.1", false},
		{"@fontsource/x", "GPL-3.0", false},
		{"@fontsource/x", "OFL-1.1 AND GPL-3.0", false},
	} {
		if got := npmLicenceAllowed(c.name, c.licence); got != c.want {
			t.Errorf("npmLicenceAllowed(%q, %q) = %v, want %v", c.name, c.licence, got, c.want)
		}
	}
}
