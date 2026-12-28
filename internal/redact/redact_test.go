package redact

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestName(t *testing.T) {
	r, err := New([]string{"*apikey*", "dsn"})
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]bool{
		"PASSWORD": true, "db_password_file": true, "MYSQL_ROOT_PASSWORD": true, "Secret": true, "x-api-token": true,
		"traefik.http.middlewares.a.basicauth.users": true, "AUTH_USERS": true, "auth.users": true, "key": true,
		"monkey":        true, // *key* hides more than needed; harmless
		"STRIPE_APIKEY": true, "dsn": true, "DSN": true, "my_dsn": false,
		"HOME": false, "PATH": false, "user": false, "authors": false, "": false,
	} {
		if got := r.Name(name); got != want {
			t.Errorf("Name(%q) = %v, want %v", name, got, want)
		}
	}
	if !slices.Equal(r.Extra(), []string{"*apikey*", "dsn"}) {
		t.Errorf("Extra = %v", r.Extra())
	}
}

func TestPatterns(t *testing.T) {
	for _, p := range []string{"", "*", "**", "a b", "a/b", "ä*", strings.Repeat("a", 129), "a?b", "[a]"} {
		if err := CheckPattern(p); !errors.Is(err, ErrPattern) {
			t.Errorf("CheckPattern(%q) = %v", p, err)
		}
	}
	for _, p := range []string{"a", "*a*", "db.dsn", "x_y-z*", strings.Repeat("a", 128)} {
		if err := CheckPattern(p); err != nil {
			t.Errorf("CheckPattern(%q) = %v", p, err)
		}
	}
	many := make([]string, MaxPatterns+1)
	for i := range many {
		many[i] = "a"
	}
	if _, err := New(many); !errors.Is(err, ErrPattern) {
		t.Errorf("too many patterns: %v", err)
	}
}

func TestGlob(t *testing.T) {
	for _, c := range []struct {
		pattern, s string
		want       bool
	}{
		{"abc", "abc", true}, {"abc", "abcd", false},
		{"a*", "abc", true}, {"*c", "abc", true}, {"*c", "ab", false},
		{"a*c", "ac", true}, {"a*c", "abbc", true}, {"a*c", "abcb", false},
		{"*b*", "b", true}, {"*b*b*", "bb", true}, {"*b*b*", "b", false},
		{"a*a", "a", false}, {"a*a", "aa", true}, {"*auth*users*", "basicauth.users", true},
		{"*auth*users*", "usersauth", false},
	} {
		if got := glob(strings.Split(c.pattern, "*"), c.s); got != c.want {
			t.Errorf("glob(%q, %q) = %v", c.pattern, c.s, got)
		}
	}
}

