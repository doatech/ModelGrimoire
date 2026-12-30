package comfy

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"github.com/doatech/modelgrimoire/internal/layout"
	"github.com/doatech/modelgrimoire/internal/safepath"
)

// Spec § 9, "extra_model_paths.yaml": the part of YAML these files use.

// The most we read of an extra_model_paths.yaml: its bytes, and the keys and
// paths it holds. A real one has a few dozen; the caps keep the work a file
// makes in step with what a real one needs.
const (
	maxExtraPaths   = 1 << 20
	maxExtraKeys    = 1000 // sections and keys together
	maxExtraFolders = 1000 // paths named
)

// extraSection is one section of an extra paths file as written: its name, its
// base_path, and each kind folder's paths, in the file's order.
type extraSection struct {
	Name     string
	BasePath string
	Folders  []extraFolder
}

// extraFolder is a kind folder's key ("loras") and its paths as written.
type extraFolder struct {
	Key   string
	Paths []string
}

// parseExtraPaths reads an extra paths file: sections at the left edge, each of
// key: value lines indented alike, a value plain, quoted, or a | block of one
// path per line. Comments and blank lines are skipped. Anything else is an
// error: the file is one that can't be read.
func parseExtraPaths(b []byte) ([]extraSection, error) {
	if len(b) > maxExtraPaths {
		return nil, errors.New("larger than 1 MiB")
	}
	text := strings.TrimPrefix(string(b), "\xef\xbb\xbf")
	var (
		secs      []extraSection
		cur       *extraSection
		keyIndent = -1 // the indent of the current section's keys, once known
		block     *extraFolder
		blockAt   = -1 // the indent of the current block's lines, once known
		started   bool // a section or a key was read: "---" is allowed only before
		keys      int
	)
	lines := strings.Split(text, "\n")
	for n, line := range lines {
		line = strings.TrimSuffix(line, "\r")
		fail := func(format string, args ...any) ([]extraSection, error) {
			return nil, fmt.Errorf("line %d: %s", n+1, fmt.Sprintf(format, args...))
		}
		indent := len(line) - len(strings.TrimLeft(line, " "))
		rest := line[indent:]

		if block != nil {
			switch {
			case strings.TrimSpace(line) == "":
				continue // a blank line inside a block names nothing
			case blockAt < 0 && indent > keyIndent:
				blockAt = indent
				fallthrough
			case blockAt >= 0 && indent >= blockAt:
				block.Paths = append(block.Paths, strings.TrimRight(line[blockAt:], " \t"))
				continue
			}
			setFolder(cur, *block)
			block, blockAt = nil, -1
		}

		if strings.TrimSpace(rest) == "" || strings.HasPrefix(rest, "#") {
			continue
		}
		if strings.HasPrefix(rest, "\t") {
			return fail("a tab in the indent")
		}
		if indent == 0 && !started && (rest == "---" || strings.HasPrefix(rest, "--- #")) {
			continue
		}
		started = true
		key, value, err := splitKey(rest)
		if err != nil {
			return fail("%v", err)
		}
		if keys++; keys > maxExtraKeys {
			return fail("more than %d keys", maxExtraKeys)
		}
		if indent == 0 {
			if value != "" {
				return fail("section %q has a value on its line", key)
			}
			secs = setSection(secs, extraSection{Name: key})
			cur = &secs[len(secs)-1]
			keyIndent = -1
			continue
		}
		if cur == nil {
			return fail("a key outside any section")
		}
		if keyIndent < 0 {
			keyIndent = indent
		} else if indent != keyIndent {
			return fail("indented unlike the keys before it")
		}
		if b, _ := blockStart(value); b {
			block = &extraFolder{Key: key}
			blockAt = -1
			continue
		}
		v, err := scalar(value)
		if err != nil {
			return fail("%s: %v", key, err)
		}
		switch key {
		case "base_path":
			cur.BasePath = v
		case "is_default":
			// Read and ignored.
		default:
			setFolder(cur, extraFolder{Key: key, Paths: strings.Split(v, "\n")})
		}
	}
	if block != nil {
		setFolder(cur, *block)
	}
	paths := 0
	for _, s := range secs {
		for _, f := range s.Folders {
			paths += len(f.Paths)
		}
	}
	if paths > maxExtraFolders {
		return nil, fmt.Errorf("more than %d paths", maxExtraFolders)
	}
	return secs, nil
}

