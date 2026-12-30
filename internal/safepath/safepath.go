// Package safepath checks paths and names that come from outside the app: the
// API, services, files we didn't write.
//
// Two rules hold whatever system we run on, because the files end up on
// Windows:
//
//   - A relative path is slash-separated, has no empty, "." or ".." parts, and
//     is never absolute, a drive, a UNC share or a device. Joined to a root, it
//     stays inside that root.
//   - Every name is one Windows accepts: no reserved characters, no control
//     characters, no trailing dot or space, not a device name, at most 255
//     UTF-16 units.
//
// The person's own junctions and symbolic links inside a root are followed on
// purpose (see docs/decisions.md); this package checks paths lexically.
package safepath

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

// ErrInvalid is wrapped by every error this package returns.
var ErrInvalid = errors.New("invalid path")

// MaxName is the longest name Windows allows, in UTF-16 units.
const MaxName = 255

// Beside is how much longer than a model's name the longest name the app
// writes beside it can be: a partial download's resume file while it is
// written, ".<name>.part.json.tmp-" and ten digits; as long as a ".pt"
// model's shared file being written, ".<stem>.civitai.info.<ten digits>.tmp".
const Beside = 26

// MaxModel is the longest name a model the app downloads or renames takes, in
// UTF-16 units, so every file written beside it fits too.
const MaxModel = MaxName - Beside

// maxRel bounds a relative path. Long paths work on Windows (Go adds the \\?\
// prefix), but nothing legitimate in a library is this deep.
const maxRel = 4096

// reserved are Windows device names. They are reserved with any extension
// ("nul.txt") and with trailing spaces before the dot.
var reserved = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true, "CONIN$": true, "CONOUT$": true,
	"COM0": true, "COM1": true, "COM2": true, "COM3": true, "COM4": true,
	"COM5": true, "COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"COM¹": true, "COM²": true, "COM³": true,
	"LPT0": true, "LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true,
	"LPT5": true, "LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
	"LPT¹": true, "LPT²": true, "LPT³": true,
}

// refusal is why a name or a path was refused: for the log, and as a sentence
// for the person who typed it.
type refusal struct{ detail, say string }

func (r *refusal) Error() string { return ErrInvalid.Error() + ": " + r.detail }
func (r *refusal) Unwrap() error { return ErrInvalid }

// invalidf refuses with say, a sentence for people, and a detail for the log.
func invalidf(say, format string, args ...any) error {
	return &refusal{detail: fmt.Sprintf(format, args...), say: say}
}

// Say is why Name, Rel or Join refused, as a sentence for the person who
// named the folder or the file.
func Say(err error) string {
	if r, ok := errors.AsType[*refusal](err); ok {
		return r.say
	}
	return sayOutside
}

// What a refusal says to people.
const (
	sayEmpty    = "A name can't be empty."
	sayDots     = "A folder can't be named “.” or “..”."
	sayText     = "The name contains characters that aren't valid text."
	sayLong     = "A name can be 255 characters at most."
	sayRunes    = "A name can't contain < > : \" / \\ | ? * or a control character."
	sayEnd      = "A name can't end with a dot or a space."
	sayPathLong = "That path is too long."
	saySlashes  = "Separate the folders in a path with “/”, not “\\”."
	sayDrive    = "Enter a path inside the library folder, not a full path."
	sayPart     = "A path can't start or end with “/” or contain “//”."
	sayOutside  = "That folder isn't inside its library folder."
)

// badRune reports characters Windows refuses in a name.
func badRune(r rune) bool {
	if r < 0x20 {
		return true
	}
	switch r {
	case '<', '>', ':', '"', '/', '\\', '|', '?', '*':
		return true
	}
	return false
}

// isReserved reports whether a name is a device name, whatever its extension.
func isReserved(name string) bool {
	base := name
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	return reserved[strings.ToUpper(strings.TrimRight(base, " "))]
}

// Len is a name's length as Windows counts it, in UTF-16 units.
func Len(name string) int { return utf16Len(name) }

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// Name checks one file or folder name.
func Name(name string) error {
	switch {
	case name == "":
		return invalidf(sayEmpty, "empty name")
	case name == "." || name == "..":
		return invalidf(sayDots, "%q is not a name", name)
	case !utf8.ValidString(name):
		return invalidf(sayText, "name is not valid UTF-8")
	case utf16Len(name) > MaxName:
		return invalidf(sayLong, "name is longer than %d characters", MaxName)
	}
	for _, r := range name {
		if badRune(r) {
			return invalidf(sayRunes, "name %q contains %q", name, r)
		}
	}
	if last := name[len(name)-1]; last == '.' || last == ' ' {
		return invalidf(sayEnd, "name %q ends with a dot or a space", name)
	}
	if isReserved(name) {
		return invalidf(fmt.Sprintf("“%s” is a name reserved by Windows.", name), "%q is a reserved name on Windows", name)
	}
	return nil
}