func TestEnv(t *testing.T) {
	r := Default()
	for in, want := range map[string]string{
		"HOME=/root":                  "HOME=***",
		"DB_PASSWORD=x":               "DB_PASSWORD=***",
		"EMPTY=":                      "EMPTY=***",
		"A=b=c":                       "A=***",
		"VIRTUAL_HOST=a.example.org":  "VIRTUAL_HOST=a.example.org",
		"VIRTUAL_PORT=8080":           "VIRTUAL_PORT=8080",
		"VIRTUAL_PATH=/x":             "VIRTUAL_PATH=/x",
		"LETSENCRYPT_HOST=a.example":  "LETSENCRYPT_HOST=a.example",
		"virtual_host=x":              "virtual_host=***", // the fixed names only, in their case
		"LETSENCRYPT_EMAIL=a@example": "LETSENCRYPT_EMAIL=***",
		"UNSET":                       "UNSET",
		// Names stay visible, also a strange one: a reveal finds the entry by its name.
		"https://token:abc=def@x": "https://token:abc=***",
	} {
		if got := r.Env(in); got != want {
			t.Errorf("Env(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestLabelAndOption(t *testing.T) {
	r := Default()
	for _, c := range [][3]string{
		{"traefik.http.middlewares.a.basicauth.users", "admin:$apr1$x", Mask},
		{"com.example.api_token", "t", Mask},
		{"traefik.http.routers.a.rule", "Host(`a.example.org`)", "Host(`a.example.org`)"},
		{"backup.target", "s3://user:pw@example.org/b", "s3://user:***@example.org/b"},
	} {
		if got := r.Label(c[0], c[1]); got != c[2] {
			t.Errorf("Label(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
	for _, c := range [][3]string{
		{"o", "addr=10.0.0.1,username=u,password=p,a,b,vers=3", "addr=10.0.0.1,username=u,password=***"},
		{"o", "addr=10.0.0.1,vers=3", "addr=10.0.0.1,vers=3"},
		{"splunk-token", "abc", Mask},
		{"device", "//server/share", "//server/share"},
		{"o", "url=https://u:p@x/,secret=a", "url=https://u:***@x/,secret=***"},
		// The hidden name cuts the password of a URL.
		{"o", "https://token:abcd==@x/", "https://***=***"},
		{"o", "url=https://u:p,token=x@h", "url=https://***=***"},
		// Without a user part the host stays visible.
		{"o", "url=redis://db:6379,password=x", "url=redis://db:6379,password=***"},
	} {
		if got := r.Option(c[0], c[1]); got != c[2] {
			t.Errorf("Option(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

func TestURLs(t *testing.T) {
	for in, want := range map[string]string{
		"https://user:pw@example.org/x":           "https://user:***@example.org/x",
		"https://user:p@ss@example.org/x":         "https://user:***@example.org/x",
		"redis://:pw@redis:6379":                  "redis://:***@redis:6379",
		"https://ghp_abcdef@github.com/a/b.git":   "https://***@github.com/a/b.git",
		"https://example.org/a@b":                 "https://example.org/a@b",
		"see https://a:b@x and http://c:d@y here": "see https://a:***@x and http://c:***@y here",
		"no url user:pw@host":                     "no url user:pw@host",
		"https://user:pw@":                        "https://user:***@",
	} {
		if got := URLs(in); got != want {
			t.Errorf("URLs(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestArgs(t *testing.T) {
	r := Default()
	for _, c := range []struct {
		in, want []string
	}{
		{nil, nil},
		{[]string{"nginx", "-g", "daemon off;"}, []string{"nginx", "-g", "daemon off;"}},
		{[]string{"--password=a b"}, []string{"--password=***"}},
		{[]string{"--password", "a b", "--port", "80"}, []string{"--password", Mask, "--port", "80"}},
		{[]string{"-token", "x"}, []string{"-token", Mask}},
		{[]string{"server", "--api-key=x", "--log-level=debug"}, []string{"server", "--api-key=***", "--log-level=debug"}},
		{[]string{"PASSWORD=x", "y"}, []string{"PASSWORD=***", "y"}},
		// A pair inside the value of another (found by the AI review).
		{[]string{"app", "--env=DB_PASSWORD=x", "--define=API_TOKEN=y"}, []string{"app", "--env=DB_PASSWORD=***", "--define=API_TOKEN=***"}},
		{[]string{"sh", "-c", "app --env=DB_PASSWORD=x -v"}, []string{"sh", "-c", "app --env=DB_PASSWORD=*** -v"}},
		{[]string{"app", "--opt=a=b"}, []string{"app", "--opt=a=b"}},
		{[]string{"--password"}, []string{"--password"}},
		{[]string{"--password", "--secret", "x"}, []string{"--password", Mask, Mask}},
		{[]string{"--password", "--port", "80"}, []string{"--password", Mask, "80"}},
		{[]string{"api_key", "x"}, []string{"api_key", "x"}}, // a bare name, no flag
		{[]string{"--password=a;b"}, []string{"--password=***"}},
		{[]string{"sh", "-c", "exec app --secret=s1 --user u --password s2 && echo ok"},
			[]string{"sh", "-c", "exec app --secret=*** --user u --password *** && echo ok"}},
		{[]string{"sh", "-c", `app --password "a b c" -v`}, []string{"sh", "-c", "app --password *** -v"}},
		{[]string{"sh", "-c", `app --password="a b" -v`}, []string{"sh", "-c", "app --password=*** -v"}},
		{[]string{"sh", "-c", `app --password "unclosed rest`}, []string{"sh", "-c", "app --password ***"}},
		{[]string{"sh", "-c", "export DB_PASSWORD=x;run"}, []string{"sh", "-c", "export DB_PASSWORD=***"}},
		{[]string{"sh", "-c", "app --password"}, []string{"sh", "-c", "app --password"}},
		{[]string{"curl", "https://u:pw@example.org"}, []string{"curl", "https://u:***@example.org"}},
		{[]string{"CMD-SHELL", "wget -q --header 'X-Token: t' http://a"}, []string{"CMD-SHELL", "wget -q --header 'X-Token: ***' http://a"}},
		{[]string{"curl", "-H", "X-Api-Key: k1", "http://a"}, []string{"curl", "-H", "X-Api-Key: ***", "http://a"}},
		{[]string{"curl", "-H", "Authorization: Basic YWJj", "http://a"}, []string{"curl", "-H", "Authorization: ***", "http://a"}},
		// Without a "b" anywhere (found by the AI review): the header is hidden all the same.
		{[]string{"curl", "-H", "Authorization: token xyz", "http://a"}, []string{"curl", "-H", "Authorization: ***", "http://a"}},
		{[]string{"sh", "-c", "wget --header='authorization: token xyz' http://a"}, []string{"sh", "-c", "wget --header='authorization: ***' http://a"}},
		{[]string{"sh", "-c", `curl -H "Authorization: Bearer abc" http://a`}, []string{"sh", "-c", `curl -H "Authorization: ***" http://a`}},
		{[]string{"sh", "-c", "curl --oauth2-bearer x; echo bearer abc"}, []string{"sh", "-c", "curl --oauth2-bearer *** echo bearer ***"}},
		{[]string{"app", "--image=a/monkey:1"}, []string{"app", "--image=a/monkey:1"}},
		{[]string{"sh", "-c", `su app -c "run --password 'a b' -v"`}, []string{"sh", "-c", `su app -c "run --password *** -v"`}},
		{[]string{"sh", "-c", `run --cmd="x --token t"`}, []string{"sh", "-c", `run --cmd="x --token ***"`}},
		{[]string{"sh", "-c", `" -secret s tail`}, []string{"sh", "-c", `" -secret *** tail`}},
		// Hiding the password of a URL first took the "=" of the pair with it.
		{[]string{"sh", "-c", "run KEY://=@00000 tail"}, []string{"sh", "-c", "run KEY://***=*** tail"}},
		// The hidden name of a pair cuts the password of a URL; the "@" is in the value.
		{[]string{"x", "https://token:abcd==@example.org/r"}, []string{"x", "https://***=***"}},
		{[]string{"sh", "-c", "git clone https://x-access-token:abcd==@example.org/r"}, []string{"sh", "-c", "git clone https://***=***"}},
		{[]string{"sh", "-c", "curl https://u:ab=cd@example.org"}, []string{"sh", "-c", "curl https://u:***@example.org"}},
		// The hidden pair lies in the value of another, behind the start of the URL (found by FuzzURLPairs).
		{[]string{"x", "A://=:00keY=@0"}, []string{"x", "A://***=***"}},
		{[]string{"sh", "-c", "run --repo=https://=:token=abc@h tail"}, []string{"sh", "-c", "run --repo=https://***=*** tail"}},
		{[]string{"sh", "-c", "curl https://h.example/x?token=t"}, []string{"sh", "-c", "curl https://h.example/x?token=***"}},
		{[]string{"sh", "-c", "redis-cli -u redis://db:6379?password=x"}, []string{"sh", "-c", "redis-cli -u redis://db:6379?password=***"}},
		// The same in quotes.
		{[]string{"sh", "-c", `git clone "https://token:a=b@h" .`}, []string{"sh", "-c", `git clone "https://***=*** .`}},
		{[]string{"sh", "-c", `run "https://u:a=b@h"`}, []string{"sh", "-c", `run "https://u:***@h"`}},
	} {
		got := r.Args(c.in)
		if !slices.Equal(got, c.want) {
			t.Errorf("Args(%q) = %q, want %q", c.in, got, c.want)
		}
	}
	// A shell string that ends with a flag hides the next element.
	if got := r.Args([]string{"sh -c 'x' --password", "v"}); got[1] != Mask {
		t.Errorf("flag at the end of an element: %q", got)
	}
}

func TestCut(t *testing.T) {
	if got := Cut("äöü", 3); got != "ä" {
		t.Errorf("Cut = %q", got)
	}
	if got := Cut("abc", 5); got != "abc" {
		t.Errorf("Cut = %q", got)
	}
}

// FuzzArgs checks that a known secret behind a hidden name never survives, in any form of
// D-71, whatever surrounds it.
func FuzzArgs(f *testing.F) {
	f.Add("app", "--password", "s3cr3tvalue", "=", true)
	f.Add("sh -c", "-token", "s3cr3tvalue", " ", false)
	f.Add("", "API_KEY", "s3cr3tvalue", "=", true)
	f.Add("x y", "--client-secret", "s3cr3t;value", " ", true) // a separator inside the value
	r := Default()
	f.Fuzz(func(t *testing.T, prefix, name, secret, sep string, shell bool) {
		if len(secret) < 6 || strings.ContainsAny(secret, "\"' \t\r\n") || !r.Name(strings.TrimLeft(name, "-")) ||
			strings.ContainsAny(name, "=\"' \t\r\n") || strings.TrimLeft(name, "-") == "" || strings.Contains(prefix, secret) ||
			strings.Contains(name, secret) || strings.Contains(Mask, secret) || (sep != "=" && sep != " ") {
			return
		}
		if sep == " " && !strings.HasPrefix(name, "-") {
			return // name value without dash is no flag
		}
		// A value that the redacted line spells by itself proves nothing: "00000=" in
		// "KEY00000=***" is the end of the name and the separator, not the value.
		if strings.Contains(prefix+" "+name+sep+Mask+" tail", secret) {
			return
		}
		var args []string
		if shell {
			args = []string{"sh", "-c", prefix + " " + name + sep + secret + " tail"}
		} else if sep == "=" {
			args = []string{prefix, name + "=" + secret}
		} else {
			args = []string{prefix, name, secret}
		}
		for _, a := range r.Args(args) {
			if strings.Contains(a, secret) {
				t.Fatalf("secret %q survived in %q", secret, r.Args(args))
			}
		}
	})
}

// FuzzURLs checks that a password in a URL never survives.
func FuzzURLs(f *testing.F) {
	f.Add("https", "user", "p4ssw0rd", "example.org/x")
	f.Add("redis", "", "p@ss@word", "r:6379")
	f.Fuzz(func(t *testing.T, scheme, user, password, rest string) {
		// A blank ends a URL (Go's \s: space, \t, \n, \f, \r).
		if len(password) < 6 || scheme == "" || strings.ContainsAny(password, "/ \t\r\n\f") ||
			strings.ContainsAny(user, "/:@ \t\r\n\f") || strings.ContainsAny(rest, "@ \t\r\n\f") ||
			strings.Contains(scheme+"://"+user+":", password) || strings.Contains("@"+rest, password) ||
			strings.Contains(password, "*") {
			return
		}
		for _, c := range scheme {
			if !(c >= 'a' && c <= 'z') {
				return
			}
		}
		in := scheme + "://" + user + ":" + password + "@" + rest
		if out := URLs(in); strings.Contains(out, password) {
			t.Fatalf("URLs(%q) = %q", in, out)
		}
	})
}

// FuzzURLPairs checks that a password in a URL survives in no argument, shell command or
// option, also when an "=" in it makes the URL look like a pair with a hidden name.
// Not in the name of an environment entry: names stay visible (Env).
func FuzzURLPairs(f *testing.F) {
	f.Add("https", "x-access-token", "abcd==", "example.org/r")
	f.Add("KEY", "", "=00000", "h")
	f.Add("redis", "u", "p=ss,key=word", "r:6379")
	f.Add("https", "u", "p@ss=w0rd", "h?token=x")
	r := Default()
	f.Fuzz(func(t *testing.T, scheme, user, password, rest string) {
		// As in FuzzURLs. Quotes are excluded: in a shell command they are shell syntax and
		// end the word, so the URL written there is a different one.
		if len(password) < 6 || scheme == "" || strings.ContainsAny(password, "/\"' \t\r\n\f\v") ||
			strings.ContainsAny(user, "/:@\"' \t\r\n\f\v") || strings.ContainsAny(rest, "@\"' \t\r\n\f\v") ||
			strings.Contains(scheme+"://"+user+":", password) || strings.Contains("@"+rest, password) ||
			strings.Contains(password, "*") {
			return
		}
		for _, c := range scheme {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
				return
			}
		}
		in := scheme + "://" + user + ":" + password + "@" + rest
		check := func(form string, out ...string) {
			for _, o := range out {
				if strings.Contains(o, password) {
					t.Fatalf("%s: password %q survived in %q", form, password, out)
				}
			}
		}
		check("argument", r.Args([]string{"x", in})...)
		check("shell", r.Args([]string{"sh", "-c", "run " + in + " tail"})...)
		check("option", r.Option("o", in))
	})
}
