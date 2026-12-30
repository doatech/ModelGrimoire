package secrets

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// maxLoginFile caps what is read of the login files: a token is ~40 bytes.
const maxLoginFile = 64 << 10

// HFLogin is the token `hf auth login` saved (docs/spec.md, § 5 "Tokens"),
// or "". The token file is looked for at $HF_TOKEN_PATH, $HF_HOME/token,
// $XDG_CACHE_HOME/huggingface/token, then ~/.cache/huggingface/token. A token
// whose entry in the stored_tokens file beside it has expired is skipped.
func HFLogin(getenv func(string) string, home string, now time.Time) string {
	var paths []string
	if p := getenv("HF_TOKEN_PATH"); p != "" {
		paths = append(paths, p)
	}
	if h := getenv("HF_HOME"); h != "" {
		paths = append(paths, filepath.Join(h, "token"))
	}
	if x := getenv("XDG_CACHE_HOME"); x != "" {
		paths = append(paths, filepath.Join(x, "huggingface", "token"))
	}
	if home != "" {
		paths = append(paths, filepath.Join(home, ".cache", "huggingface", "token"))
	}
	for _, p := range paths {
		b, err := readSmall(p)
		if err != nil {
			continue
		}
		token := strings.TrimSpace(strings.ReplaceAll(string(b), "\r", ""))
		if token == "" || strings.ContainsAny(token, "\n\t ") {
			continue
		}
		if expired(filepath.Join(filepath.Dir(p), "stored_tokens"), token, now) {
			return ""
		}
		return token
	}
	return ""
}

func readSmall(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxLoginFile))
}

// expired reads stored_tokens, an INI file with a section per saved token
// ("hf_token = …", and "expires_at = <unix seconds>" for one that expires),
// and says whether token's entry has expired. No file, or no entry, is not
// expired: a token saved by hand never is.
func expired(path, token string, now time.Time) bool {
	b, err := readSmall(path)
	if err != nil {
		return false
	}
	var cur map[string]string
	var sections []map[string]string
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case line == "" || line[0] == '#' || line[0] == ';':
		case line[0] == '[':
			cur = map[string]string{}
			sections = append(sections, cur)
		case cur != nil:
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				k, v, ok = strings.Cut(line, ":")
			}
			if ok {
				cur[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
			}
		}
	}
	for _, s := range sections {
		if s["hf_token"] != token {
			continue
		}
		at, err := strconv.ParseFloat(s["expires_at"], 64)
		return err == nil && at > 0 && !now.Before(time.Unix(int64(at), 0))
	}
	return false
}
