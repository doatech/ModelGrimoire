// Command release makes what a release ships beside the exe, for the
// Release workflow (.github/workflows/release.yml; docs/architecture.md,
// "Build and release"):
//
//	release notices [-check FILE] [-o FILE] EXE…  THIRD-PARTY-NOTICES.txt for the modules linked into the builds
//	release build -version V -o DIR [-previous EXE]  the .syso, the exe, the notices check, the
//	                                             smoke test and pack, as both of the workflow's jobs run them
//	release syso -version V -o FILE              the exe's icon and version info, as a .syso
//	release pack -version V -exe EXE -o DIR      ModelGrimoire-portable.zip and SHA256SUMS
//	release sign DIR                             SHA256SUMS.sig, with RELEASE_SIGNING_KEY's key
//	release verify -version V [-key B64] DIR     check DIR as the app does, with its key (or B64)
//	release notes -version V [-since TAG]        the release notes from .github/release-notes.md,
//	                                             with the changes since TAG, the release before
//	release smoke -exe EXE [-previous EXE] [-version V]  start, load the page, read a data folder
//	release update -previous EXE -version V [-exe EXE]  EXE, a release, updates itself to V from GitHub;
//	                                             then a broken build beside V is rolled back;
//	                                             with -exe, V's exe, before V is out
//	release keygen FILE                          a signing key: the private half into FILE
//
// It is run with go run from the repository's root, by the Release workflow
// (.github/workflows/release.yml).
package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/doatech/modelgrimoire/internal/selfupdate"
)

// debugModule is a module as the build info lists it.
type debugModule = debug.Module

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	var err error
	switch os.Args[1] {
	case "notices":
		err = runNotices(os.Args[2:])
	case "build", "syso", "pack", "sign", "verify", "notes", "smoke", "update", "keygen":
		err = runRelease(os.Args[1], os.Args[2:])
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "release:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: go run ./cmd/release notices|build|syso|pack|sign|verify|notes|smoke|update|keygen …; see the package comment")
	os.Exit(2)
}

// runNotices writes the notices (to -o, else standard output), or with
// -check fails when FILE isn't them: the copy the app shows in Settings ›
// About must be the release's.
func runNotices(args []string) error {
	fs := flag.NewFlagSet("notices", flag.ExitOnError)
	check := fs.String("check", "", "fail unless this file holds the notices")
	out := fs.String("o", "", "write the notices here")
	fs.Parse(args)
	if fs.NArg() == 0 {
		usage()
	}
	src, err := sources()
	if err != nil {
		return err
	}
	b, err := notices(fs.Args(), src)
	if err != nil {
		return err
	}
	switch {
	case *check != "":
		have, err := os.ReadFile(*check)
		if err != nil {
			return err
		}
		if !sameNotices(have, b) {
			builds := strings.Join(fs.Args(), " ")
			return fmt.Errorf("%s isn't the notices for %s: make it again with go run ./cmd/release notices -o %s %s", *check, builds, *check, builds)
		}
		return nil
	case *out != "":
		return os.WriteFile(*out, b, 0o644)
	}
	_, err = os.Stdout.Write(b)
	return err
}

