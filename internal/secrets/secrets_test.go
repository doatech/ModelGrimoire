package secrets

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var envNames = map[string]string{"huggingface": "MG_TEST_HF_TOKEN", "civitai": "MG_TEST_CIVITAI_TOKEN"}

func TestSetGetAndReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secrets.dat")
	s, res, err := Open(path, envNames)
	if err != nil || res.Unreadable {
		t.Fatal(err, res)
	}
	if st := s.Status("civitai"); st.Set {
		t.Fatal("nothing should be set yet")
	}
	changed := 0
	s.OnChange(func() { changed++ })
	if err := s.Set("civitai", "abc123secret"); err != nil {
		t.Fatal(err)
	}
	if v, src := s.Get("civitai"); v != "abc123secret" || src != Saved {
		t.Fatalf("Get = %q, %q", v, src)
	}
	if changed != 1 {
		t.Fatal("OnChange not called")
	}
	b, _ := os.ReadFile(path)
	if strings.Contains(string(b), "abc123secret") && scheme == "dpapi" {
		t.Fatal("token stored in the clear on Windows")
	}

	again, _, err := Open(path, envNames)
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := again.Get("civitai"); v != "abc123secret" {
		t.Fatalf("after reopening: %q", v)
	}
	if err := again.Clear("civitai"); err != nil {
		t.Fatal(err)
	}
	if again.Status("civitai").Set {
		t.Fatal("still set after Clear")
	}
}

func TestEnvironmentWinsAndIsNotSaved(t *testing.T) {
	t.Setenv("MG_TEST_HF_TOKEN", "hf_fromenvironment")
	path := filepath.Join(t.TempDir(), "secrets.dat")
	s, _, err := Open(path, envNames)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Set("huggingface", "hf_saved_one"); err != nil {
		t.Fatal(err)
	}
	if v, src := s.Get("huggingface"); v != "hf_fromenvironment" || src != Env {
		t.Fatalf("Get = %q, %q", v, src)
	}
	if st := s.Status("huggingface"); st != (Status{Set: true, Source: Env, Env: "MG_TEST_HF_TOKEN", Last4: "ment"}) {
		t.Errorf("Status = %+v", st)
	}
	if st := s.Status("civitai"); st != (Status{}) {
		t.Errorf("a token not set: %+v", st)
	}
	vals := s.Values()
	if len(vals) != 2 {
		t.Fatalf("Values = %v; want the saved and the environment token", vals)
	}
}

func TestUnreadableFileIsKeptAside(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secrets.dat")
	if err := os.WriteFile(path, []byte(`{"version":1,"scheme":"other","data":""}`), 0o600); err != nil {
		t.Fatal(err)
	}
	s, res, err := Open(path, envNames)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Unreadable || s.Status("civitai").Set {
		t.Fatalf("res = %+v", res)
	}
	if _, err := os.Stat(path + ".broken"); err != nil {
		t.Fatal("unreadable file not kept aside")
	}
	// A second one doesn't take the first one's place: it held the tokens.
	if err := os.WriteFile(path, []byte(`second`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, res, err := Open(path, envNames); err != nil || !res.Unreadable {
		t.Fatalf("the second: %+v, %v", res, err)
	}
	if b, _ := os.ReadFile(path + ".broken-2"); string(b) != `{"version":1,"scheme":"other","data":""}` {
		t.Fatalf("the file kept aside first is gone; .broken-2 holds %q", b)
	}
}

// Only a token's last four characters are said, and none of a short one,
// whose four would give away much of it.
func TestStatusSaysOnlyTheLastFour(t *testing.T) {
	s, _, err := Open(filepath.Join(t.TempDir(), "secrets.dat"), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ token, want string }{
		{"hf_abcdefgh71c", "h71c"},
		{"short_token", ""},
		{"日本語のトークンですよね", "ですよね"},
	} {
		if err := s.Set("civitai", c.token); err != nil {
			t.Fatal(err)
		}
		if got := s.Status("civitai").Last4; got != c.want {
			t.Errorf("%q: Last4 = %q, want %q", c.token, got, c.want)
		}
	}
}

func TestNamesAreTheTokensItWasOpenedFor(t *testing.T) {
	s, _, err := Open(filepath.Join(t.TempDir(), "secrets.dat"), map[string]string{"huggingface": "MG_TEST_HF", "civitai": "MG_TEST_CIVITAI"})
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Names(); len(got) != 2 || got[0] != "civitai" || got[1] != "huggingface" {
		t.Errorf("Names() = %v", got)
	}
}
