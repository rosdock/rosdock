package api

import (
	"encoding/json"
	"strings"
	"testing"
)

// A list of the deploy body is decoded one entry at a time and refused past the limit, so that a
// small body of empty objects cannot grow a large slice (separate review, L4).
func TestDeployInputBounded(t *testing.T) {
	var in DeployInput
	if err := json.Unmarshal([]byte(`{"allowed":[{"service":"app","kind":"privileged"}],"overwrite":null}`), &in); err != nil ||
		len(in.Allowed) != 1 || in.Overwrite != nil {
		t.Fatalf("%+v %v", in, err)
	}
	many := `{"allowed":[` + strings.TrimSuffix(strings.Repeat("{},", 513), ",") + `]}`
	if err := json.Unmarshal([]byte(many), &in); err == nil {
		t.Fatal("513 entries taken")
	}
	for _, bad := range []string{`{"allowed":{}}`, `{"allowed":[{"x":1}]}`, `{"overwrite":[1]}`} {
		if err := json.Unmarshal([]byte(bad), &in); err == nil {
			t.Errorf("%s taken", bad)
		}
	}
}