// sameNotices says whether the file kept holds the notices made, whichever
// line ends Git gave it.
func sameNotices(kept, made []byte) bool {
	n := func(b []byte) []byte { return bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n")) }
	return bytes.Equal(n(kept), n(made))
}

// sources asks go where the module cache and the standard library are.
func sources() (Sources, error) {
	b, err := exec.Command("go", "env", "GOMODCACHE", "GOROOT").Output()
	if err != nil {
		return Sources{}, fmt.Errorf("go env: %w", err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 {
		return Sources{}, fmt.Errorf("go env answered %q", b)
	}
	return Sources{ModCache: strings.TrimSpace(lines[0]), GoRoot: strings.TrimSpace(lines[1]), Fonts: filepath.Join("web", "static", "fonts")}, nil
}

// runRelease runs the commands that make and check a release.
func runRelease(name string, args []string) error {
	fs := flag.NewFlagSet(name, flag.ExitOnError)
	version := fs.String("version", "", "the version released, v1.2.3")
	out := fs.String("o", "", "where it goes")
	exe := fs.String("exe", "", "the exe")
	previous := fs.String("previous", "", "the previous release's exe, whose data folder the new one opens")
	since := fs.String("since", "", "the previous release's tag, for the notes' changelog")
	key := fs.String("key", "", "a public key in base64 to check with, instead of the app's (a dry run's)")
	fs.Parse(args)
	switch name {
	case "build":
		return build(*version, *out, *previous)
	case "syso":
		b, err := syso(*version)
		if err != nil {
			return err
		}
		return os.WriteFile(*out, b, 0o644)
	case "pack":
		return pack(*version, *exe, filepath.Join("web", "static", "THIRD-PARTY-NOTICES.txt"), *out)
	case "sign":
		k, err := privateKey(os.Getenv("RELEASE_SIGNING_KEY"))
		if err != nil {
			return err
		}
		return sign(k, fs.Arg(0))
	case "verify":
		pub := selfupdate.PublicKey(selfupdate.ReleaseKey)
		if *key != "" {
			pub = selfupdate.PublicKey(*key)
		}
		if err := verify(pub, *version, fs.Arg(0)); err != nil {
			return err
		}
		fmt.Printf("%s is signed, and passes the checks the app makes before it installs an update\n", fs.Arg(0))
		return nil
	case "notes":
		tmpl, err := os.ReadFile(filepath.Join(".github", "release-notes.md"))
		if err != nil {
			return err
		}
		b, err := notes(tmpl, *version, *since)
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(b)
		return err
	case "smoke":
		data, err := os.MkdirTemp("", "grimoire-smoke-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(data)
		if *previous != "" {
			if err := smoke(*previous, data, "", os.Stdout); err != nil {
				return fmt.Errorf("the previous release: %w", err)
			}
		}
		return smoke(*exe, data, *version, os.Stdout)
	case "update":
		if *previous == "" || *version == "" {
			usage()
		}
		bin, err := os.MkdirTemp("", "grimoire-broken-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(bin)
		broken, err := buildBroken(bin)
		if err != nil {
			return err
		}
		return updateFrom(*previous, *version, *exe, broken, os.Stdout)
	case "keygen":
		if fs.NArg() != 1 {
			usage()
		}
		return keygen(fs.Arg(0), os.Stdout)
	}
	return nil
}

// build makes a release's files in dir from the source in the working
// folder: the .syso, the Windows exe (dir/ModelGrimoire.exe), the notices
// check, the smoke test (over a data folder previous made first, when
// given), then the zip and its sums.
func build(version, dir, previous string) error {
	if _, ok := selfupdate.ParseVersion(version); !ok || !strings.HasPrefix(version, "v") {
		return fmt.Errorf("version %q isn't v1.2.3", version)
	}
	obj, err := syso(version)
	if err != nil {
		return err
	}
	sysoPath := filepath.Join("cmd", "modelgrimoire", "rsrc_windows_amd64.syso")
	if err := os.WriteFile(sysoPath, obj, 0o644); err != nil {
		return err
	}
	defer os.Remove(sysoPath)
	exe := filepath.Join(dir, "build", selfupdate.ExeName)
	cmd := exec.Command("go", "build", "-trimpath", "-ldflags",
		"-s -w -H windowsgui -X github.com/doatech/modelgrimoire/internal/version.Version="+version, "-o", exe, "./cmd/modelgrimoire")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=windows", "GOARCH=amd64")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("building the exe: %w", err)
	}
	if runtime.GOOS == "windows" {
		data, err := os.MkdirTemp("", "grimoire-smoke-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(data)
		if previous != "" {
			if err := smoke(previous, data, "", os.Stdout); err != nil {
				return fmt.Errorf("the previous release: %w", err)
			}
		}
		if err := smoke(exe, data, version, os.Stdout); err != nil {
			return err
		}
	} else {
		fmt.Println("Not on Windows: the smoke test of the Windows exe is left to the workflow.")
	}
	notices := filepath.Join("web", "static", "THIRD-PARTY-NOTICES.txt")
	if err := pack(version, exe, notices, dir); err != nil {
		return err
	}

	// The Linux build, for a server reached in a browser: no window, no
	// self-update, its line added to the sums the signature covers.
	bin := filepath.Join(dir, "build", linuxName)
	cmd = exec.Command("go", "build", "-trimpath", "-ldflags",
		"-s -w -X github.com/doatech/modelgrimoire/internal/version.Version="+version, "-o", bin, "./cmd/modelgrimoire")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH=amd64")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("building the Linux build: %w", err)
	}
	if err := runNotices([]string{"-check", notices, exe, bin}); err != nil {
		return err
	}
	if runtime.GOOS == "linux" && runtime.GOARCH == "amd64" {
		data, err := os.MkdirTemp("", "grimoire-smoke-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(data)
		if err := smoke(bin, data, version, os.Stdout); err != nil {
			return err
		}
	} else {
		fmt.Println("Not on Linux: the smoke test of the Linux build is left to the workflow.")
	}
	return packLinux(version, bin, notices, dir)
}
