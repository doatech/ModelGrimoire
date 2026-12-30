package secrets

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestHFLoginLooksInOrder(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	dir := t.TempDir()
	home := filepath.Join(dir, "home")
	env := map[string]string{}
	getenv := func(k string) string { return env[k] }

	if got := HFLogin(getenv, home, now); got != "" {
		t.Fatalf("no file: %q", got)
	}
	write(t, filepath.Join(home, ".cache", "huggingface", "token"), "hf_home\n")
	if got := HFLogin(getenv, home, now); got != "hf_home" {
		t.Fatalf("~/.cache: %q", got)
	}
	env["XDG_CACHE_HOME"] = filepath.Join(dir, "xdg")
	write(t, filepath.Join(dir, "xdg", "huggingface", "token"), "hf_xdg")
	if got := HFLogin(getenv, home, now); got != "hf_xdg" {
		t.Fatalf("XDG_CACHE_HOME: %q", got)
	}
	env["HF_HOME"] = filepath.Join(dir, "hfhome")
	if got := HFLogin(getenv, home, now); got != "hf_xdg" {
		t.Fatalf("HF_HOME without a file falls through: %q", got)
	}
	write(t, filepath.Join(dir, "hfhome", "token"), "  hf_hfhome\r\n")
	if got := HFLogin(getenv, home, now); got != "hf_hfhome" {
		t.Fatalf("HF_HOME: %q", got)
	}
	env["HF_TOKEN_PATH"] = filepath.Join(dir, "elsewhere", "tok")
	write(t, env["HF_TOKEN_PATH"], "hf_path")
	if got := HFLogin(getenv, home, now); got != "hf_path" {
		t.Fatalf("HF_TOKEN_PATH: %q", got)
	}
}

func TestHFLoginSkipsAnExpiredToken(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	home := t.TempDir()
	hf := filepath.Join(home, ".cache", "huggingface")
	write(t, filepath.Join(hf, "token"), "hf_oauth")
	getenv := func(string) string { return "" }

	for _, tc := range []struct {
		name, stored, want string
	}{
		{"no stored_tokens", "", "hf_oauth"},
		{"an entry without expiry", "[mine]\nhf_token = hf_oauth\n", "hf_oauth"},
		{"not expired yet", "[old]\nhf_token = hf_other\nexpires_at = 1\n\n[mine]\nhf_token = hf_oauth\nexpires_at = 1800000060\nrefresh_token = r\n", "hf_oauth"},
		{"expired", "[mine]\nhf_token = hf_oauth\nexpires_at = 1799999999\n", ""},
		{"expired, as a float", "[mine]\nhf_token=hf_oauth\nexpires_at=1799999999.5\n", ""},
		{"another token expired", "[other]\nhf_token = hf_x\nexpires_at = 5\n", "hf_oauth"},
		{"a broken expiry", "[mine]\nhf_token = hf_oauth\nexpires_at = soon\n", "hf_oauth"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(hf, "stored_tokens")
			os.Remove(p)
			if tc.stored != "" {
				write(t, p, tc.stored)
			}
			if got := HFLogin(getenv, home, now); got != tc.want {
				t.Fatalf("HFLogin = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTheLoginComesLast(t *testing.T) {
	s, _, err := Open(filepath.Join(t.TempDir(), "secrets.dat"), envNames)
	if err != nil {
		t.Fatal(err)
	}
	login := "hf_login"
	s.SetLogin("huggingface", func() string { return login })
	if v, src := s.Get("huggingface"); v != "hf_login" || src != Login {
		t.Fatalf("Get = %q, %q", v, src)
	}
	if st := s.Status("huggingface"); !st.Set || st.Source != Login || st.Env != "" {
		t.Fatalf("Status = %+v", st)
	}
	if !slices.Contains(s.Values(), "hf_login") {
		t.Fatal("the redactor isn't told of the login's token")
	}
	if err := s.Set("huggingface", "hf_saved"); err != nil {
		t.Fatal(err)
	}
	if v, src := s.Get("huggingface"); v != "hf_saved" || src != Saved {
		t.Fatalf("a saved token should win: %q, %q", v, src)
	}
	t.Setenv("MG_TEST_HF_TOKEN", "hf_env")
	if v, src := s.Get("huggingface"); v != "hf_env" || src != Env {
		t.Fatalf("the environment should win: %q, %q", v, src)
	}
	s.Clear("huggingface")
	t.Setenv("MG_TEST_HF_TOKEN", "")
	login = ""
	if st := s.Status("huggingface"); st.Set {
		t.Fatalf("signed out: %+v", st)
	}
}

// Signing in with hf after the app started is told to the redactor the
// first time the new token is read, before it is sent anywhere.
func TestANewLoginIsToldOnce(t *testing.T) {
	s, _, err := Open(filepath.Join(t.TempDir(), "secrets.dat"), envNames)
	if err != nil {
		t.Fatal(err)
	}
	login := ""
	s.SetLogin("huggingface", func() string { return login })
	var told []string
	s.OnChange(func() { told = append(told, strings.Join(s.Values(), ",")) })
	s.Get("huggingface")
	login = "hf_new"
	for range 3 {
		s.Get("huggingface")
	}
	if len(told) != 1 || told[0] != "hf_new" {
		t.Fatalf("told %q; want the new token once", told)
	}
	login = "hf_newer"
	s.Get("huggingface")
	if len(told) != 2 || told[1] != "hf_newer" {
		t.Fatalf("told %q", told)
	}
}