// setSection adds s, or replaces a section of its name, as YAML keeps the last
// of two keys alike.
func setSection(secs []extraSection, s extraSection) []extraSection {
	for i := range secs {
		if secs[i].Name == s.Name {
			secs = append(secs[:i], secs[i+1:]...)
			break
		}
	}
	return append(secs, s)
}

// setFolder adds f to s, or replaces the folder of its key; a block given to
// base_path is its base path.
func setFolder(s *extraSection, f extraFolder) {
	switch f.Key {
	case "base_path":
		s.BasePath = strings.Join(f.Paths, "\n")
		return
	case "is_default":
		return
	}
	for i := range s.Folders {
		if s.Folders[i].Key == f.Key {
			s.Folders = append(s.Folders[:i], s.Folders[i+1:]...)
			break
		}
	}
	s.Folders = append(s.Folders, f)
}

// splitKey splits "key: value" at the first colon followed by a space or the
// line's end, outside quotes. The key may be quoted.
func splitKey(s string) (key, value string, err error) {
	var k string
	rest := s
	switch {
	case s[0] == '\'' || s[0] == '"':
		end := quotedEnd(s)
		if end < 0 {
			return "", "", errors.New("a quoted key isn't closed")
		}
		if k, err = scalar(s[:end]); err != nil {
			return "", "", err
		}
		rest = s[end:]
		if !strings.HasPrefix(rest, ":") {
			return "", "", errors.New("no colon after the key")
		}
		rest = rest[1:]
	default:
		if strings.ContainsRune("-?[]{},&*!|>%@`#", rune(s[0])) {
			return "", "", fmt.Errorf("%q isn't a key", s)
		}
		i := 0
		for {
			j := strings.IndexByte(s[i:], ':')
			if j < 0 {
				return "", "", fmt.Errorf("%q isn't a key: value line", s)
			}
			i += j
			if i+1 == len(s) || s[i+1] == ' ' || s[i+1] == '\t' {
				break
			}
			i++
		}
		k = strings.TrimRight(s[:i], " \t")
		rest = s[i+1:]
		if strings.Contains(k, " #") {
			return "", "", fmt.Errorf("%q isn't a key", k)
		}
	}
	if k == "" {
		return "", "", errors.New("an empty key")
	}
	if rest != "" && rest[0] != ' ' && rest[0] != '\t' {
		return "", "", errors.New("no space after the colon")
	}
	value = strings.TrimSpace(rest)
	if strings.HasPrefix(value, "#") {
		value = "" // a comment alone
	}
	return k, value, nil
}

// blockStart reports whether value is a block indicator, | with an optional
// chomping sign and comment; ok is false when value starts otherwise.
func blockStart(value string) (block, ok bool) {
	if !strings.HasPrefix(value, "|") {
		return false, false
	}
	rest := strings.TrimLeft(value[1:], "+-")
	if len(value)-len(rest) > 2 {
		return false, true
	}
	rest = strings.TrimSpace(rest)
	return rest == "" || strings.HasPrefix(rest, "#"), true
}

// quotedEnd is the index just after the quoted scalar s starts with, or -1.
func quotedEnd(s string) int {
	q := s[0]
	for i := 1; i < len(s); i++ {
		switch {
		case q == '"' && s[i] == '\\':
			i++
		case s[i] == q && q == '\'' && i+1 < len(s) && s[i+1] == '\'':
			i++
		case s[i] == q:
			return i + 1
		}
	}
	return -1
}

// scalar reads a value: empty (no paths), quoted, or plain with an optional
// trailing comment. Flow collections, anchors, tags, folded blocks and
// sequences are refused.
func scalar(v string) (string, error) {
	if v == "" || strings.HasPrefix(v, "#") {
		return "", nil
	}
	switch v[0] {
	case '\'', '"':
		end := quotedEnd(v)
		if end < 0 {
			return "", errors.New("a quoted value isn't closed")
		}
		if tail := strings.TrimSpace(v[end:]); tail != "" && !strings.HasPrefix(tail, "#") {
			return "", errors.New("text after a quoted value")
		}
		if v[0] == '\'' {
			return strings.ReplaceAll(v[1:end-1], "''", "'"), nil
		}
		return unescape(v[1 : end-1])
	case '|', '>', '[', '{', '&', '*', '!', '%', '@', '`', ']', '}', ',':
		return "", fmt.Errorf("%q is more YAML than these files use", v)
	}
	if v == "-" || strings.HasPrefix(v, "- ") || strings.HasPrefix(v, "? ") {
		return "", fmt.Errorf("%q is more YAML than these files use", v)
	}
	if i := strings.Index(v, " #"); i >= 0 {
		v = v[:i]
	}
	if i := strings.Index(v, "\t#"); i >= 0 {
		v = v[:i]
	}
	v = strings.TrimSpace(v)
	if strings.Contains(v, ": ") || strings.HasSuffix(v, ":") {
		return "", fmt.Errorf("%q holds a key", v)
	}
	return v, nil
}