// CleanName turns a name from outside (a service's file name, a title) into one
// that passes Name, changing as little as possible: bad characters become "_",
// trailing dots and spaces go, device names get a "_", and an overlong name is
// shortened before its extension.
func CleanName(name string) string {
	name = strings.ToValidUTF8(name, "_")
	var b strings.Builder
	for _, r := range name {
		if badRune(r) {
			b.WriteByte('_')
		} else {
			b.WriteRune(r)
		}
	}
	name = strings.TrimSpace(b.String())
	name = strings.TrimRight(name, ". ")
	if name == "" {
		return "_"
	}
	if isReserved(name) {
		if i := strings.IndexByte(name, '.'); i >= 0 {
			name = strings.TrimRight(name[:i], " ") + "_" + name[i:]
		} else {
			name += "_"
		}
	}
	return shorten(name, MaxName)
}

// ModelName is CleanName for a model's file: shortened to MaxModel, so the
// files the app writes beside it fit.
func ModelName(name string) string { return shorten(CleanName(name), MaxModel) }

// Suffixed puts suffix (letters, digits, '.', '-' and '_') before the
// extension of a model's file name: "model-2.safetensors". A name that would
// be longer than MaxModel loses the end of its stem, never the suffix or the
// extension.
func Suffixed(name, suffix string) string {
	ext := extOf(name)
	return cut(strings.TrimSuffix(name, ext), MaxModel-utf16Len(ext)-utf16Len(suffix)) + suffix + ext
}

// extOf is a name's extension when it is short enough to keep whole.
func extOf(name string) string {
	ext := filepath.Ext(name)
	if utf16Len(ext) > 32 {
		return ""
	}
	return ext
}

// shorten cuts a name to most UTF-16 units, keeping a short extension.
func shorten(name string, most int) string {
	if utf16Len(name) <= most {
		return name
	}
	ext := extOf(name)
	return cut(strings.TrimSuffix(name, ext), most-utf16Len(ext)) + ext
}

// cut shortens a stem to most UTF-16 units, without a trailing dot or space;
// a stem cut to nothing is "_".
func cut(stem string, most int) string {
	if utf16Len(stem) > most {
		var b strings.Builder
		n := 0
		for _, r := range stem {
			w := utf16.RuneLen(r)
			if n+w > most {
				break
			}
			b.WriteRune(r)
			n += w
		}
		stem = b.String()
	}
	if stem = strings.TrimRight(stem, ". "); stem == "" {
		return "_"
	}
	return stem
}

// Rel checks a slash-separated path relative to a root. It is accepted exactly
// as written or refused; nothing is tidied silently. "" means the root itself.
func Rel(p string) (string, error) {
	if p == "" {
		return "", nil
	}
	if len(p) > maxRel {
		return "", invalidf(sayPathLong, "path is too long")
	}
	// A drive or a share gets its own sentence; its ":" or "\\" would refuse
	// it anyway.
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\\`) || len(p) > 1 && p[1] == ':' {
		return "", invalidf(sayDrive, "path %q is absolute", p)
	}
	if strings.ContainsRune(p, '\\') {
		return "", invalidf(saySlashes, "path %q uses backslashes; use forward slashes", p)
	}
	for part := range strings.SplitSeq(p, "/") {
		if part == "" {
			return "", invalidf(sayPart, "path %q has an empty part", p)
		}
		if err := Name(part); err != nil {
			return "", err
		}
	}
	return p, nil
}

// Join joins a relative path from outside to root, an absolute folder of ours,
// and checks that the result stays inside root.
func Join(root, rel string) (string, error) {
	r, err := Rel(rel)
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(root) {
		return "", invalidf(sayOutside, "root %q is not absolute", root)
	}
	full := filepath.Join(root, filepath.FromSlash(r))
	if !Within(root, full) {
		return "", invalidf(sayOutside, "path %q leaves its folder", rel)
	}
	return full, nil
}

// Within reports whether p is root itself or lexically inside it. On Windows
// the comparison ignores case, as the file system does. It checks that a path
// made from root stays in it; Inside compares folders the person chose.
func Within(root, p string) bool {
	rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(p))
	if err != nil {
		return false
	}
	return rel == "." || filepath.IsLocal(rel)
}

// Inside reports whether p is folder root or inside it, name by name and
// ignoring case on every system, as library folders are compared.
func Inside(root, p string) bool {
	r, q := names(root), names(p)
	return len(r) <= len(q) && slices.EqualFunc(r, q[:len(r)], strings.EqualFold)
}

// names splits a path into its folder names, the drive or share first on
// Windows.
func names(p string) []string {
	return strings.FieldsFunc(filepath.ToSlash(filepath.Clean(p)), func(r rune) bool { return r == '/' })
}

// Fold is a path as a key compares it: clean and lower case.
func Fold(p string) string { return strings.ToLower(filepath.Clean(p)) }
