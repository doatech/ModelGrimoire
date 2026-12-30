package logging

import (
	"context"
	"log/slog"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
)

const redacted = "[redacted]"

// sensitiveKeys are attribute keys whose values are never logged, alone or
// as the last of words joined by "_" or "-" (hf_token, access_token,
// x-api-key).
var sensitiveKeys = []string{"token", "authorization", "cookie", "apikey", "api_key", "api-key", "password", "secret", "signature"}

// sensitive says whether an attribute's key is one of sensitiveKeys. A key
// that only ends like one isn't: tokenizer, file_key, monkey.
func sensitive(key string) bool {
	key = strings.ToLower(key)
	for _, k := range sensitiveKeys {
		if rest, ok := strings.CutSuffix(key, k); ok && (rest == "" || rest[len(rest)-1] == '_' || rest[len(rest)-1] == '-') {
			return true
		}
	}
	return false
}

// tokenPatterns catch tokens the app doesn't know by value (a pasted link with
// a token in it, a header or a body echoed back by a server): a Hugging Face
// token, what follows "Bearer", and a secret's name with its value, as
// name=value or in JSON ("name":"value"). The name may follow other words
// joined by "_" or "-" (access_token, x-api-key); "key" and "sig" only alone,
// so file_key= and monkey= stay.
var tokenPatterns = regexp.MustCompile(`\bhf_[A-Za-z0-9]{30,}\b` +
	`|(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{16,}` +
	`|\b(?:[a-z0-9]+[_-])*(?:token|api[_-]?key|password|secret|signature|authorization|cookie)(?:=[^&\s"']+|"\s*:\s*"(?:[^"\\]|\\.)*")` +
	`|\b(?:key|sig|x-amz-credential)=[^&\s"']+`)

// tokenWords are what tokenPatterns needs to match: one of them is in any
// text it matches, in any case. Most log text has none, and is spared the
// search, which is slow.
var tokenWords = []string{"hf_", "bearer", "token", "key", "password", "secret", "sig", "authorization", "cookie", "x-amz-credential"}

func mayHoldToken(s string) bool {
	// "ſ" is the one letter the patterns read as an "s" that lower case
	// doesn't make one.
	if strings.ContainsRune(s, 'ſ') {
		return true
	}
	s = strings.ToLower(s)
	for _, w := range tokenWords {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

// linkQueries are the queries of links in log text, as an error from Go's
// HTTP client quotes them: a signed link's credentials are there, under any
// name (docs/security.md, "Secrets").
var linkQueries = regexp.MustCompile(`(?i)(https?://[^\s"'<>?#]+)\?[^\s"'<>#]*`)

// Redactor removes secrets from log text: every value it has been told about,
// and anything that looks like a token.
type Redactor struct {
	mu      sync.RWMutex
	secrets []string
}

// NewRedactor returns a Redactor that knows no secrets yet.
func NewRedactor() *Redactor { return &Redactor{} }

// SetSecrets replaces the secrets redacted by value. Values shorter than 8
// characters are ignored: they would redact ordinary words.
func (r *Redactor) SetSecrets(values []string) {
	var keep []string
	for _, v := range values {
		if len(v) >= 8 {
			keep = append(keep, v)
		}
	}
	// Longest first, so a secret that contains another is removed whole.
	slices.SortFunc(keep, func(a, b string) int { return len(b) - len(a) })
	r.mu.Lock()
	r.secrets = keep
	r.mu.Unlock()
}

// Redact returns s with every secret removed.
func (r *Redactor) Redact(s string) string {
	r.mu.RLock()
	for _, v := range r.secrets {
		if strings.Contains(s, v) {
			s = strings.ReplaceAll(s, v, redacted)
		}
	}
	r.mu.RUnlock()
	s = linkQueries.ReplaceAllString(s, "${1}?"+redacted)
	if !mayHoldToken(s) {
		return s
	}
	return tokenPatterns.ReplaceAllStringFunc(s, func(m string) string {
		if len(m) > 6 && strings.EqualFold(m[:6], "bearer") && strings.IndexByte(" \t\n\f\r", m[6]) >= 0 {
			return m[:6] + " " + redacted
		}
		// A name stays, so the line still says what was there.
		switch i := strings.IndexAny(m, `="`); {
		case i < 0:
			return redacted
		case m[i] == '=':
			return m[:i+1] + redacted
		default: // JSON
			return m[:i+1] + `:"` + redacted + `"`
		}
	})
}

// URL returns u without its query, fragment and user info: signed links carry
// credentials there.
func URL(u *url.URL) string {
	if u == nil {
		return ""
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}).String()
}

// URLString is URL for a link held as text.
func URLString(s string) string {
	u, err := url.Parse(s)
	if err != nil {
		return "[unreadable URL]"
	}
	return URL(u)
}

// redactHandler cleans every record before passing it on.
type redactHandler struct {
	next slog.Handler
	red  *Redactor
}

func (h *redactHandler) Enabled(ctx context.Context, l slog.Level) bool {
	return h.next.Enabled(ctx, l)
}

func (h *redactHandler) Handle(ctx context.Context, r slog.Record) error {
	out := slog.NewRecord(r.Time, r.Level, h.red.Redact(r.Message), r.PC)
	r.Attrs(func(a slog.Attr) bool {
		out.AddAttrs(h.attr(a))
		return true
	})
	return h.next.Handle(ctx, out)
}

func (h *redactHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	clean := make([]slog.Attr, len(attrs))
	for i, a := range attrs {
		clean[i] = h.attr(a)
	}
	return &redactHandler{next: h.next.WithAttrs(clean), red: h.red}
}

func (h *redactHandler) WithGroup(name string) slog.Handler {
	return &redactHandler{next: h.next.WithGroup(name), red: h.red}
}

func (h *redactHandler) attr(a slog.Attr) slog.Attr {
	if sensitive(a.Key) {
		return slog.String(a.Key, redacted)
	}
	v := a.Value.Resolve()
	switch v.Kind() {
	case slog.KindString:
		return slog.String(a.Key, h.red.Redact(v.String()))
	case slog.KindGroup:
		group := v.Group()
		clean := make([]any, len(group))
		for i, g := range group {
			clean[i] = h.attr(g)
		}
		return slog.Group(a.Key, clean...)
	case slog.KindAny:
		switch x := v.Any().(type) {
		case *url.URL:
			return slog.String(a.Key, URL(x))
		case url.URL:
			return slog.String(a.Key, URL(&x))
		case error:
			return slog.String(a.Key, h.red.Redact(x.Error()))
		default:
			return slog.String(a.Key, h.red.Redact(v.String()))
		}
	}
	return slog.Attr{Key: a.Key, Value: v}
}
