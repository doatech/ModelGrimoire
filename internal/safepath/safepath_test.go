package safepath

import (
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestName(t *testing.T) {
	good := []string{
		"model.safetensors", "Moonlit Lake v3.safetensors", "a", "ÄÖ ü.gguf", "日本語.pt",
		".hidden", "name with  spaces", "CONSOLE.txt", "nul-ish.txt", "com10.txt",
		strings.Repeat("a", MaxName),
	}
	for _, n := range good {
		if err := Name(n); err != nil {
			t.Errorf("Name(%q) = %v, want ok", n, err)
		}
	}
	bad := []string{
		"", ".", "..", "a/b", `a\b`, "a:b", "file:stream", "a*b", "a?b", `a"b`, "a<b", "a>b", "a|b",
		"tab\there", "nul\x00", "ends.", "ends ", "CON", "con.txt", "NUL.tar.gz", "Com1", "lpt9.bin",
		"COM¹", "CONIN$", "aux .txt", "\xff\xfe", strings.Repeat("a", MaxName+1),
		strings.Repeat("日", MaxName-3) + "😀😀", // 252 + 4 UTF-16 units: emoji count twice
	}
	for _, n := range bad {
		if err := Name(n); err == nil {
			t.Errorf("Name(%q) = nil, want an error", n)
		} else if !errors.Is(err, ErrInvalid) {
			t.Errorf("Name(%q) error %v does not wrap ErrInvalid", n, err)
		}
	}
}

func TestCleanName(t *testing.T) {
	cases := map[string]string{
		"model.safetensors":        "model.safetensors",
		"a/b\\c:d*e?f\"g<h>i|j":    "a_b_c_d_e_f_g_h_i_j",
		"  spaced  ":               "spaced",
		"trailing...":              "trailing",
		"dots and spaces . .":      "dots and spaces",
		"":                         "_",
		"...":                      "_",
		"CON":                      "CON_",
		"nul.txt":                  "nul_.txt",
		"aux .tar.gz":              "aux_.tar.gz",
		"bell\a":                   "bell_",
		"bad\xffutf8.bin":          "bad_utf8.bin",
		"model:Zone.Identifier":    "model_Zone.Identifier",
		"Moonlit Lake (v3) [SDXL]": "Moonlit Lake (v3) [SDXL]",
	}
	for in, want := range cases {
		if got := CleanName(in); got != want {
			t.Errorf("CleanName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCleanNameShortensBeforeTheExtension(t *testing.T) {
	long := strings.Repeat("x", 400) + ".safetensors"
	got := CleanName(long)
	if utf16Len(got) != MaxName || !strings.HasSuffix(got, ".safetensors") {
		t.Fatalf("got %d units, %q…", utf16Len(got), got[len(got)-20:])
	}
	if err := Name(got); err != nil {
		t.Fatal(err)
	}
}

// A model's name leaves room for the files written beside it, the longest
// being a resume file while it is written: ".<name>.part.json.tmp-" and ten
// digits (#59). Characters outside the BMP count two.
func TestAModelsNameLeavesRoomBesideIt(t *testing.T) {
	beside := func(name string) string { return "." + name + ".part.json.tmp-" + "4294967295" }
	for _, tc := range []struct {
		name string
		in   string
	}{
		{"short", "moon.safetensors"},
		{"at the limit", strings.Repeat("a", MaxModel-len(".safetensors")) + ".safetensors"},
		{"one over", strings.Repeat("a", MaxModel-len(".safetensors")+1) + ".safetensors"},
		{"at Windows' limit", strings.Repeat("a", MaxName-3) + ".pt"},
		{"wide characters", strings.Repeat("😀", 200) + ".gguf"},
		{"a wide character across the limit", strings.Repeat("a", MaxModel-len(".gguf")-1) + "😀.gguf"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ModelName(tc.in)
			if utf16Len(got) > MaxModel || Name(beside(got)) != nil || filepath.Ext(got) != filepath.Ext(tc.in) {
				t.Fatalf("%d units: %q", utf16Len(got), got)
			}
			if utf16Len(tc.in) <= MaxModel && got != tc.in {
				t.Fatalf("a name that fits changed: %q", got)
			}
			for _, suffix := range []string{"-2", ".v4", ".v4.0-preview-999"} {
				s := Suffixed(got, suffix)
				if utf16Len(s) > MaxModel || !strings.HasSuffix(s, suffix+filepath.Ext(tc.in)) || Name(beside(s)) != nil {
					t.Fatalf("with %s: %d units: %q", suffix, utf16Len(s), s)
				}
			}
		})
	}
}

func TestRel(t *testing.T) {
	good := []string{"", "loras", "loras/SDXL", "a/b/c.safetensors", "Ünïcode/名前"}
	for _, p := range good {
		got, err := Rel(p)
		if err != nil || got != p {
			t.Errorf("Rel(%q) = %q, %v; want it unchanged", p, got, err)
		}
	}
	bad := []string{
		"/abs", "//server/share", `\\server\share`, `C:\models`, "C:/models", "c:", "a//b", "a/",
		"./a", "a/./b", "../a", "a/../../b", "a/..", `loras\SDXL`, "a/NUL/b", "a/b.", "a/con.txt",
		strings.Repeat("a/", 3000),
	}
	for _, p := range bad {
		if _, err := Rel(p); err == nil {
			t.Errorf("Rel(%q) = nil error, want refusal", p)
		}
	}
}

func testRoot(t *testing.T) string {
	if runtime.GOOS == "windows" {
		return `C:\Models\Root`
	}
	return "/models/root"
}

func TestJoinStaysInside(t *testing.T) {
	root := testRoot(t)
	got, err := Join(root, "loras/SDXL/x.safetensors")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(root, "loras", "SDXL", "x.safetensors")
	if got != want {
		t.Fatalf("Join = %q, want %q", got, want)
	}
	if _, err := Join(root, "../outside"); err == nil {
		t.Fatal("Join accepted ..")
	}
	if _, err := Join("relative/root", "a"); err == nil {
		t.Fatal("Join accepted a relative root")
	}
	if got, _ := Join(root, ""); got != filepath.Clean(root) {
		t.Fatalf(`Join(root, "") = %q, want the root`, got)
	}
}

func TestWithin(t *testing.T) {
	root := testRoot(t)
	sep := string(filepath.Separator)
	cases := []struct {
		p    string
		want bool
	}{
		{root, true},
		{root + sep + "a", true},
		{root + sep + "a" + sep + ".." + sep + "b", true},
		{root + sep + "..", false},
		{root + "sibling", false},
		{filepath.Dir(root), false},
	}
	for _, c := range cases {
		if got := Within(root, c.p); got != c.want {
			t.Errorf("Within(%q, %q) = %v, want %v", root, c.p, got, c.want)
		}
	}
	if runtime.GOOS == "windows" && !Within(`C:\Models\Root`, `c:\models\root\Loras`) {
		t.Error("Within should ignore case on Windows")
	}
}

// Library folders compare name by name, ignoring case on every system.
func TestInside(t *testing.T) {
	cases := []struct {
		root, p string
		want    bool
	}{
		{"/srv/models", "/srv/models", true},
		{"/srv/models", "/srv/models/loras/SDXL", true},
		{"/srv/Models", "/SRV/models/loras", true},
		{"/srv/models/", "/srv/models/loras", true},
		{"/", "/srv", true},
		{"/srv/models/loras", "/srv/models", false},
		{"/srv/models", "/srv/models-old", false},
		{"/srv/model", "/srv/models", false},
	}
	for _, c := range cases {
		root, p := filepath.FromSlash(c.root), filepath.FromSlash(c.p)
		if got := Inside(root, p); got != c.want {
			t.Errorf("Inside(%q, %q) = %v, want %v", root, p, got, c.want)
		}
	}
}

func FuzzRel(f *testing.F) {
	for _, s := range []string{"loras/SDXL", "../x", "a//b", `C:\x`, "con.txt", "a/b/c", "日本/語", "C:x", `\\pc\share`, "a/b.", "a/b "} {
		f.Add(s)
	}
	root := "/fuzz/root"
	if runtime.GOOS == "windows" {
		root = `C:\fuzz\root`
	}
	f.Fuzz(func(t *testing.T, p string) {
		got, err := Rel(p)
		if err != nil {
			return
		}
		if got != p {
			t.Fatalf("Rel changed %q to %q", p, got)
		}
		for part := range strings.SplitSeq(got, "/") {
			if got != "" && Name(part) != nil {
				t.Fatalf("Rel accepted %q with a bad part %q", p, part)
			}
		}
		full, err := Join(root, got)
		if err != nil {
			t.Fatalf("Join refused a path Rel accepted: %q: %v", got, err)
		}
		if !Within(root, full) {
			t.Fatalf("Join(%q) = %q escapes the root", got, full)
		}
	})
}

func FuzzCleanName(f *testing.F) {
	for _, s := range []string{"model.safetensors", "CON", "a:b", "...", " x ", "\xff", strings.Repeat("é", 300) + ".bin"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		got := CleanName(s)
		if err := Name(got); err != nil {
			t.Fatalf("CleanName(%q) = %q, which Name refuses: %v", s, got, err)
		}
		if !utf8.ValidString(got) {
			t.Fatalf("CleanName(%q) = %q is not UTF-8", s, got)
		}
		if Name(s) == nil && strings.TrimSpace(s) == s && got != s {
			t.Fatalf("CleanName changed a good name %q to %q", s, got)
		}
	})
}

// Each refusal says why to the person who typed the name (#222).
func TestSay(t *testing.T) {
	for p, want := range map[string]string{
		"a/..":                          sayDots,
		"a/CON":                         "“CON” is a name reserved by Windows.",
		"a/nul.txt":                     "“nul.txt” is a name reserved by Windows.",
		"a/b?":                          sayRunes,
		"a/b.":                          sayEnd,
		"a/b ":                          sayEnd,
		"a//b":                          sayPart,
		"a/":                            sayPart,
		"/a":                            sayDrive,
		`C:\a`:                          sayDrive,
		"C:/a":                          sayDrive,
		`\\pc\share`:                    sayDrive,
		`a\b`:                           saySlashes,
		"a/" + strings.Repeat("b", 256): sayLong,
	} {
		_, err := Rel(p)
		if err == nil || !errors.Is(err, ErrInvalid) {
			t.Errorf("Rel(%q) = %v, want it refused", p, err)
			continue
		}
		if got := Say(err); got != want {
			t.Errorf("Say(Rel(%q)) = %q, want %q", p, got, want)
		}
	}
	if got := Say(errors.New("other")); got != sayOutside {
		t.Errorf("Say of another error = %q", got)
	}
}
