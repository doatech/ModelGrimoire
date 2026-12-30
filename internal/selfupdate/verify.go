package selfupdate

import (
	"archive/zip"
	"bufio"
	"bytes"
	"cmp"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/fsx"
)

// The release's files (docs/architecture.md, "Build and release").
const (
	ZipName  = "ModelGrimoire-portable.zip"
	SumsName = "SHA256SUMS"
	SigName  = "SHA256SUMS.sig"
	ExeName  = "ModelGrimoire.exe"
	// VersionName is the zip's file that says which version it holds: it is
	// in the zip the signed sums cover, so a release's version can't be
	// claimed by an older one's files.
	VersionName = "VERSION"
)

// zipFiles are the only files a release's zip may hold.
var zipFiles = []string{ExeName, VersionName, "LICENSE", "NOTICE", "THIRD-PARTY-NOTICES.txt"}

// Codes for a release refused.
const (
	CodeBadSignature apperr.Code = "bad_signature"
	CodeBadHash      apperr.Code = "bad_hash"
	CodeNotNewer     apperr.Code = "not_newer"
	CodeBadZip       apperr.Code = "bad_zip"
)

// preRelease is SemVer's: dot-separated identifiers of letters, digits and
// hyphens.
var preRelease = regexp.MustCompile(`^[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*$`)

// Version is a SemVer version: v1.2.3, v1.2.3-rc.1.
type Version struct {
	Major, Minor, Patch int
	Pre                 string // "" for a release
}

// ParseVersion reads "v1.2.3" or "1.2.3", with an optional "-pre"; build
// metadata ("+…") is ignored.
func ParseVersion(s string) (Version, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	s, _, _ = strings.Cut(s, "+")
	core, pre, hasPre := strings.Cut(s, "-")
	if hasPre && !preRelease.MatchString(pre) {
		return Version{}, false
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return Version{}, false
	}
	var n [3]int
	for i, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil || v < 0 || p != strconv.Itoa(v) {
			return Version{}, false
		}
		n[i] = v
	}
	return Version{n[0], n[1], n[2], pre}, true
}

func (v Version) String() string {
	s := fmt.Sprintf("v%d.%d.%d", v.Major, v.Minor, v.Patch)
	if v.Pre != "" {
		s += "-" + v.Pre
	}
	return s
}

// Compare orders versions as SemVer does: a pre-release comes before its
// release, and pre-releases compare part by part, numbers as numbers.
func (v Version) Compare(o Version) int {
	if c := cmp.Or(cmp.Compare(v.Major, o.Major), cmp.Compare(v.Minor, o.Minor), cmp.Compare(v.Patch, o.Patch)); c != 0 {
		return c
	}
	switch {
	case v.Pre == o.Pre:
		return 0
	case v.Pre == "":
		return 1
	case o.Pre == "":
		return -1
	}
	a, b := strings.Split(v.Pre, "."), strings.Split(o.Pre, ".")
	for i := range min(len(a), len(b)) {
		x, xerr := strconv.Atoi(a[i])
		y, yerr := strconv.Atoi(b[i])
		var c int
		switch {
		case xerr == nil && yerr == nil:
			c = cmp.Compare(x, y)
		case xerr == nil:
			c = -1 // numbers come before words
		case yerr == nil:
			c = 1
		default:
			c = strings.Compare(a[i], b[i])
		}
		if c != 0 {
			return c
		}
	}
	return cmp.Compare(len(a), len(b))
}

