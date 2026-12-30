package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	mitText = `MIT License

Copyright (c) 2016 Someone

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.`
	bsd3Text = `Copyright (c) 2009 The Go Authors. All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are
met:

   * Redistributions of source code must retain the above copyright
notice, this list of conditions and the following disclaimer.
   * Neither the name of Google LLC nor the names of its
contributors may be used to endorse or promote products derived from
this software without specific prior written permission.`
	bsd2Text = `Copyright (c) 2012 Someone. All rights reserved.

Redistribution and use in source and binary forms, with or without modification, are
permitted provided that the following conditions are met:

1. Redistributions of source code must retain the above copyright notice, this list of
conditions and the following disclaimer.`
	apacheText = `                                 Apache License
                           Version 2.0, January 2004
                        http://www.apache.org/licenses/`
	iscText = `Copyright (c) 2015 Someone

Permission to use, copy, modify, and/or distribute this software for any
purpose with or without fee is hereby granted, provided that the above
copyright notice and this permission notice appear in all copies.`
	gplText = `                    GNU GENERAL PUBLIC LICENSE
                       Version 3, 29 June 2007`
	ssplText = `Server Side Public License
VERSION 1, OCTOBER 16, 2018`
)

func TestLicencesAreToldByTheirText(t *testing.T) {
	for _, c := range []struct{ name, text, want string }{
		{"MIT", mitText, MIT},
		{"BSD-3-Clause", bsd3Text, BSD3},
		{"BSD-2-Clause", bsd2Text, BSD2},
		{"Apache-2.0", apacheText, Apache2},
		{"ISC", iscText, ISC},
		{"GPL-3.0, not one we take for a dependency", gplText, notAllowed},
		{"SSPL", ssplText, notAllowed},
		{"empty", "", notAllowed},
		{"a sentence that only names MIT", "Licensed under the MIT license.", notAllowed},
	} {
		if got := classify(c.text); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// module writes a module's files into a module cache.
func module(t *testing.T, cache, path string, files map[string]string) {
	t.Helper()
	dir := filepath.Join(cache, escapePath(path))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// The release fails for a module with no licence text, or with one we don't
// take; a module's other licences and notices travel with its own.
func TestTheLicenceCheckRefusesWhatCantShip(t *testing.T) {
	cache := t.TempDir()
	module(t, cache, "example.com/none@v1.0.0", map[string]string{"README.md": "MIT, really"})
	module(t, cache, "example.com/sspl@v1.0.0", map[string]string{"LICENSE": ssplText})
	module(t, cache, "example.com/Upper@v1.0.0", map[string]string{"LICENSE.md": mitText, "NOTICE": "A notice.", "LICENSE-THIRD-PARTY": bsd2Text, "main.go": "package x"})
	if _, _, err := moduleFiles(filepath.Join(cache, "example.com/none@v1.0.0"), "example.com/none v1.0.0"); err == nil || !strings.Contains(err.Error(), "has no licence text") {
		t.Errorf("no licence: %v", err)
	}
	if _, _, err := moduleFiles(filepath.Join(cache, "example.com/sspl@v1.0.0"), "example.com/sspl v1.0.0"); err == nil || !strings.Contains(err.Error(), "restriction the GPL can't take") {
		t.Errorf("SSPL: %v", err)
	}
	if _, _, err := moduleFiles(filepath.Join(cache, "example.com/gone@v1.0.0"), "example.com/gone v1.0.0"); err == nil || !strings.Contains(err.Error(), "isn't in the module cache") {
		t.Errorf("not downloaded: %v", err)
	}
	licence, files, err := moduleFiles(filepath.Join(cache, escapePath("example.com/Upper")+"@v1.0.0"), "example.com/Upper v1.0.0")
	if err != nil || licence != MIT {
		t.Fatalf("%q %v", licence, err)
	}
	var got []string
	for _, f := range files {
		got = append(got, f.name)
	}
	if strings.Join(got, ",") != "LICENSE.md,LICENSE-THIRD-PARTY,NOTICE" {
		t.Fatalf("files %q", got)
	}
}

// The notices list each module linked, sorted, a replaced one by what
// replaced it, after the standard library and before the fonts; a missing
// standard library licence, or an OFL.txt without both fonts' authors, fails.
func TestNoticesListEveryModuleLinked(t *testing.T) {
	cache, root, fonts := t.TempDir(), t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(root, "LICENSE"), []byte(bsd3Text), 0o644)
	os.WriteFile(filepath.Join(root, "PATENTS"), []byte("Additional IP Rights Grant (Patents)"), 0o644)
	ofl := "Copyright (c) 2016 The Inter Project Authors\nCopyright 2020 The JetBrains Mono Project Authors\nSIL OPEN FONT LICENSE Version 1.1"
	os.WriteFile(filepath.Join(fonts, "OFL.txt"), []byte(ofl), 0o644)
	module(t, cache, "example.com/zeta@v1.0.0", map[string]string{"LICENSE": mitText})
	module(t, cache, "example.com/fork@v2.0.0", map[string]string{"COPYING": iscText})
	module(t, cache, "example.com/Alpha@v0.1.0", map[string]string{"LICENSE-MIT": mitText, "LICENSE-APACHE": apacheText})
	deps := []*debugModule{
		{Path: "example.com/zeta", Version: "v1.0.0"},
		{Path: "example.com/orig", Version: "v1.0.0", Replace: &debugModule{Path: "example.com/fork", Version: "v2.0.0"}},
		{Path: "example.com/Alpha", Version: "v0.1.0"},
	}
	src := Sources{ModCache: cache, GoRoot: root, Fonts: fonts}
	b, err := noticesFor("go1.27.3", deps, src)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	order := []string{"The Go standard library and runtime, go1.27.3", "example.com/Alpha v0.1.0\nLicence: Apache-2.0", "example.com/fork v2.0.0\nLicence: ISC", "example.com/zeta v1.0.0\nLicence: MIT", "Inter and JetBrains Mono"}
	at := 0
	for _, want := range order {
		i := strings.Index(text[at:], want)
		if i < 0 {
			t.Fatalf("no %q after %d in:\n%s", want, at, text)
		}
		at += i
	}
	os.WriteFile(filepath.Join(fonts, "OFL.txt"), []byte("Copyright 2020 The JetBrains Mono Project Authors\nSIL OPEN FONT LICENSE Version 1.1"), 0o644)
	if _, err := noticesFor("go1.27.3", deps, src); err == nil {
		t.Fatal("notices whose OFL.txt doesn't name Inter's authors")
	}
	os.WriteFile(filepath.Join(fonts, "OFL.txt"), []byte(ofl), 0o644)
	os.Remove(filepath.Join(root, "PATENTS"))
	if _, err := noticesFor("go1.27.3", deps, src); err == nil {
		t.Fatal("notices without the standard library's PATENTS")
	}
}

// The check compares what is kept with what is made, whichever line ends
// Git gave the file.
func TestTheCheckComparesTheNotices(t *testing.T) {
	if !sameNotices([]byte("a\r\nb\r\n"), []byte("a\nb\n")) || sameNotices([]byte("a\nb\n"), []byte("a\nc\n")) {
		t.Fatal("the comparison is wrong")
	}
}

// Licences that add to MIT's, BSD's or Apache's, or files that only look
// like licences, are told apart.
func TestARestrictionIsRefused(t *testing.T) {
	if restrictedText("for any purpose, commercial or non-commercial, and by any means") {
		t.Error("a grant for any purpose was read as a restriction")
	}
	for _, c := range []struct{ name, text string }{
		{"the JSON licence", mitText + "\n\nThe Software shall be used for Good, not Evil."},
		{"BSD-4-Clause", bsd3Text + "\n   * All advertising materials mentioning features or use of this software must display the following acknowledgement."},
		{"BUSL with Apache as its change licence", "Business Source License 1.1\n\nChange License: Apache License, Version 2.0"},
		{"Commons Clause", "\"Commons Clause\" License Condition v1.0\n\n" + mitText},
		{"MIT with a long appendix", mitText + strings.Repeat(" more terms", 300)},
		{"for non-commercial purposes only", mitText + "\nThis software may be used for non-commercial purposes only."},
	} {
		if got := classify(c.text); got != notAllowed {
			t.Errorf("%s was taken as %s", c.name, got)
		}
	}
	cache := t.TempDir()
	module(t, cache, "example.com/vendored@v1.0.0", map[string]string{"LICENSE": mitText, "LICENSE-VENDORED": ssplText + " Server Side Public License"})
	if _, _, err := moduleFiles(filepath.Join(cache, "example.com/vendored@v1.0.0"), "example.com/vendored v1.0.0"); err == nil {
		t.Error("a vendored SSPL file was carried")
	}
	module(t, cache, "example.com/src@v1.0.0", map[string]string{"License.txt": mitText, "license.go": "package x", "authors.go": "package x", "notice_test.go": "package x"})
	licence, files, err := moduleFiles(filepath.Join(cache, "example.com/src@v1.0.0"), "example.com/src v1.0.0")
	if err != nil || licence != MIT || len(files) != 1 || files[0].name != "License.txt" {
		t.Fatalf("%q %+v %v", licence, files, err)
	}
}
