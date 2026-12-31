package main

// Packing, signing and checking a release (#112; docs/architecture.md,
// "Build and release").

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/selfupdate"
)

// zipTime is every zip entry's time, so the same files make the same zip.
var zipTime = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// pack writes ModelGrimoire-portable.zip into dir (the exe, VERSION and the
// licence files) and SHA256SUMS beside it.
func pack(version, exe, notices, dir string) error {
	if _, ok := selfupdate.ParseVersion(version); !ok || !strings.HasPrefix(version, "v") {
		return fmt.Errorf("version %q isn't v1.2.3", version)
	}
	files := []struct{ name, from string }{
		{selfupdate.ExeName, exe},
		{"LICENSE", "LICENSE"},
		{"NOTICE", "NOTICE"},
		{"THIRD-PARTY-NOTICES.txt", notices},
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name string, body []byte) error {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: zipTime})
		if err != nil {
			return err
		}
		_, err = w.Write(body)
		return err
	}
	for _, f := range files {
		b, err := os.ReadFile(f.from)
		if err != nil {
			return err
		}
		if f.name != selfupdate.ExeName {
			b = bytes.ReplaceAll(b, []byte("\n"), []byte("\r\n")) // Notepad's line ends
		}
		if err := add(f.name, b); err != nil {
			return err
		}
	}
	if err := add(selfupdate.VersionName, []byte(version+"\n")); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, selfupdate.ZipName), buf.Bytes(), 0o644); err != nil {
		return err
	}
	sum := sha256.Sum256(buf.Bytes())
	return os.WriteFile(filepath.Join(dir, selfupdate.SumsName), []byte(hex.EncodeToString(sum[:])+"  "+selfupdate.ZipName+"\n"), 0o644)
}

// The Linux build's archive, and its program's name in it.
const (
	linuxArchive = "ModelGrimoire-linux-amd64.tar.gz"
	linuxName    = "modelgrimoire"
)

// packLinux writes the Linux archive into dir: a ModelGrimoire folder with
// the program, VERSION and the licence files, which keeps its data beside it
// when it can write there, as the zip does. Its sum is added to SHA256SUMS,
// which pack wrote, so the one signature covers both.
func packLinux(version, bin, notices, dir string) error {
	files := []struct {
		name, from string
		mode       int64
	}{
		{linuxName, bin, 0o755},
		{"LICENSE", "LICENSE", 0o644},
		{"NOTICE", "NOTICE", 0o644},
		{"THIRD-PARTY-NOTICES.txt", notices, 0o644},
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.ModTime = zipTime
	tw := tar.NewWriter(zw)
	add := func(name string, mode int64, body []byte) error {
		h := &tar.Header{Name: "ModelGrimoire/" + name, Mode: mode, Size: int64(len(body)), ModTime: zipTime, Typeflag: tar.TypeReg, Format: tar.FormatPAX}
		if err := tw.WriteHeader(h); err != nil {
			return err
		}
		_, err := tw.Write(body)
		return err
	}
	for _, f := range files {
		b, err := os.ReadFile(f.from)
		if err != nil {
			return err
		}
		if err := add(f.name, f.mode, b); err != nil {
			return err
		}
	}
	if err := add(selfupdate.VersionName, 0o644, []byte(version+"\n")); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, linuxArchive), buf.Bytes(), 0o644); err != nil {
		return err
	}
	sum := sha256.Sum256(buf.Bytes())
	sums, err := os.OpenFile(filepath.Join(dir, selfupdate.SumsName), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(sums, "%s  %s\n", hex.EncodeToString(sum[:]), linuxArchive); err != nil {
		sums.Close()
		return err
	}
	return sums.Close()
}

// keygen makes a signing key: the private half (its seed, in base64) into
// file, readable by the owner only, and the public half printed, for
// selfupdate.ReleaseKey.
func keygen(file string, out io.Writer) error {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(base64.StdEncoding.EncodeToString(priv.Seed()) + "\n"); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Fprintf(out, "The private key is in %s: make it the release environment's RELEASE_SIGNING_KEY secret, then delete the file.\n", file)
	fmt.Fprintf(out, "The public key, for ReleaseKey in internal/selfupdate/key.go:\n%s\n", base64.StdEncoding.EncodeToString(pub))
	return nil
}

// privateKey reads a key keygen made: its seed in base64.
func privateKey(b64 string) (ed25519.PrivateKey, error) {
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("the signing key isn't an Ed25519 seed in base64")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// sign writes SHA256SUMS.sig beside dir's SHA256SUMS.
func sign(key ed25519.PrivateKey, dir string) error {
	sums, err := os.ReadFile(filepath.Join(dir, selfupdate.SumsName))
	if err != nil {
		return err
	}
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(key, sums)) + "\n"
	return os.WriteFile(filepath.Join(dir, selfupdate.SigName), []byte(sig), 0o644)
}

// verify checks dir's release as the app's self-update does, with pub: the
// signature, the hash, the zip's entries and the version it holds.
func verify(pub ed25519.PublicKey, version, dir string) error {
	if len(pub) != ed25519.PublicKeySize {
		return errors.New("no public key to check with: set ReleaseKey in internal/selfupdate/key.go (go run ./cmd/release keygen)")
	}
	sums, err := os.ReadFile(filepath.Join(dir, selfupdate.SumsName))
	if err != nil {
		return err
	}
	sig, err := os.ReadFile(filepath.Join(dir, selfupdate.SigName))
	if err != nil {
		return err
	}
	released, ok := selfupdate.ParseVersion(version)
	if !ok {
		return fmt.Errorf("version %q isn't v1.2.3", version)
	}
	_, err = selfupdate.Verify(pub, sums, sig, filepath.Join(dir, selfupdate.ZipName), released, selfupdate.Version{})
	return err
}

// notes fills the release notes' template: {{changelog}}, GitHub's page of
// the commits since the release before, or of every commit when there is none.
func notes(template []byte, version, since string) ([]byte, error) {
	changelog := "https://github.com/doatech/ModelGrimoire/commits/" + version
	if since != "" {
		changelog = "https://github.com/doatech/ModelGrimoire/compare/" + since + "..." + version
	}
	out := strings.ReplaceAll(string(template), "{{changelog}}", changelog)
	if strings.Contains(out, "{{") {
		return nil, errors.New("the release notes' template has a field this tool doesn't fill")
	}
	return []byte(out), nil
}

// smoke starts exe over data on a free port, loads the page and reads the
// app's version through the API, then stops it.
func smoke(exe, data, want string, out io.Writer) error {
	l, err := launch(exe, data, out)
	if err != nil {
		return err
	}
	defer l.stop()
	a, err := l.next(2 * time.Minute)
	if err != nil {
		return fmt.Errorf("%s: %w", exe, err)
	}
	page, err := get(a.addr+"/", "")
	if err != nil || !bytes.Contains(page, []byte("<title>")) {
		return fmt.Errorf("the page didn't load: %v", err)
	}
	v, err := a.version()
	if err != nil {
		return err
	}
	if want != "" && v != want {
		return fmt.Errorf("%s says it is %s, not %s", exe, v, want)
	}
	fmt.Fprintf(l.out, "%s served %s over %s\n", filepath.Base(exe), v, data)
	return nil
}

// get reads the app's own address, through the loopback client.
func get(url, token string) ([]byte, error) {
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	if token != "" {
		req.Header.Set("X-Grimoire-Token", token)
	}
	resp, err := httpx.NewLoopback().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %d", url, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
}
