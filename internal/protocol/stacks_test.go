package protocol

import (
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
	many := StackScan{Stacks: []StackFolder{{Name: "shop", Files: make([]StackFile, MaxStackFiles+1)}}}
	for name, s := range map[string]StackScan{
		"path":          file(StackFile{Path: "/etc/x", Kind: FileOther}),
		"empty path":    file(StackFile{Kind: FileOther}),
		"control":       file(StackFile{Path: "a\nb", Kind: FileOther}),
		"long path":     file(StackFile{Path: strings.Repeat("a", MaxStackPath+1), Kind: FileOther}),
		"kind":          file(StackFile{Path: "a", Kind: "x"}),
		"size":          file(StackFile{Path: "a", Kind: FileOther, Size: -1}),
		"sum":           file(StackFile{Path: "a", Kind: FileOther, SHA256: "A" + sum[1:]}),
		"secret sum":    file(StackFile{Path: ".env", Kind: FileSecret, SHA256: sum}),
		"name":          {Stacks: []StackFolder{{Name: "../x"}}},
		"twice":         {Stacks: []StackFolder{{Name: "a"}, {Name: "a"}}},
		"file twice":    {Stacks: []StackFolder{{Name: "a", Files: []StackFile{{Path: "a", Kind: FileOther}, {Path: "a", Kind: FileOther}}}}},
		"many files":    many,
		"data":          {Stacks: []StackFolder{{Name: "shop", Data: []string{"/etc"}}}},
		"many data":     {Stacks: []StackFolder{{Name: "shop", Data: make([]string, MaxStackData+1)}}},
		"problem":       {Problem: "x"},
		"dir":           {Dir: "a\x1b"},
		"skipped":       {Skipped: []string{"a\n"}},
		"empty skipped": {Skipped: []string{""}},
	} {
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
	for name, p := range map[string]AdoptReadParams{
		"no files": {Stack: "shop"}, "stack": {Stack: "..", Paths: []string{"a"}}, "twice": {Stack: "shop", Paths: []string{"a", "a"}},
		"absolute": {Stack: "shop", Paths: []string{"/a"}}, "many": {Stack: "shop", Paths: make([]string, MaxReadFiles+1)},
	} {
		if p.Check() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	for name, c := range map[string]StackContents{
		"large":  {Files: []FileContent{{Path: "a", Content: strings.Repeat("x", MaxStackFile+1)}}},
		"utf-8":  {Files: []FileContent{{Path: "a", Content: "\xff"}}},
		"path":   {Files: []FileContent{{Path: ""}}},
		"number": {Files: make([]FileContent, MaxReadFiles+1)},
	} {
		if c.Check() == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}
