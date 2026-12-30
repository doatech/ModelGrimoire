package main

// THIRD-PARTY-NOTICES.txt (#22): every module linked
// into the exe, as its build info lists it (go version -m reads the same),
// with its licence texts from the module cache, then the Go standard
// library's and the fonts' (Inter and JetBrains Mono). A module with no licence text, or one
// whose licence isn't one of those we take (docs/architecture.md,
// "Dependencies"), fails the release.

import (
	"bytes"
	"debug/buildinfo"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// The licences a linked module may be under: GPL-compatible, and those
// architecture.md allows.
const (
	MIT        = "MIT"
	BSD2       = "BSD-2-Clause"
	BSD3       = "BSD-3-Clause"
	Apache2    = "Apache-2.0"
	ISC        = "ISC"
	notAllowed = ""
)

// mainNames are a module's own licence file, in the order looked for,
// ignoring case. A module without one (LICENSE-MIT and LICENSE-APACHE, as
// dual-licensed modules have) is under the first of its licence files we take.
var mainNames = []string{"license", "license.txt", "license.md", "licence", "licence.txt", "copying", "copying.txt"}

// extraFile names the files carried beside a licence: other licences,
// notices, patent grants and the authors a licence names; never source
// (license.go), as only a .txt or .md or no extension is taken.
var extraFile = regexp.MustCompile(`(?i)^(licen[cs]e|copying|notice|patents|authors)([-_][a-z0-9_-]*)?(\.(txt|md))?$`)

// licenceFile is a file that may be a licence, as opposed to a notice.
var licenceFile = regexp.MustCompile(`(?i)^(licen[cs]e|copying)`)

// restricted are words of licences that add to MIT's, BSD's or Apache's
// what the GPL can't take: a field of use, advertising, a later change of
// licence, a ban on selling. A text holding one is refused whatever else it
// says (#22's review: the JSON licence, BSD-4-Clause, BUSL, Commons Clause).
var restricted = []string{
	"shall be used for good, not evil", "advertising materials", "business source license", "change license",
	"commons clause", "server side public license", "elastic license", "for non-commercial purposes only",
	"for noncommercial purposes only", "non-commercial use only",
	"may not sell", "not be used for commercial", "polyform", "the software is provided to you by the licensor under the license, as defined below, subject to the following condition",
}

var space = regexp.MustCompile(`\s+`)

// most bounds each licence's text, with room for copyright lines and an
// appendix: a text much longer holds more than the licence.
var most = map[string]int{MIT: 2500, BSD2: 2500, BSD3: 3000, ISC: 1500, Apache2: 14000}

// classify names a licence by its text; notAllowed when it is none we take,
// it adds a restriction, or it holds much more than the licence.
func classify(text string) string {
	got := classifyText(text)
	if got == notAllowed || restrictedText(text) || len(text) > most[got] {
		return notAllowed
	}
	return got
}

func restrictedText(text string) bool {
	t := space.ReplaceAllString(strings.ToLower(text), " ")
	for _, r := range restricted {
		if strings.Contains(t, r) {
			return true
		}
	}
	return false
}

func classifyText(text string) string {
	t := space.ReplaceAllString(strings.ToLower(text), " ")
	has := func(s ...string) bool {
		for _, x := range s {
			if !strings.Contains(t, x) {
				return false
			}
		}
		return true
	}
	switch {
	case has("apache license", "version 2.0") && !has("gnu general public license"):
		return Apache2
	case has("permission is hereby granted, free of charge, to any person obtaining a copy", "the above copyright notice and this permission notice shall be included"):
		return MIT
	case has("permission to use, copy, modify, and/or distribute this software for any purpose with or without fee is hereby granted"),
		has("permission to use, copy, modify, and distribute this software for any purpose with or without fee is hereby granted"):
		return ISC
	case has("redistribution and use in source and binary forms, with or without modification, are permitted", "redistributions of source code must retain"):
		if has("neither the name") || has("may not be used to endorse or promote") {
			return BSD3
		}
		return BSD2
	}
	return notAllowed
}

// file is a licence or notice file as the notices carry it.
type file struct {
	name, text string
}

// part is one thing the exe holds that someone else made.
type part struct {
	title   string // "github.com/dustin/go-humanize v1.1.0"
	licence string
	files   []file
}

// moduleFiles reads a module's licence files from dir: its own licence,
// which must be one we take, then the others beside it.
func moduleFiles(dir, module string) (string, []file, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", nil, fmt.Errorf("%s: its source isn't in the module cache (%w); run go mod download", module, err)
	}
	all := names(entries)
	var main string
	for _, n := range mainNames {
		if i := slices.IndexFunc(all, func(e string) bool { return strings.EqualFold(e, n) }); i >= 0 {
			main = all[i]
			break
		}
	}
	var files []file
	var licence string
	for _, name := range all {
		if !extraFile.MatchString(name) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return "", nil, fmt.Errorf("%s: %w", module, err)
		}
		text := string(bytes.TrimSpace(b))
		// Every file carried is read for a restriction, not only the
		// licence: a module may vendor code under another.
		if restrictedText(text) {
			return "", nil, fmt.Errorf("%s's %s adds a restriction the GPL can't take: it can't be shipped without a look", module, name)
		}
		switch {
		case name == main:
			if licence = classify(text); licence == notAllowed {
				return "", nil, fmt.Errorf("%s is under a licence that isn't MIT, BSD, Apache-2.0 or ISC (its %s): it can't be shipped without a look", module, name)
			}
			files = append([]file{{name, text}}, files...) // its own licence first
			continue
		case main == "" && licence == "" && licenceFile.MatchString(name):
			if l := classify(text); l != notAllowed {
				licence = l // a dual licence: we take it under this one
				files = append([]file{{name, text}}, files...)
				continue
			}
		}
		files = append(files, file{name, text})
	}
	if licence == "" {
		return "", nil, fmt.Errorf("%s has no licence text we take (LICENSE, COPYING): it can't be shipped", module)
	}
	return licence, files, nil
}

