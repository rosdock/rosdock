package secrets

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// D-163: a moved password goes into the encrypted .env of the stack; the same name with the same
// value is used again, with another value refused with a free name; never without a confirmed key.
func TestAddToEnv(t *testing.T) {
	t.Parallel()
	f, ctx := start(t), context.Background()
	s := f.service()
	pw := map[string]string{"PW": canary}
	if _, err := s.AddToEnv(ctx, nil, pw); !errors.Is(err, ErrNotReady) {
		t.Errorf("without a key: %v", err)
	}
	if err := s.CreateKey(ctx, "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddToEnv(ctx, nil, pw); !errors.Is(err, ErrNotReady) {
		t.Errorf("before the backup: %v", err)
	}
	if err := errOf(s.ConfirmKey(ctx, ids(f.status(s).Recipients), "admin")); err != nil {
		t.Fatal(err)
	}
	enc, err := s.AddToEnv(ctx, nil, pw)
	if err != nil || !Encrypted(enc) || strings.Contains(string(enc), canary) {
		t.Fatalf("new: %v %.200s", err, enc)
	}
	enc, err = s.AddToEnv(ctx, enc, map[string]string{"TOKEN": "t0k-" + canary, "PW": canary})
	if err != nil {
		t.Fatalf("second: %v", err)
	}
	values, err := s.EnvValues(ctx, enc)
	if err != nil || len(values) != 2 || values["PW"] != canary || values["TOKEN"] != "t0k-"+canary {
		t.Errorf("values: %v %v", values, err)
	}
	if same, err := s.AddToEnv(ctx, enc, pw); err != nil || string(same) != string(enc) {
		t.Errorf("same value: %v", err)
	}
	var taken *NameTakenError
	if _, err := s.AddToEnv(ctx, enc, map[string]string{"PW": "other", "PW_2": "x"}); !errors.As(err, &taken) || taken.Name != "PW" || taken.Free != "PW_3" ||
		strings.Contains(err.Error(), canary) {
		t.Errorf("another value: %v", err)
	}
	// Nothing that would read otherwise in the .env, nor a name that Compose or the shell sets.
	for n, v := range map[string]string{"PW": "a b", "Q": "x\ny", "R": "$x", "S": "", "COMPOSE_FILE": "x", "PATH": "x", "1A": "x"} {
		if _, err := s.AddToEnv(ctx, enc, map[string]string{n: v}); !errors.Is(err, ErrValue) {
			t.Errorf("%s=%q: %v", n, v, err)
		}
	}
	// A plain .env in the repository comes out encrypted, with what it had.
	plain := []byte("# note\nexport A='x y'\nB=\"2\"\n")
	out, err := s.AddToEnv(ctx, plain, pw)
	if err != nil || !Encrypted(out) {
		t.Fatalf("plain: %v", err)
	}
	if values, err := s.EnvValues(ctx, out); err != nil || values["A"] != "x y" || values["B"] != "2" || values["PW"] != canary {
		t.Errorf("plain values: %v %v", values, err)
	}
	var le *LineError
	if _, err := s.AddToEnv(ctx, []byte("A=1\nno equals sign\n"), pw); !errors.As(err, &le) || le.Line != 2 || le.Reason != ReasonLine {
		t.Errorf("broken: %v", err)
	}
}

func TestEnvValues(t *testing.T) {
	got, err := envValues([]byte("# c\n\nA=1\r\nexport B = 'two words' \nC=\"3\"\nD=\nE='x\nexport\tF=6\nexportG=7\n"))
	if err != nil || got["A"] != "1" || got["B"] != "two words" || got["C"] != "3" || got["D"] != "" || got["E"] != "'x" || got["F"] != "6" || got["exportG"] != "7" || len(got) != 7 {
		t.Errorf("%q %v", got, err)
	}
	for _, bad := range []string{"DB_PW: p=1\n", "A=1\nno value\n", "A B=1\n"} {
		if _, err := envValues([]byte(bad)); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}
