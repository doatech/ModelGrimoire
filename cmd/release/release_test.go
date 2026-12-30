package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/doatech/modelgrimoire/internal/selfupdate"
)

// chdirRoot runs the test from the repository's root, as the workflow runs
// the tool.
func chdirRoot(t *testing.T) {
	t.Helper()
	t.Chdir(filepath.Join("..", ".."))
}

// A dry run of the release: pack, sign with a new key, and the app's own
// checks pass with that key; a zip changed after signing is refused (issue
// #112).
func TestADryRunMakesAReleaseTheAppAccepts(t *testing.T) {
	chdirRoot(t)
	dir := t.TempDir()
	exe := filepath.Join(dir, "built.exe")
	os.WriteFile(exe, []byte("an exe"), 0o755)
	out := filepath.Join(dir, "dist")
	os.Mkdir(out, 0o755)
	if err := pack("v0.9.1", exe, filepath.Join("web", "static", "THIRD-PARTY-NOTICES.txt"), out); err != nil {
		t.Fatal(err)
	}
	if err := packLinux("v0.9.1", exe, filepath.Join("web", "static", "THIRD-PARTY-NOTICES.txt"), out); err != nil {
		t.Fatal(err)
	}
	keyFile := filepath.Join(dir, "release.key")
	var said bytes.Buffer
	if err := keygen(keyFile, &said); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(keyFile); fi.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Fatalf("the private key is readable by others: %v", fi.Mode())
	}
	lines := strings.Split(strings.TrimSpace(said.String()), "\n")
	pub := selfupdate.PublicKey(lines[len(lines)-1])
	if pub == nil {
		t.Fatalf("keygen printed no public key:\n%s", said.String())
	}
	seed, _ := os.ReadFile(keyFile)
	priv, err := privateKey(string(seed))
	if err != nil {
		t.Fatal(err)
	}
	if err := sign(priv, out); err != nil {
		t.Fatal(err)
	}
	if err := verify(pub, "v0.9.1", out); err != nil {
		t.Fatalf("the app refuses the release: %v", err)
	}
	// The zip holds the exe, VERSION and the licence files, Windows' line
	// ends in the text.
	zr, err := zip.OpenReader(filepath.Join(out, selfupdate.ZipName))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
		if f.Name == "NOTICE" {
			r, _ := f.Open()
			var b bytes.Buffer
			b.ReadFrom(r)
			if !bytes.Contains(b.Bytes(), []byte("\r\n")) {
				t.Error("NOTICE has Unix line ends")
			}
		}
	}
	zr.Close()
	if strings.Join(names, ",") != "ModelGrimoire.exe,LICENSE,NOTICE,THIRD-PARTY-NOTICES.txt,VERSION" {
		t.Fatalf("the zip holds %q", names)
	}
	// The Linux archive: one folder holding the program, runnable, VERSION
	// and the licence files; its sum is the second line of the sums signed.
	if sums := strings.Split(strings.TrimSpace(read(t, filepath.Join(out, selfupdate.SumsName))), "\n"); len(sums) != 2 ||
		!strings.HasSuffix(sums[1], "  "+linuxArchive) {
		t.Fatalf("the sums: %q", sums)
	}
	gz, err := os.Open(filepath.Join(out, linuxArchive))
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	zr2, err := gzip.NewReader(gz)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(zr2)
	names = nil
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}
		names = append(names, fmt.Sprintf("%s %o", h.Name, h.Mode))
	}
	if strings.Join(names, ",") != "ModelGrimoire/modelgrimoire 755,ModelGrimoire/LICENSE 644,ModelGrimoire/NOTICE 644,ModelGrimoire/THIRD-PARTY-NOTICES.txt 644,ModelGrimoire/VERSION 644" {
		t.Fatalf("the archive holds %q", names)
	}
	// Packed again, the zip is the same bytes.
	again := filepath.Join(dir, "again")
	os.Mkdir(again, 0o755)
	pack("v0.9.1", exe, filepath.Join("web", "static", "THIRD-PARTY-NOTICES.txt"), again)
	if read(t, filepath.Join(again, selfupdate.SumsName)) != strings.SplitAfter(read(t, filepath.Join(out, selfupdate.SumsName)), "\n")[0] {
		t.Error("the zip isn't made the same twice")
	}
	// Another key, or a zip changed after signing, is refused.
	other, _, _ := ed25519.GenerateKey(nil)
	if err := verify(other, "v0.9.1", out); err == nil {
		t.Error("another key's check passed")
	}
	f, _ := os.OpenFile(filepath.Join(out, selfupdate.ZipName), os.O_APPEND|os.O_WRONLY, 0)
	f.Write([]byte("x"))
	f.Close()
	if err := verify(pub, "v0.9.1", out); err == nil {
		t.Error("a changed zip passed")
	}
	if err := verify(nil, "v0.9.1", out); err == nil || !strings.Contains(err.Error(), "ReleaseKey") {
		t.Errorf("no key: %v", err)
	}
	if _, err := privateKey(base64.StdEncoding.EncodeToString([]byte("short"))); err == nil {
		t.Error("a short key was read")
	}
}

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The release notes' template carries the SmartScreen lines (issue #112),
// and every field is filled.
func TestTheNotesSayWhatSmartScreenShows(t *testing.T) {
	chdirRoot(t)
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, selfupdate.SumsName), []byte(strings.Repeat("a", 64)+"  "+selfupdate.ZipName+"\n"), 0o644)
	tmpl, err := os.ReadFile(filepath.Join(".github", "release-notes.md"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := notes(tmpl, "v0.9.1", dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Model Grimoire v0.9.1", "Windows protected your PC", "**More info**", "**Run anyway**", strings.Repeat("a", 64)} {
		if !bytes.Contains(b, []byte(want)) {
			t.Errorf("the notes lack %q", want)
		}
	}
	if _, err := notes([]byte("{{other}}"), "v0.9.1", dir); err == nil {
		t.Error("a field left unfilled")
	}
}

// The smoke test starts the exe on a free port, loads the page and reads its
// version, over a data folder the previous release made.
func TestSmokeStartsTheExe(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the app")
	}
	exe := filepath.Join(t.TempDir(), "mg"+filepath.Ext(os.Args[0]))
	cmd := exec.Command("go", "build", "-o", exe, "-ldflags", "-X github.com/doatech/modelgrimoire/internal/version.Version=v0.0.7", "./cmd/modelgrimoire")
	cmd.Dir = filepath.Join("..", "..")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	data := t.TempDir()
	var out bytes.Buffer
	if err := smoke(exe, data, "", &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if err := smoke(exe, data, "v0.0.7", &out); err != nil {
		t.Fatalf("over the data folder it made: %v\n%s", err, out.String())
	}
	if err := smoke(exe, data, "v9.9.9", &out); err == nil {
		t.Fatal("a wrong version passed")
	}
}

// The update check's second half: a broken build staged beside a release is
// rolled back when it next starts, the database copy put back (#114). The
// first half asks GitHub, so only the Release workflow runs it.
func TestTheUpdateCheckRollsBackABrokenBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the app")
	}
	t.Chdir(filepath.Join("..", ".."))
	bin := t.TempDir()
	exe := filepath.Join(bin, "app", selfupdate.ExeName)
	cmd := exec.Command("go", "build", "-o", exe, "-ldflags", "-X github.com/doatech/modelgrimoire/internal/version.Version=v0.0.7", "./cmd/modelgrimoire")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	broken, err := buildBroken(bin)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := rollBackBroken(exe, t.TempDir(), "v0.0.7", broken, &out); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "v0.0.7 rolled back a broken build") {
		t.Fatalf("it doesn't say so:\n%s", out.String())
	}
}