func names(entries []os.DirEntry) []string {
	var out []string
	for _, e := range entries {
		if !e.IsDir() {
			out = append(out, e.Name())
		}
	}
	slices.Sort(out)
	return out
}

// Sources says where the texts are read from.
type Sources struct {
	ModCache string // go env GOMODCACHE
	GoRoot   string // go env GOROOT: the standard library's LICENSE and PATENTS
	Fonts    string // web/static/fonts: OFL.txt
}

// notices makes THIRD-PARTY-NOTICES.txt for the builds at paths: the
// modules any of them links, as the one file both serve. Each is built by the
// same Go, and links one version of a module.
func notices(paths []string, src Sources) ([]byte, error) {
	var goVersion string
	var deps []*debugModule
	seen := map[string]string{}
	for _, path := range paths {
		info, err := buildinfo.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("reading the modules linked into %s: %w", path, err)
		}
		if goVersion != "" && info.GoVersion != goVersion {
			return nil, fmt.Errorf("%s is built by %s, not %s", path, info.GoVersion, goVersion)
		}
		goVersion = info.GoVersion
		for _, d := range info.Deps {
			v := d.Version
			if d.Replace != nil {
				v = d.Replace.Path + " " + d.Replace.Version
			}
			if was, ok := seen[d.Path]; ok {
				if was != v {
					return nil, fmt.Errorf("%s links %s %s, another build %s", path, d.Path, v, was)
				}
				continue
			}
			seen[d.Path] = v
			deps = append(deps, d)
		}
	}
	return noticesFor(goVersion, deps, src)
}

// noticesFor makes the notices for the modules deps, linked by goVersion.
func noticesFor(goVersion string, deps []*debugModule, src Sources) ([]byte, error) {
	var parts []part
	std := part{title: "The Go standard library and runtime, " + goVersion, licence: BSD3}
	for _, n := range []string{"LICENSE", "PATENTS"} {
		b, err := os.ReadFile(filepath.Join(src.GoRoot, n))
		if err != nil {
			return nil, fmt.Errorf("the Go standard library's %s: %w", n, err)
		}
		std.files = append(std.files, file{n, string(bytes.TrimSpace(b))})
	}
	if classify(std.files[0].text) != BSD3 {
		return nil, fmt.Errorf("the Go standard library's LICENSE isn't BSD-3-Clause")
	}
	parts = append(parts, std)
	deps = slices.Clone(deps)
	slices.SortFunc(deps, func(a, b *debugModule) int { return strings.Compare(a.Path, b.Path) })
	for _, d := range deps {
		m := d
		if d.Replace != nil {
			m = d.Replace
		}
		dir := filepath.Join(src.ModCache, escapePath(m.Path)+"@"+m.Version)
		licence, files, err := moduleFiles(dir, m.Path+" "+m.Version)
		if err != nil {
			return nil, err
		}
		parts = append(parts, part{title: m.Path + " " + m.Version, licence: licence, files: files})
	}
	ofl, err := os.ReadFile(filepath.Join(src.Fonts, "OFL.txt"))
	if err != nil {
		return nil, fmt.Errorf("the fonts' licence: %w", err)
	}
	if !bytes.Contains(ofl, []byte("SIL OPEN FONT LICENSE")) {
		return nil, fmt.Errorf("the fonts' OFL.txt isn't the SIL Open Font License")
	}
	// One OFL.txt holds both fonts' copyright lines over the licence they share.
	for _, font := range []string{"The Inter Project Authors", "The JetBrains Mono Project Authors"} {
		if !bytes.Contains(ofl, []byte(font)) {
			return nil, fmt.Errorf("the fonts' OFL.txt doesn't name %s", font)
		}
	}
	parts = append(parts, part{title: "Inter and JetBrains Mono, the fonts of the window", licence: "OFL-1.1", files: []file{{"OFL.txt", string(bytes.TrimSpace(ofl))}}})

	var buf bytes.Buffer
	buf.WriteString("Model Grimoire holds the software and fonts below, made by others. Each is under\n" +
		"its own licence, whose text follows its name. Model Grimoire itself is under the GNU\n" +
		"General Public License, version 3 or later: see LICENSE and NOTICE.\n")
	for _, p := range parts {
		fmt.Fprintf(&buf, "\n%s\n%s\nLicence: %s\n", strings.Repeat("=", 78), p.title, p.licence)
		for _, f := range p.files {
			fmt.Fprintf(&buf, "\n----- %s -----\n\n%s\n", f.name, f.text)
		}
	}
	return buf.Bytes(), nil
}

// escapePath is a module path as the module cache spells it: each capital
// letter as "!" and the letter in lower case.
func escapePath(p string) string {
	var b strings.Builder
	for _, r := range p {
		if 'A' <= r && r <= 'Z' {
			b.WriteByte('!')
			r += 'a' - 'A'
		}
		b.WriteRune(r)
	}
	return b.String()
}
