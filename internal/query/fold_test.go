package query

import "testing"

func TestFold(t *testing.T) {
	for in, want := range map[string]string{
		"":                            ``,
		"Moonlit_Lake-v3.safetensors": "moonlit lake v3 safetensors",
		"  Ünïcödé   Çafé ":           "unicode cafe",
		"Straße Æther Œuvre Łódź Þór": "strasse aether oeuvre lodz thor",
		"été":                       "ete", // decomposed accents
		"SDXL 1.0 (Pony) [v2]":        "sdxl 1 0 pony v2",
		"東方 Project":                  "東方 project",
		"Ελληνικά":                    "ελληνικα",
		"Ёлка":                        "елка",
		"a__b--c..d":                  "a b c d",
		"«quoted» — dashes – and ‘marks’": "quoted dashes and marks",
	} {
		if got := Fold(in); got != want {
			t.Errorf("Fold(%q) = %q, want %q", in, got, want)
		}
	}
}