// unescape reads a double-quoted value's escapes: the ones a path needs.
func unescape(s string) (string, error) {
	if !strings.ContainsRune(s, '\\') {
		return s, nil
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			continue
		}
		i++
		if i == len(s) {
			return "", errors.New("a value ends in a backslash")
		}
		switch s[i] {
		case '\\', '"', '/', ' ':
			b.WriteByte(s[i])
		case 't':
			b.WriteByte('\t')
		case 'n':
			b.WriteByte('\n')
		default:
			return "", fmt.Errorf(`"\%c" in a double-quoted value; write "\\" for a backslash`, s[i])
		}
	}
	return b.String(), nil
}

// extraFolderPath is a kind folder an extra paths file names.
type extraFolderPath struct {
	Section string
	Key     string
	Path    string // absolute and clean
}

// env says what %NAME% and ~ expand to.
type env struct {
	home   string
	lookup func(string) (string, bool)
}

func systemEnv() env {
	home, _ := os.UserHomeDir()
	return env{home: home, lookup: os.LookupEnv}
}

var percentVar = regexp.MustCompile(`%([A-Za-z0-9_()]+)%`)

// expand expands a leading ~ and each %NAME% that is set, as ComfyUI does a
// base_path; one that isn't set stays as written.
func (e env) expand(p string) string {
	if e.home != "" && (p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`)) {
		p = e.home + p[1:]
	}
	return percentVar.ReplaceAllStringFunc(p, func(m string) string {
		if v, ok := e.lookup(m[1 : len(m)-1]); ok {
			return v
		}
		return m
	})
}

// onDrive gives a Windows path rooted without a drive (\Models) the drive of
// the folder it is from, as ComfyUI's join does; elsewhere it is p.
func onDrive(p, from string) string {
	if runtime.GOOS == "windows" && len(p) > 0 && os.IsPathSeparator(p[0]) && filepath.VolumeName(p) == "" {
		return filepath.VolumeName(from) + p
	}
	return p
}

// onShare says whether p, an absolute path another app's file names, is one
// Windows reaches over the network or through a device: listing it would
// connect to the host the file names, as the person, so it is never read
// (security.md, "Other apps' settings"). Elsewhere no path names a host.
func onShare(p string) bool { return runtime.GOOS == "windows" && !onLetter(p) }

// onLetter says whether a Windows path starts with a drive's letter (C:\…,
// d:/…). An absolute one that doesn't is a share (\\host\share\…,
// //host/share/…) or a device path (\\?\…, \\.\…, \??\…), which can name
// one. A drive the person mapped to a share has a letter, and is theirs.
func onLetter(p string) bool { return len(p) >= 2 && p[1] == ':' }

// resolveExtra turns a file's sections into the folders they name. dir is
// the file's folder: a relative base_path is from it, and so is a relative path
// in a section with none. A relative path is used only when it stays inside
// the folder it is from, and a full one only on a drive of this PC
// (security.md, "Other apps' settings").
func resolveExtra(dir string, secs []extraSection, e env) (out []extraFolderPath, dropped []string) {
	for _, s := range secs {
		base, baseOK := dir, true
		if s.BasePath != "" {
			b := onDrive(filepath.FromSlash(e.expand(s.BasePath)), dir)
			if !filepath.IsAbs(b) {
				b = filepath.Join(dir, b)
				baseOK = safepath.Within(dir, b)
				if !baseOK {
					dropped = append(dropped, s.BasePath)
				}
			} else if onShare(b) {
				baseOK = false
				dropped = append(dropped, s.BasePath)
			}
			base = filepath.Clean(b)
		}
		for _, f := range s.Folders {
			for _, p := range f.Paths {
				p = strings.TrimSpace(p)
				if p == "" {
					continue
				}
				fp := onDrive(filepath.FromSlash(p), base)
				if filepath.IsAbs(fp) {
					if onShare(fp) {
						dropped = append(dropped, p)
						continue
					}
					out = append(out, extraFolderPath{s.Name, f.Key, filepath.Clean(fp)})
					continue
				}
				full := filepath.Join(base, fp)
				if !baseOK || !safepath.Within(base, full) {
					dropped = append(dropped, p)
					continue
				}
				out = append(out, extraFolderPath{s.Name, f.Key, full})
			}
		}
	}
	return out, dropped
}

// Snippet is the section that makes ComfyUI read the models in folder, to
// paste into extra_model_paths.yaml (spec § 9, "The snippet"): under ComfyUI's
// keys, folder's kind folders as they are spelled on disk, or profile's when
// it has none yet. label names the section.
func Snippet(label, folder string, profile layout.Profile) string {
	keys := map[layout.Kind]string{}
	for _, kf := range layout.Folders(layout.ComfyUI) {
		keys[kf.Kind] = kf.Folder
	}
	forge := map[layout.Kind]string{}
	for _, kf := range layout.Folders(layout.Forge) {
		forge[kf.Kind] = kf.Folder
	}
	byKind := map[layout.Kind][]string{}
	if entries, err := os.ReadDir(folder); err == nil {
		for _, e := range entries {
			if hidden(e.Name()) || !isDir(filepath.Join(folder, e.Name()), e) {
				continue
			}
			k, ok := layout.KindOfFolder(e.Name())
			if !ok || k == layout.Other {
				continue
			}
			byKind[k] = append(byKind[k], e.Name())
			// Forge's Stable-diffusion holds diffusion models too.
			if k == layout.Checkpoint && strings.EqualFold(e.Name(), forge[layout.DiffusionModel]) {
				byKind[layout.DiffusionModel] = append(byKind[layout.DiffusionModel], e.Name())
			}
		}
	}
	if len(byKind) == 0 {
		if profile != layout.Forge {
			profile = layout.ComfyUI
		}
		for _, kf := range layout.Folders(profile) {
			if kf.Kind != layout.Other {
				byKind[kf.Kind] = []string{kf.Folder}
			}
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s:\n    base_path: %s\n", sectionName(label, folder), yamlQuote(folder))
	for _, kf := range layout.Folders(layout.ComfyUI) {
		names := byKind[kf.Kind]
		switch {
		case len(names) == 1:
			fmt.Fprintf(&b, "    %s: %s\n", keys[kf.Kind], plainOrQuoted(names[0]))
		case len(names) > 1:
			fmt.Fprintf(&b, "    %s: |\n", keys[kf.Kind])
			for _, n := range names {
				fmt.Fprintf(&b, "        %s\n", n)
			}
		}
	}
	return b.String()
}

// sectionName makes a section's name from a library folder's label and
// path: model_grimoire_, the label's letters and digits in lower case, and 6
// hex of the folder, so two folders never share one (YAML keeps the last of
// two sections alike, and ComfyUI would read one folder).
func sectionName(label, folder string) string {
	var b strings.Builder
	b.WriteString("model_grimoire")
	under := true
	for _, r := range strings.ToLower(label) {
		if r < 128 && (r >= 'a' && r <= 'z' || r >= '0' && r <= '9') {
			if under {
				b.WriteByte('_')
			}
			b.WriteRune(r)
			under = false
		} else {
			under = true
		}
	}
	sum := sha256.Sum256([]byte(safepath.Fold(folder)))
	fmt.Fprintf(&b, "_%x", sum[:3])
	return b.String()
}

// yamlQuote single-quotes s, as a path's backslashes and colons need nothing
// more there.
func yamlQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// plainOrQuoted leaves a folder name plain when YAML reads it as written.
func plainOrQuoted(s string) string {
	if s == "" || strings.ContainsRune(`'"|>[]{}&*!%@#,?-: `+"`", rune(s[0])) ||
		strings.Contains(s, ": ") || strings.Contains(s, " #") || strings.HasSuffix(s, " ") || strings.HasSuffix(s, ":") {
		return yamlQuote(s)
	}
	return s
}
