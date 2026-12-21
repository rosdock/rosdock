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
	if _, _, err := s.AddToEnv(ctx, nil, "PW", canary); !errors.Is(err, ErrNotReady) {
		t.Errorf("without a key: %v", err)
	}
	if err := s.CreateKey(ctx, "admin"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.AddToEnv(ctx, nil, "PW", canary); !errors.Is(err, ErrNotReady) {
		t.Errorf("before the backup: %v", err)
	}
	if err := errOf(s.ConfirmKey(ctx, ids(f.status(s).Recipients), "admin")); err != nil {
		t.Fatal(err)
	}
	enc, reused, err := s.AddToEnv(ctx, nil, "PW", canary)
	if err != nil || reused || !Encrypted(enc) || strings.Contains(string(enc), canary) {
		t.Fatalf("new: %v %v %.200s", reused, err, enc)
	}
	enc, reused, err = s.AddToEnv(ctx, enc, "TOKEN", "t0k-"+canary)
	if err != nil || reused {
		t.Fatalf("second: %v %v", reused, err)
	}
	values, err := s.EnvValues(ctx, enc)
	if err != nil || len(values) != 2 || values["PW"] != canary || values["TOKEN"] != "t0k-"+canary {
		t.Errorf("values: %v %v", values, err)
	}
	same, reused, err := s.AddToEnv(ctx, enc, "PW", canary)
	if err != nil || !reused || string(same) != string(enc) {
		t.Errorf("same value: %v %v", reused, err)
	}
	var taken *NameTakenError
	if _, _, err := s.AddToEnv(ctx, enc, "PW", "other"); !errors.As(err, &taken) || taken.Free != "PW_2" || strings.Contains(err.Error(), canary) {
		t.Errorf("another value: %v", err)
	}
	// A plain .env in the repository comes out encrypted, with what it had.
	plain := []byte("# note\nexport A='x y'\nB=\"2\"\n")
	out, _, err := s.AddToEnv(ctx, plain, "PW", canary)
	if err != nil || !Encrypted(out) {
		t.Fatalf("plain: %v", err)
	}
	if values, err := s.EnvValues(ctx, out); err != nil || values["A"] != "x y" || values["B"] != "2" || values["PW"] != canary {
		t.Errorf("plain values: %v %v", values, err)
	}
	var le *LineError
	if _, _, err := s.AddToEnv(ctx, []byte("A=1\nno equals sign\n"), "PW", canary); !errors.As(err, &le) || le.Line != 2 || le.Reason != ReasonLine {
		t.Errorf("broken: %v", err)
	}
}

func TestEnvValues(t *testing.T) {
	got, err := envValues([]byte("# c\n\nA=1\r\nexport B = 'two words' \nC=\"3\"\nD=\nE='x\n"))
	if err != nil || got["A"] != "1" || got["B"] != "two words" || got["C"] != "3" || got["D"] != "" || got["E"] != "'x" || len(got) != 5 {
		t.Errorf("%q %v", got, err)
	}
}
