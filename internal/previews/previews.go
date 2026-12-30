// Package previews fetches the sample pictures services show with a model,
// checks them, and keeps them in a cache folder for the page to load from our
// own origin (docs/spec.md, § 6 "Working with models"; docs/security.md,
// "Outside content").
//
// Pictures come only over HTTPS from the services' hosts (Allowed), through
// httpx.NewMedia's client, which checks every redirect hop against the same
// rule. A picture is at most 24 MiB, and is kept only when its first bytes
// say it is a picture or video a page can show; its name and the server's
// type are never trusted. Cached files are named by the SHA256 of their URL,
// so a URL is fetched once.
package previews

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/httpx"
)

// MaxSize caps a picture (docs/security.md, "The network"), fetched or
// found beside a model.
const MaxSize = 24 << 20

const (
	codeHostNotAllowed apperr.Code = "host_not_allowed"
	codeNotPicture     apperr.Code = "not_a_picture"
)

// domains are where the services keep their pictures: Civitai's on
// image.civitai.com, Hugging Face's on cdn-uploads.huggingface.co and *.hf.co,
// ModelScope's on resouces.modelscope.cn (spelt that way).
var domains = []string{"civitai.com", "civitai.red", "huggingface.co", "hf.co", "modelscope.cn", "modelscope.ai"}

// Allowed reports whether pictures may come from host: one of the services'
// domains or a name under one.
func Allowed(host string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	for _, d := range domains {
		if host == d || strings.HasSuffix(host, "."+d) {
			return true
		}
	}
	return false
}

// Options adjust a Cache.
type Options struct {
	Allowed func(host string) bool // where pictures may come from; nil for Allowed (tests allow 127.0.0.1)
}

// Cache fetches pictures into a folder and opens them by key.
type Cache struct {
	dir     string
	client  httpx.Doer // httpx.NewMedia's, given the same host rule
	allowed func(host string) bool
}

// New returns a cache in dir (the data folder's cache/previews), made when
// the first picture is kept.
func New(dir string, client httpx.Doer, opts Options) *Cache {
	if opts.Allowed == nil {
		opts.Allowed = Allowed
	}
	return &Cache{dir: dir, client: client, allowed: opts.Allowed}
}

// Picture is a cached picture.
type Picture struct {
	Key  string // the hex SHA256 of its URL; GET /api/previews/{key} serves it
	Type string // the MIME type its first bytes show: "image/webp", "video/mp4"
	Ext  string // the extension for that type: ".webp"
	Size int64
}

// Key is the cache key of a picture's URL.
func Key(rawURL string) string {
	sum := sha256.Sum256([]byte(rawURL))
	return hex.EncodeToString(sum[:])
}

// Fetch returns the picture at rawURL, from the cache when it is there and
// from its host otherwise.
func (c *Cache) Fetch(ctx context.Context, rawURL string) (Picture, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.User != nil || !c.allowed(u.Hostname()) {
		return Picture{}, apperr.New(codeHostNotAllowed, "Pictures are fetched only over HTTPS from Civitai, Hugging Face and ModelScope, and this picture's link isn't one of them.")
	}
	key := Key(rawURL)
	if p, err := c.find(key); err == nil {
		return p, nil
	}
	data, err := c.get(ctx, u)
	if err != nil {
		return Picture{}, err
	}
	typ, ext, ok := Sniff(data)
	if !ok {
		return Picture{}, apperr.New(codeNotPicture, "The link didn't return a picture or video that Model Grimoire can show.")
	}
	if err := os.MkdirAll(c.dir, 0o700); err != nil {
		return Picture{}, fmt.Errorf("making the previews folder: %w", err)
	}
	if err := fsx.WriteFileAtomic(filepath.Join(c.dir, key+ext), data, 0o600); err != nil {
		return Picture{}, fmt.Errorf("keeping a preview: %w", err)
	}
	return Picture{Key: key, Type: typ, Ext: ext, Size: int64(len(data))}, nil
}

