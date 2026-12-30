package main

import (
	"flag"
	"io"
	"strings"
	"testing"
)

func TestLinkArg(t *testing.T) {
	for _, args := range [][]string{nil, {"modelgrimoire://add?url=x"}, {"ModelGrimoire://open"}} {
		if _, err := linkArg(args); err != nil {
			t.Errorf("%q: %v", args, err)
		}
	}
	for _, args := range [][]string{{"download"}, {"probe", "https://x"}, {"https://civitai.com/models/1"}, {"modelgrimoire://a", "b"}} {
		if _, err := linkArg(args); err == nil {
			t.Errorf("%q was accepted as a link", args)
		}
	}
}

func TestOneLinkTakesFlagsOnEitherSide(t *testing.T) {
	for _, args := range [][]string{{"https://x/a", "-to", "D"}, {"-to", "D", "https://x/a"}} {
		fs := flag.NewFlagSet("download", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		to := fs.String("to", "", "")
		link, err := oneLink(fs, args)
		if err != nil || link != "https://x/a" || *to != "D" {
			t.Errorf("%q: %q %q %v", args, link, *to, err)
		}
	}
	for _, args := range [][]string{nil, {"https://x/a", "https://x/b"}, {"-nope", "https://x/a"}} {
		fs := flag.NewFlagSet("download", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		fs.String("to", "", "")
		if _, err := oneLink(fs, args); err == nil {
			t.Errorf("%q was taken", args)
		}
	}
}

func TestACommandSaysWhatWentWrong(t *testing.T) {
	var out, errs strings.Builder
	if code := command("probe", []string{"ftp://x/a"}, &out, &errs); code != 1 || errs.String() != "Model Grimoire: Enter a link that starts with https://.\n" {
		t.Fatalf("exit %d, %q", code, errs.String())
	}
	if code := command("download", nil, &out, &errs); code != 2 {
		t.Fatalf("no link: exit %d", code)
	}
}
