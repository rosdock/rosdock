package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// While a save or restore runs, another is answered at once with editor.busy, before its body
// is read: waiting, it would run into the ReadTimeout of the server (M-AVAIL-01).
func TestEditorBusy(t *testing.T) {
	x := &StacksAPI{}
	if !x.saving.take() {
		t.Fatal("the slot is taken at the start")
	}
	for name, h := range map[string]http.HandlerFunc{"save": x.Save, "restore": x.Restore} {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPut, "/api/stacks/h/s/files", strings.NewReader(`{}`))
		r.Header.Set("Content-Type", "application/json")
		h(w, r)
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), CodeEditorBusy) {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
	x.saving.free()
	if !x.saving.take() {
		t.Error("the slot is not free again")
	}
}
