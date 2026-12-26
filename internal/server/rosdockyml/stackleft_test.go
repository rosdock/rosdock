package rosdockyml

import (
	"slices"
	"strings"
	"testing"
)

func TestDropStack(t *testing.T) {
	src := []byte("# Settings of nas\ntimezone: Europe/Berlin\n")
	out, err := AddMoved(src, "paperless", "compose.yaml", "DB_PASSWORD")
	if err != nil {
		t.Fatal(err)
	}
	if out, err = AddMoved(out, "paperless-ngx", "compose.yaml", "API_KEY"); err != nil {
		t.Fatal(err)
	}
	if out, err = Hide(out, IgnoreFile, "paperless/config/app.yaml", "repo.secret", "a test value"); err != nil {
		t.Fatal(err)
	}
	if out, err = Hide(out, IgnoreVolume, "paperless_data", "volume.unused", "kept on purpose"); err != nil {
		t.Fatal(err)
	}
	left, err := LeftOf(out, "paperless")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(left.Moved["compose.yaml"], []string{"DB_PASSWORD"}) || len(left.Moved) != 1 ||
		len(left.Hidden) != 1 || left.Hidden["config/app.yaml"].Reason != "a test value" {
		t.Fatalf("%+v", left)
	}
	dropped, err := DropStack(out, "paperless")
	if err != nil {
		t.Fatal(err)
	}
	c := configOf(t, map[string]string{AgentPath("nas"): string(dropped)})
	if got := c.MovedOfStack("nas", "paperless"); len(got) != 0 {
		t.Fatalf("moved names left: %v\n%s", got, dropped)
	}
	// Only the stack of that name: another one whose name starts the same keeps its own, and a
	// hidden volume is no file of a stack.
	if got := c.Moved("nas", "paperless-ngx", "compose.yaml"); !slices.Equal(got, []string{"API_KEY"}) {
		t.Fatalf("%v\n%s", got, dropped)
	}
	if !strings.Contains(string(dropped), "paperless_data") || strings.Contains(string(dropped), "files:") ||
		!strings.HasPrefix(string(dropped), "# Settings of nas") {
		t.Fatalf("%s", dropped)
	}
	if again, err := DropStack(dropped, "paperless"); err != nil || string(again) != string(dropped) {
		t.Fatalf("dropping what is not there changed the file: %v\n%s", err, again)
	}
	all, err := DropStack(dropped, "paperless-ngx")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(all), "moved_secrets") {
		t.Fatalf("%s", all)
	}
	if left, err := LeftOf(nil, "paperless"); err != nil || !left.Empty() {
		t.Fatalf("an empty file: %+v %v", left, err)
	}
}

// What a stack left goes into another file under another name and reads back the same; a path
// it held before is replaced.
func TestPutStack(t *testing.T) {
	left := StackLeft{Moved: map[string][]string{"config/app.yaml": {"DB", "API"}}, Hidden: map[string]IgnoreEntry{"notes.md": {Codes: []string{"repo.secret"}, Reason: "a test value"}}}
	out, err := PutStack([]byte("# kept\n"), "web-2026-12-26", left)
	if err != nil {
		t.Fatal(err)
	}
	got, err := LeftOf(out, "web-2026-12-26")
	if err != nil || !slices.Equal(got.Moved["config/app.yaml"], []string{"API", "DB"}) || got.Hidden["notes.md"].Reason != "a test value" ||
		!strings.HasPrefix(string(out), "# kept") {
		t.Fatalf("%+v %v\n%s", got, err, out)
	}
	if out, err = PutStack(out, "web-2026-12-26", StackLeft{Moved: map[string][]string{"config/app.yaml": {"OTHER"}}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := LeftOf(out, "web-2026-12-26"); !slices.Equal(got.Moved["config/app.yaml"], []string{"OTHER"}) || len(got.Hidden) != 1 {
		t.Fatalf("%+v\n%s", got, out)
	}
	if _, err := PutStack([]byte("moved_secrets: [x"), "web", left); err == nil {
		t.Fatal("an unreadable file took it")
	}
	if !Blank([]byte("# only\n\n")) || Blank(out) {
		t.Fatal("Blank")
	}
}
