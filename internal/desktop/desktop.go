// Package desktop is the app's side of Windows: the WebView2 window, native
// dialogs, Explorer and notifications. (The Recycle Bin and a drive's kind are
// in fsx, as services below this layer need them.) On other systems it opens
// the browser and nothing more.
package desktop

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"
)

// OpenURL opens an http or https URL in the default browser. Characters a URL
// may not carry unescaped (which pages still put in links: `|` in a query) are
// percent-encoded, so nothing in it can be read as a second argument by the
// program Windows hands it to; control characters and backslashes are refused.
func OpenURL(raw string) error {
	link, err := linkFor(raw)
	if err != nil {
		return err
	}
	return openURL(link)
}

// Reveal shows a file or folder in Explorer, selected in its folder. The path
// is the library's own, never one the page sent; one that isn't absolute or
// holds control characters is refused.
func Reveal(path string) error {
	if !filepath.IsAbs(path) || strings.ContainsFunc(path, func(r rune) bool { return r < ' ' || r == 0x7f }) {
		return fmt.Errorf("refusing to show %q", path)
	}
	return reveal(filepath.Clean(path))
}

// linkFor is the link OpenURL hands on, or why it won't.
func linkFor(raw string) (string, error) {
	if strings.ContainsFunc(raw, func(r rune) bool { return r < ' ' || r == 0x7f || r == '\\' }) {
		return "", fmt.Errorf("refusing to open %q: it holds characters a link can't", raw)
	}
	var b strings.Builder
	for _, r := range raw {
		if r == ' ' || strings.ContainsRune(`"<>^`+"`{|}", r) {
			fmt.Fprintf(&b, "%%%02X", r)
		} else {
			b.WriteRune(r)
		}
	}
	u, err := url.Parse(b.String())
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("refusing to open %q: only http and https links open in the browser", raw)
	}
	return b.String(), nil
}

// Metered says whether Windows takes the network as metered now: a fixed or
// variable data plan, roaming, or over its data limit (docs/spec.md, § 4
// "Network"). Never elsewhere.
func Metered() bool {
	return metered()
}
