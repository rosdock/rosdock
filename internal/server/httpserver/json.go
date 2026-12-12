package httpserver

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
)

// APIError is the body of every error answer of the API (architecture 10): a code the UI
// translates, with parameters, never with paths or stack traces (prompt 5.10, M-UI-03).
type APIError struct {
	Code   string            `json:"code"`
	Params map[string]string `json:"params,omitempty"`
}

// WriteJSON writes v as JSON with status.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, "http.internal", nil)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(append(b, '\n'))
}

// WriteError writes the error code with status.
func WriteError(w http.ResponseWriter, status int, code string, params map[string]string) {
	b, _ := json.Marshal(struct {
		Error APIError `json:"error"`
	}{APIError{Code: code, Params: params}})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(append(b, '\n'))
}

// ReadJSON reads one JSON object of at most limit bytes into v. Unknown fields, a second
// value, another content type or a larger body are refused (architecture 10). On failure it
// writes the error answer itself and returns false.
func ReadJSON(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		WriteError(w, http.StatusUnsupportedMediaType, "http.content_type", nil)
		return false
	}
	body := http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			WriteError(w, http.StatusRequestEntityTooLarge, "http.too_large", nil)
		} else {
			WriteError(w, http.StatusBadRequest, "http.bad_json", nil)
		}
		return false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			WriteError(w, http.StatusRequestEntityTooLarge, "http.too_large", nil)
		} else {
			WriteError(w, http.StatusBadRequest, "http.bad_json", nil)
		}
		return false
	}
	return true
}