// Verify checks a downloaded release before anything in it is used
// (docs/security.md, "Self-update archives"): the signature over sums with
// key, then the zip's SHA256 in sums, then each zip entry's name, then that
// the version it holds is the one released and newer than running. It
// answers that version. The zip is opened once and read through that handle.
func Verify(key ed25519.PublicKey, sums, sig []byte, zipPath string, released, running Version) (Version, error) {
	f, err := fsx.OpenRead(zipPath)
	if err != nil {
		return Version{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return Version{}, err
	}
	v, _, err := verify(key, sums, sig, f, fi.Size(), released, running)
	return v, err
}

// verify is Verify of a zip of size bytes read through z, and answers the
// reader it checked the entries of: what is unpacked is taken from it, so it
// is what was checked.
func verify(key ed25519.PublicKey, sums, sig []byte, z io.ReaderAt, size int64, released, running Version) (Version, *zip.Reader, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(sig)))
	if len(key) != ed25519.PublicKeySize || err != nil || len(raw) != ed25519.SignatureSize || !ed25519.Verify(key, sums, raw) {
		return Version{}, nil, apperr.New(CodeBadSignature, "The update isn’t signed with Model Grimoire’s key.")
	}
	want, ok := sumOf(sums, ZipName)
	if !ok {
		return Version{}, nil, apperr.New(CodeBadHash, "The update’s list of hashes doesn’t include its zip.")
	}
	h := sha256.New()
	if _, err := io.Copy(h, io.NewSectionReader(z, 0, size)); err != nil {
		return Version{}, nil, err
	}
	if hex.EncodeToString(h.Sum(nil)) != want {
		return Version{}, nil, apperr.New(CodeBadHash, "The update’s zip doesn’t match its signed hash.")
	}
	zr, err := zip.NewReader(z, size)
	if err != nil {
		return Version{}, nil, apperr.Wrap(err, CodeBadZip, "The update’s zip can’t be read.")
	}
	if err := checkEntries(zr.File); err != nil {
		return Version{}, nil, err
	}
	b, err := readEntry(zr.File, VersionName, 64)
	if err != nil {
		return Version{}, nil, err
	}
	v, ok := ParseVersion(string(b))
	if !ok || v.Compare(released) != 0 {
		return Version{}, nil, apperr.New(CodeBadZip, fmt.Sprintf("The update’s zip is version %q, not %s.", strings.TrimSpace(string(b)), released))
	}
	if v.Compare(running) <= 0 {
		return Version{}, nil, apperr.New(CodeNotNewer, fmt.Sprintf("The update is %s, not newer than %s.", v, running))
	}
	return v, zr, nil
}

// checkEntries refuses a zip whose entries aren't exactly the release's
// files, each at the top: no folders, no absolute paths, no "..".
func checkEntries(files []*zip.File) error {
	seen := map[string]bool{}
	for _, f := range files {
		name := f.Name
		if strings.ContainsAny(name, `/\:`) || name == "." || name == ".." || name == "" {
			return apperr.New(CodeBadZip, fmt.Sprintf("The update’s zip contains %q, a path outside its folder.", name))
		}
		known := false
		for _, z := range zipFiles {
			known = known || name == z
		}
		if !known || seen[name] || f.Mode().Type() != 0 {
			return apperr.New(CodeBadZip, fmt.Sprintf("The update’s zip contains %q, which no release contains.", name))
		}
		seen[name] = true
	}
	for _, name := range []string{ExeName, VersionName} {
		if !seen[name] {
			return apperr.New(CodeBadZip, "The update’s zip doesn’t contain "+name+".")
		}
	}
	return nil
}

// readEntry reads a zip entry of at most most bytes.
func readEntry(files []*zip.File, name string, most int64) ([]byte, error) {
	for _, f := range files {
		if f.Name != name {
			continue
		}
		if f.UncompressedSize64 > uint64(most) {
			return nil, apperr.New(CodeBadZip, fmt.Sprintf("The update’s %s is too large.", name))
		}
		r, err := f.Open()
		if err != nil {
			return nil, apperr.Wrap(err, CodeBadZip, "The update’s zip can’t be read.")
		}
		defer r.Close()
		b, err := io.ReadAll(io.LimitReader(r, most+1))
		if err != nil || int64(len(b)) > most {
			return nil, apperr.Wrap(err, CodeBadZip, "The update’s zip can’t be read.")
		}
		return b, nil
	}
	return nil, apperr.New(CodeBadZip, "The update’s zip doesn’t contain "+name+".")
}

// sumOf finds name's SHA256 in a SHA256SUMS file ("<hex>  <name>" or
// "<hex> *<name>" lines).
func sumOf(sums []byte, name string) (string, bool) {
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		sum, file, ok := strings.Cut(strings.TrimSpace(sc.Text()), " ")
		file = strings.TrimPrefix(strings.TrimSpace(file), "*")
		if ok && file == name && len(sum) == 64 {
			if _, err := hex.DecodeString(sum); err == nil {
				return strings.ToLower(sum), true
			}
		}
	}
	return "", false
}

// fileSum is a file's SHA256, in hex.
func fileSum(path string) (string, error) {
	f, err := fsx.OpenRead(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
