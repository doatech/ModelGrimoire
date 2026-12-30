package desktop

import (
	"strings"
	"testing"
)

func TestOpenURLRefuses(t *testing.T) {
	// Each of these is refused before anything is opened.
	for _, raw := range []string{
		"file:///C:/Windows/System32/calc.exe",
		"javascript:alert(1)",
		"https:///no-host",
		"https://civitai.com/\x00",
		"https://civitai.com/a\nb",
		`https://civitai.com\..\a`,
	} {
		if link, err := linkFor(raw); err == nil {
			t.Errorf("%q would be opened as %q", raw, link)
		}
	}
}

func TestOpenURLEncodesWhatALinkCantCarry(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{"https://fonts.googleapis.com/css?family=A|B", "https://fonts.googleapis.com/css?family=A%7CB"},
		{"https://civitai.com/a b", "https://civitai.com/a%20b"},
		{"https://example.com/{x}^`", "https://example.com/%7Bx%7D%5E%60"},
		{`https://civitai.com/models/1" --new-window "file:///C:/`, "https://civitai.com/models/1%22%20--new-window%20%22file:///C:/"},
		{"https://huggingface.co/org/name?x=%7C", "https://huggingface.co/org/name?x=%7C"},
	} {
		link, err := linkFor(tc.raw)
		if err != nil || link != tc.want {
			t.Errorf("linkFor(%q) = %q, %v; want %q", tc.raw, link, err, tc.want)
		}
		if strings.ContainsAny(link, "\" <>") {
			t.Errorf("%q could be read as more than one argument", link)
		}
	}
}
