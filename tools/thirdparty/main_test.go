package main

import (
	"bytes"
	"os"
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

// TestThirdPartyLicensesUpToDate checks that THIRD_PARTY_LICENSES matches the module
// graph, the Dockerfile and build/alpine-packages.tsv (prompt 4.3: generated, in the repo).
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
		t.Errorf("THIRD_PARTY_LICENSES is out of date; run: go run ./tools/thirdparty list > THIRD_PARTY_LICENSES")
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