// get reads the picture's bytes, at most MaxSize.
func (c *Cache) get(ctx context.Context, u *url.URL) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, apperr.New(codeHostNotAllowed, "That isn't a link Model Grimoire can fetch a picture from.")
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, failed(ctx, err)
	}
	defer resp.Body.Close()
	// The client checked each hop; this keeps a picture from anywhere else
	// out of the cache even if it was given another client.
	if !c.allowed(resp.Request.URL.Hostname()) {
		return nil, apperr.New(codeHostNotAllowed, "The picture's link redirected to a site Model Grimoire doesn't fetch pictures from.")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, apperr.New(apperr.ServiceError, fmt.Sprintf("The picture's server returned an unexpected response (HTTP %d).", resp.StatusCode))
	}
	data, err := io.ReadAll(httpx.LimitReader(resp.Body, MaxSize))
	if errors.Is(err, httpx.ErrTooLarge) {
		return nil, apperr.Wrap(err, apperr.TooLarge, "The picture is larger than 24 MiB, so it wasn't kept.")
	} else if err != nil {
		return nil, failed(ctx, err)
	}
	return data, nil
}

// failed turns a network error into what it means for people.
func failed(ctx context.Context, err error) error {
	var ne net.Error
	switch {
	case ctx.Err() != nil:
		return context.Cause(ctx)
	case errors.Is(err, httpx.ErrRedirect):
		return apperr.Wrap(err, apperr.ServiceError, "The picture's link redirects to an address Model Grimoire won't follow.")
	case errors.Is(err, httpx.ErrBlockedAddress):
		return apperr.Wrap(err, codeHostNotAllowed, "The picture's link leads to a private address, which Model Grimoire doesn't connect to.")
	case errors.As(err, &ne) && ne.Timeout():
		return apperr.Wrap(err, apperr.ServiceTimeout, "The picture's server took too long to answer. Try again later.")
	case httpx.Unreachable(err):
		return apperr.Wrap(err, apperr.Unreachable, "The picture's server can't be reached. Check the network.")
	}
	return apperr.Wrap(err, apperr.ServiceError, "The response from the picture's server couldn't be read.")
}

// Cached says whether the picture at rawURL is in the cache, and what it is.
func (c *Cache) Cached(rawURL string) (Picture, bool) {
	p, err := c.find(Key(rawURL))
	return p, err == nil
}

// Forget drops the picture at rawURL from the cache, where it is there: one
// its service no longer names (a model read again from another site).
func (c *Cache) Forget(rawURL string) error {
	key := Key(rawURL)
	for _, k := range kinds {
		if err := os.Remove(filepath.Join(c.dir, key+k.ext)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

// find looks for key's file under each extension a picture may have.
func (c *Cache) find(key string) (Picture, error) {
	for _, k := range kinds {
		info, err := os.Lstat(filepath.Join(c.dir, key+k.ext))
		if err == nil && info.Mode().IsRegular() {
			return Picture{Key: key, Type: k.typ, Ext: k.ext, Size: info.Size()}, nil
		} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return Picture{}, err
		}
	}
	return Picture{}, fs.ErrNotExist
}

// Open opens the cached picture named by key, with its type. The caller
// closes the file.
func (c *Cache) Open(key string) (*os.File, string, error) {
	if !validKey(key) {
		return nil, "", apperr.Invalidf("key", "That isn't a picture's key.")
	}
	p, err := c.find(key)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, "", apperr.New(apperr.NotFound, "That picture isn't in the cache.")
	} else if err != nil {
		return nil, "", err
	}
	f, err := fsx.OpenRead(filepath.Join(c.dir, key+p.Ext))
	if errors.Is(err, fs.ErrNotExist) { // removed since find
		return nil, "", apperr.New(apperr.NotFound, "That picture isn't in the cache.")
	} else if err != nil {
		return nil, "", err
	}
	return f, p.Type, nil
}

// validKey accepts only what Key makes: 64 lower-case hex digits, so a key
// can never name another file.
func validKey(key string) bool {
	if len(key) != sha256.Size*2 {
		return false
	}
	for _, r := range key {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}
