package netx

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// forbidden are the ways to open a connection or build a client without this package.
var forbidden = map[string]map[string]bool{
	"net/http": {
		"DefaultClient": true, "DefaultTransport": true, "Get": true, "Head": true, "Post": true,
		"PostForm": true, "Client": true, "Transport": true,
	},
	"net": {
		"Dial": true, "DialTimeout": true, "DialTCP": true, "DialUDP": true, "DialIP": true,
		"DialUnix": true, "Dialer": true,
	},
}

// onlyIn lists packages that may only be imported by one directory.
var onlyIn = map[string]string{
	"github.com/moby/moby/client": "internal/dockerapi",
}

// TestNoOtherClients checks every non-test Go file of the module: outside internal/netx,
// no package builds http.Client or http.Transport values, uses the package-level helpers
// of net/http, or the dialers of net (M-NET-03). Using *http.Client as a type in a
// signature is fine; building one is not.
func TestNoOtherClients(t *testing.T) {
	root := moduleRoot(t)
	fset := token.NewFileSet()
	files := 0
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "node_modules", "testdata", "vendor":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			return err
		}
		files++
		for _, v := range violations(fset, f, filepath.ToSlash(rel)) {
			t.Error(v)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files < 10 {
		t.Fatalf("only %d files checked; wrong root?", files)
	}
}

// TestScannerFindsViolations makes sure the check above would notice.
func TestScannerFindsViolations(t *testing.T) {
	src := `package x
import (
	"net"
	h "net/http"
	"github.com/moby/moby/client"
)
var a = h.DefaultClient
var b = &h.Client{}
var c = new(h.Transport)
func f(cl *h.Client) {
	_, _ = h.Get("http://example.com")
	_, _ = net.Dial("tcp", "x:1")
	_ = net.Dialer{}
	_ = client.New
}`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := violations(fset, f, "internal/other/x.go")
	if len(got) != 7 {
		t.Fatalf("found %d violations, want 7:\n%s", len(got), strings.Join(got, "\n"))
	}
	if got := violations(fset, f, "internal/netx/x.go"); len(got) != 1 { // only the moby import
		t.Errorf("inside netx: %q", got)
	}
}

func violations(fset *token.FileSet, f *ast.File, rel string) []string {
	var out []string
	dir := filepath.ToSlash(filepath.Dir(rel))
	imports := map[string]string{} // local name -> path
	for _, im := range f.Imports {
		path, _ := strconv.Unquote(im.Path.Value)
		if only, ok := onlyIn[path]; ok && dir != only {
			out = append(out, rel+": imports "+path+", which only "+only+" may use")
		}
		name := path[strings.LastIndex(path, "/")+1:]
		if im.Name != nil {
			name = im.Name.Name
		}
		imports[name] = path
	}
	if dir == "internal/netx" {
		return out
	}
	seen := map[token.Pos]bool{}
	check := func(sel *ast.SelectorExpr) {
		id, ok := sel.X.(*ast.Ident)
		if !ok || seen[sel.Pos()] {
			return
		}
		pkg := imports[id.Name]
		if forbidden[pkg][sel.Sel.Name] {
			seen[sel.Pos()] = true
			out = append(out, fset.Position(sel.Pos()).String()+": "+pkg+"."+sel.Sel.Name+" outside internal/netx; use netx")
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.CompositeLit:
			if sel, ok := x.Type.(*ast.SelectorExpr); ok {
				check(sel)
			}
		case *ast.CallExpr:
			if sel, ok := x.Fun.(*ast.SelectorExpr); ok {
				check(sel)
			}
			if id, ok := x.Fun.(*ast.Ident); ok && id.Name == "new" && len(x.Args) == 1 {
				if sel, ok := x.Args[0].(*ast.SelectorExpr); ok {
					check(sel)
				}
			}
		case *ast.SelectorExpr:
			// Package-level values such as http.DefaultClient, used anywhere.
			if x.Sel.Name == "DefaultClient" || x.Sel.Name == "DefaultTransport" {
				check(x)
			}
		}
		return true
	})
	return out
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}
