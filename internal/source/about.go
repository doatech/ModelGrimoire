package source

import (
	"encoding/json"
	"html"
	"regexp"
	"strings"
)

// About is a service's description of what a link names (docs/spec.md, § 3
// "Resolving"), and what the record keeps of it (§ 6 "Files beside a
// model"). Every text in it came from outside: the page shows it as text.
type About struct {
	Page        string    `json:"page"` // the model's page on the service
	ModelName   string    `json:"modelName"`
	VersionName string    `json:"versionName"`
	ModelID     int64     `json:"modelId,omitempty"`
	VersionID   int64     `json:"versionId,omitempty"`
	Repo        string    `json:"repo,omitempty"`
	Commit      string    `json:"commit,omitempty"`
	Author      string    `json:"author"`
	Published   string    `json:"published,omitempty"` // RFC 3339
	Base        string    `json:"base"`                // as the service names it
	Kind        string    `json:"kind"`                // the service's label, as a kind; "" when it gives none
	Triggers    []string  `json:"triggers"`
	Strength    *float64  `json:"strength"` // suggested, for a LoRA
	Settings    string    `json:"settings"` // suggested settings, as the service words them
	Text        string    `json:"text"`     // the description, as plain text
	Adult       bool      `json:"adult"`
	EarlyAccess string    `json:"earlyAccess,omitempty"` // when early access ends, RFC 3339; set while it lasts
	Paid        bool      `json:"paid"`                  // the files must be bought
	Pictures    []Picture `json:"pictures"`
	// Raw is the service's own answer where another tool keeps it as it is
	// (Civitai's version JSON, for .civitai.info).
	Raw json.RawMessage `json:"-"`
}

// Picture is one of a model's sample pictures.
type Picture struct {
	URL   string          `json:"url"`
	Type  string          `json:"type"` // "image" or "video"
	Adult bool            `json:"adult"`
	Meta  json.RawMessage `json:"meta,omitempty"` // the prompt and settings it was made with
}

// maxText caps a description kept as text.
const maxText = 16 << 10

// ModelVersion is one version of a model as its service lists it now, for
// update checks (docs/spec.md, § 7 "Updates").
type ModelVersion struct {
	ID   int64
	Name string // Label'd
	Base string // as the service names it, Label'd
	Link string // its page, which resolves to its files
}

// Known is a file a service knows by its bytes, for identify: what the link
// to its version resolves to, and the file itself among its files.
type Known struct {
	Resolved Resolved
	File     File
}

// Page is a page identify offers for the person to look at: never taken as
// a match.
type Page struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

// Hit is a model a search on a service found, for the add box's Search tab:
// its page, which the add box looks up as any link, and what a row says of
// it. Kind is the app's kind ("" when the service doesn't say one plainly).
type Hit struct {
	URL       string `json:"url"`
	Title     string `json:"title"`
	By        string `json:"by"`
	Kind      string `json:"kind"`
	Base      string `json:"base"`
	Downloads int64  `json:"downloads"`
	Likes     int64  `json:"likes"`
	Adult     bool   `json:"adult"`
}

// MaxHits is the most models one search answers: the most downloaded
// first, so more words narrow it.
const MaxHits = 20

// Named is a file a service has of a name, for identify, and the page it is
// on: a match only when its size and SHA256 are the file's.
type Named struct {
	File File
	Page Page
}

// maxLabel caps a short text from a service: a version's name, a base model.
const maxLabel = 100

// Label is a short text from a service, such as a version's name, as one
// line of plain text of at most 100 characters.
func Label(s string) string {
	s = strings.Join(strings.Fields(PlainText(s)), " ")
	if r := []rune(s); len(r) > maxLabel {
		s = string(r[:maxLabel]) + "…"
	}
	return s
}

var (
	htmlBreak = regexp.MustCompile(`(?i)<\s*(br|/p|/div|/h[1-6]|/li|/tr|hr|ul|ol)\b[^>]*>`)
	htmlItem  = regexp.MustCompile(`(?i)<\s*li\b[^>]*>`)
	htmlLink  = regexp.MustCompile(`(?is)<\s*a\b[^>]*?\bhref\s*=\s*["']([^"']*)["'][^>]*>(.*?)<\s*/\s*a\s*>`)
	htmlDrop  = regexp.MustCompile(`(?is)<\s*(script|style)\b.*?<\s*/\s*(script|style)\s*>`)
	htmlTag   = regexp.MustCompile(`(?s)<[^>]*>`)
	blankRuns = regexp.MustCompile(`\n{3,}`)
	spaceRuns = regexp.MustCompile(`[ \t\r\f\v]+`)
)

// PlainText turns a service's HTML description into plain text, keeping
// paragraphs and link targets as text (docs/security.md, "The UI"). It never
// produces markup: whatever it can't read becomes text or goes.
func PlainText(s string) string {
	if len(s) > 4*maxText {
		s = s[:4*maxText]
	}
	s = htmlDrop.ReplaceAllString(s, "")
	s = htmlLink.ReplaceAllStringFunc(s, func(m string) string {
		sub := htmlLink.FindStringSubmatch(m)
		text := strings.TrimSpace(htmlTag.ReplaceAllString(sub[2], ""))
		href := html.UnescapeString(sub[1])
		if text == "" || html.UnescapeString(text) == href || !strings.HasPrefix(href, "https://") {
			return text + " " + href
		}
		return text + " (" + href + ")"
	})
	s = htmlItem.ReplaceAllString(s, "• ")
	s = htmlBreak.ReplaceAllString(s, "\n")
	s = htmlTag.ReplaceAllString(s, "")
	s = html.UnescapeString(s)
	var lines []string
	for line := range strings.Lines(s) {
		lines = append(lines, strings.TrimSpace(spaceRuns.ReplaceAllString(line, " ")))
	}
	s = strings.TrimSpace(blankRuns.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"))
	if len(s) > maxText {
		s = strings.ToValidUTF8(s[:maxText], "") + "…"
	}
	return s
}
