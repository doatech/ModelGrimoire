package testserver

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Answer is a recorded answer of a service's API, which the Service origin
// gives in its place, so services are tested without the network
// (docs/conventions.md, "Tests").
//
// The path, header values and the body may name the test server's own
// files: {{cdn NAME}} is a freshly signed CDN link to NAME, {{size NAME}} its
// size (a bare number, even in quotes), {{sha256 NAME}} its hash and
// {{autov1 NAME}} Civitai's quick hash of it (in capitals when the template's
// name is: {{SHA256 NAME}}), and {{service}} and {{files}} those origins.
type Answer struct {
	Method string            `json:"method"` // "" answers GET and HEAD
	Path   string            `json:"path"`   // with its query, whose order doesn't matter
	Token  string            `json:"token"`  // "": anyone; "none": only without a token; else only "Bearer <token>"
	Status int               `json:"status"`
	Header map[string]string `json:"header"`
	Body   json.RawMessage   `json:"body"` // JSON sent as it is; a JSON string is sent as its text
}

// Answer adds recorded answers. The first that matches a request is given.
func (s *Server) Answer(answers ...Answer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answers = append(s.answers, answers...)
}

// unscrubbed finds what a recording must not keep: tokens and signatures.
var unscrubbed = regexp.MustCompile(`(?i)\bhf_[a-z0-9]{30,}|x-amz-signature=|[?&](signature|sig|token|policy|key-pair-id)=[^&"{]`)

// LoadAnswers adds the answers recorded in a JSON file (an array of Answer).
// A recording that still holds a token or a signed link is refused.
func (s *Server) LoadAnswers(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if m := unscrubbed.Find(b); m != nil {
		return fmt.Errorf("%s isn't scrubbed: it holds %q", path, m)
	}
	var answers []Answer
	if err := json.Unmarshal(b, &answers); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	for i, a := range answers {
		if _, err := url.Parse(a.Path); err != nil || !strings.HasPrefix(a.Path, "/") || a.Status == 0 {
			return fmt.Errorf("%s: answer %d has no path or status", path, i)
		}
	}
	s.Answer(answers...)
	return nil
}

// answer gives the recorded answer to r, and reports whether there was one.
func (s *Server) answer(w http.ResponseWriter, r *http.Request) bool {
	s.mu.Lock()
	answers := s.answers // a path's templates read files, which take the lock
	s.mu.Unlock()
	var found *Answer
	for i := range answers {
		if s.matches(answers[i], r) {
			found = &answers[i]
			break
		}
	}
	if found == nil {
		return false
	}
	for k, v := range found.Header {
		w.Header().Set(k, s.expand(v))
	}
	body := []byte(found.Body)
	var text string
	if json.Unmarshal(body, &text) == nil {
		body = []byte(text)
	}
	body = []byte(s.expand(string(body)))
	if w.Header().Get("Content-Type") == "" && len(body) > 0 && text == "" {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(found.Status)
	if r.Method != http.MethodHead {
		w.Write(body)
	}
	return true
}

func (s *Server) matches(a Answer, r *http.Request) bool {
	switch {
	case a.Method == "" && r.Method != http.MethodGet && r.Method != http.MethodHead,
		a.Method != "" && a.Method != r.Method:
		return false
	}
	auth := r.Header.Get("Authorization")
	switch a.Token {
	case "":
	case "none":
		if auth != "" {
			return false
		}
	default:
		if auth != "Bearer "+a.Token {
			return false
		}
	}
	want, err := url.Parse(s.expand(a.Path))
	if err != nil || want.Path != r.URL.Path {
		return false
	}
	got, wantQ := r.URL.Query(), want.Query()
	if len(got) != len(wantQ) {
		return false
	}
	for k, v := range wantQ {
		if strings.Join(got[k], "\x00") != strings.Join(v, "\x00") {
			return false
		}
	}
	return true
}

var (
	quotedSize = regexp.MustCompile(`"\{\{size ([^}]+)\}\}"`)
	template   = regexp.MustCompile(`\{\{(cdn|size|sha256|SHA256|autov1|AUTOV1) ([^}]+)\}\}|\{\{(service|files)\}\}`)
)

// expand fills in an answer's templates.
func (s *Server) expand(v string) string {
	v = quotedSize.ReplaceAllString(v, "{{size $1}}")
	return template.ReplaceAllStringFunc(v, func(m string) string {
		sub := template.FindStringSubmatch(m)
		switch sub[3] {
		case "service":
			return s.Service
		case "files":
			return s.Files
		}
		f := s.file(sub[2])
		if f == nil {
			return m
		}
		switch sub[1] {
		case "cdn":
			return s.Sign(f.Name, time.Now())
		case "size":
			return strconv.FormatInt(f.Size(), 10)
		case "sha256":
			return f.SHA256()
		case "SHA256":
			return strings.ToUpper(f.SHA256())
		case "autov1":
			return f.AutoV1()
		}
		return strings.ToUpper(f.AutoV1())
	})
}
