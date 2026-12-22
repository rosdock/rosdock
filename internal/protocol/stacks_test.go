package protocol

import (
	"fmt"
	"strings"
	"testing"
)

// Threat model A6: what an agent says about its stacks is checked before anything uses it.
func TestStackScanCheck(t *testing.T) {
	sum := strings.Repeat("a", 64)
	file := func(f StackFile) StackScan {
		return StackScan{Dir: "/d", Stacks: []StackFolder{{Name: "shop", Files: []StackFile{f}}}}
	}
	ok := file(StackFile{Path: "a/b.yaml", Kind: FileOther, Size: 1, SHA256: sum})
	if err := ok.Check(); err != nil {
		t.Fatal(err)
	}
	unclear := StackScan{Dir: "/d", Stacks: []StackFolder{{Name: "a", Unclear: true, Cause: "b", Files: []StackFile{{Path: "x.conf", Kind: FileSecret}, {Path: "compose.yaml", Kind: FileCompose, SHA256: sum}}}}}
	if err := unclear.Check(); err != nil {
		t.Errorf("unclear: %v", err)
	}
	withCompose := func(compose ...string) StackScan {
		return StackScan{Dir: "/d", Stacks: []StackFolder{{Name: "shop", Compose: compose, Files: []StackFile{
			{Path: "compose.yaml", Kind: FileCompose}, {Path: "credentials.yaml", Kind: FileSecret, Compose: true}, {Path: "x.yaml", Kind: FileOther},
		}}}}
	}
	if s := withCompose("credentials.yaml", "compose.yaml"); s.Check() != nil {
		t.Error("the Compose files in their order were refused")
	}
	// n different valid files, so that only their number can be wrong.
	number := func(n int) StackScan {
		f := StackFolder{Name: "shop"}
		for i := range n {
			f.Files = append(f.Files, StackFile{Path: fmt.Sprint("f", i), Kind: FileOther})
		}
		return StackScan{Dir: "/d", Stacks: []StackFolder{f}}
	}
	if full := number(MaxStackFiles); full.Check() != nil {
		t.Error("the largest number of files was refused")
	}
	folders := StackFolder{Name: "shop"}
	for i := range MaxStackData + 1 {
		folders.Data = append(folders.Data, fmt.Sprint("d", i))
	}
	for name, s := range map[string]StackScan{
		"path":          file(StackFile{Path: "/etc/x", Kind: FileOther}),
		"parent":        file(StackFile{Path: "a/../../b", Kind: FileOther}),
		"empty path":    file(StackFile{Kind: FileOther}),
		"control":       file(StackFile{Path: "a\nb", Kind: FileOther}),
		"long path":     file(StackFile{Path: strings.Repeat("a", MaxStackPath+1), Kind: FileOther}),
		"kind":          file(StackFile{Path: "a", Kind: "x"}),
		"size":          file(StackFile{Path: "a", Kind: FileOther, Size: -1}),
		"sum":           file(StackFile{Path: "a", Kind: FileOther, SHA256: "A" + sum[1:]}),
		"secret sum":    file(StackFile{Path: ".env", Kind: FileSecret, SHA256: sum}),
		"compose flag":  file(StackFile{Path: "a.yaml", Kind: FileConfig, Compose: true}),
		"name":          {Stacks: []StackFolder{{Name: "../x"}}},
		"twice":         {Stacks: []StackFolder{{Name: "a"}, {Name: "a"}}},
		"file twice":    {Stacks: []StackFolder{{Name: "a", Files: []StackFile{{Path: "a", Kind: FileOther}, {Path: "a", Kind: FileOther}}}}},
		"many files":    number(MaxStackFiles + 1),
		"data":          {Stacks: []StackFolder{{Name: "shop", Data: []string{"/etc"}}}},
		"many data":     {Stacks: []StackFolder{folders}},
		"problem":       {Problem: "x"},
		"dir":           {Dir: "a\x1b"},
		"skipped":       {Skipped: []string{"a\n"}},
		"empty skipped": {Skipped: []string{""}},
		"no dir":        {},
		"compose other": withCompose("x.yaml"),
		"compose gone":  withCompose("y.yaml"),
		"compose twice": withCompose("compose.yaml", "compose.yaml"),
		"relative dir":  {Dir: "opt/docker"},
		"unclean dir":   {Dir: "/opt/../etc"},
		"cause, clear":  {Stacks: []StackFolder{{Name: "a", Cause: "b"}}},
		"cause itself":  {Stacks: []StackFolder{{Name: "a", Unclear: true, Cause: "a"}}},
		"cause name":    {Stacks: []StackFolder{{Name: "a", Unclear: true, Cause: "../b"}}},
		"unclear read":  {Stacks: []StackFolder{{Name: "a", Unclear: true, Files: []StackFile{{Path: "x.conf", Kind: FileOther, SHA256: sum}}}}},
	} {
		if s.Dir == "" && name != "no dir" {
			s.Dir = "/d" // so that only the named fault can be the reason
		}
		if s.Check() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

func TestAdoptReadCheck(t *testing.T) {
	ok := AdoptReadParams{Stack: "shop", Paths: []string{"compose.yaml", "a/b"}}
	if err := ok.Check(); err != nil {
		t.Fatal(err)
	}
	paths, contents := []string{}, StackContents{}
	for i := range MaxReadFiles + 1 {
		paths = append(paths, fmt.Sprint("f", i))
		contents.Files = append(contents.Files, FileContent{Path: paths[i]})
	}
	for name, p := range map[string]AdoptReadParams{
		"no files": {Stack: "shop"}, "stack": {Stack: "..", Paths: []string{"a"}}, "twice": {Stack: "shop", Paths: []string{"a", "a"}},
		"absolute": {Stack: "shop", Paths: []string{"/a"}}, "many": {Stack: "shop", Paths: paths}, "parent": {Stack: "shop", Paths: []string{"../a"}},
		"variants without env": {Stack: "shop", Paths: []string{".env.production"}, EnvVariants: true},
	} {
		if p.Check() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	for name, c := range map[string]StackContents{
		"large":  {Files: []FileContent{{Path: "a", Content: strings.Repeat("x", MaxStackFile+1)}}},
		"utf-8":  {Files: []FileContent{{Path: "a", Content: "\xff"}}},
		"path":   {Files: []FileContent{{Path: ""}}},
		"number": contents,
	} {
		if c.Check() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// Environment files go into the repository only encrypted, variants such as .env.production too;
// templates, copies and files of other formats do not count (D-165).
func TestEnvFile(t *testing.T) {
	for p, want := range map[string]bool{
		".env": true, "a/b/.env": true, "db.env": true, "_secrets.env": true, "conf/DB.ENV": true,
		".env.production": true, "a/.env.local": true, ".env.prod.local": true, ".ENV.Staging": true, "db.env.local": true, ".env.docker_dev-2": true,
		".env.example": false, ".env.local.example": false, ".env.example.local": false, "db.env.sample": false, ".env.dist": false, ".env.template": false,
		".env.bak": false, ".env.production.old": false, ".env.prod~": false, ".env.prod.swp": false,
		".env.json": false, ".env.yaml": false, "app.env.yml": false, ".env.sh": false, "app.env.properties": false, "x.env.txt": false,
		".envrc": false, ".env-prod": false, ".env.": false, ".env..x": false, ".env.a b": false, "env": false, "environment.yaml": false, "x.environment": false,
	} {
		if EnvFile(p) != want {
			t.Errorf("%q: %v", p, !want)
		}
	}
}

// EnvVariant: the environment files that agents before D-165 did not read.
func TestEnvVariant(t *testing.T) {
	for p, want := range map[string]bool{".env": false, "db.env": false, "a/.env.production": true, "DB.ENV.local": true, ".env.example": false} {
		if EnvVariant(p) != want {
			t.Errorf("%q: %v", p, !want)
		}
	}
}
