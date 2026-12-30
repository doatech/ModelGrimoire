//go:build !windows && !darwin

package desktop

import (
	"testing"

	"github.com/doatech/modelgrimoire/internal/apperr"
)

// With no display, a folder or a link is refused in words the page shows,
// rather than handed to an opener that fails out of sight.
func TestNoDesktopRefusesInWords(t *testing.T) {
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	for name, err := range map[string]error{"reveal": reveal(t.TempDir()), "openURL": openURL("https://example.com/")} {
		if e, ok := err.(*apperr.Error); !ok || e.Code != apperr.Conflict {
			t.Errorf("%s: %v", name, err)
		}
	}
}
