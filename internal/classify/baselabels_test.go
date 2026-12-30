package classify

import (
	"slices"
	"testing"
)

func TestBaseLabelsOfAQuery(t *testing.T) {
	for in, want := range map[string][]string{
		"sdxl":        {"SDXL"},
		"SDXL 1.0":    {"SDXL"},
		"sd15":        {"SD 1.5"},
		"pony":        {"Pony"}, // not Pony V7, which has a folder of its own
		"illustrious": {"Illustrious"},
		"flux1":       {"Flux.1", "Flux.1 D", "Flux.1 Kontext", "Flux.1 Krea", "Flux.1 S"},
		"Flux":        {"Flux.1", "Flux.1 D", "Flux.1 Kontext", "Flux.1 Krea", "Flux.1 S"},
		"flux.1 d":    {"Flux.1 D"},
		"sd3.5":       {"SD 3.5", "SD 3.5 Large", "SD 3.5 Medium"},
		"wan":         {"Wan 2.1", "Wan 2.2", "Wan 2.2 5B", "Wan 2.5", "Wan 2.x"},
		"my own base": {"my own base"},
		"unknown":     nil,
	} {
		if got := BaseLabels(in); !slices.Equal(got, want) {
			t.Errorf("BaseLabels(%q) = %q, want %q", in, got, want)
		}
	}
}
