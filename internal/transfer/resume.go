package transfer

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"

	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/httpx"
)

// resumeFormat is the shape of <name>.part.json this build writes.
const resumeFormat = 2

// maxResume bounds what is read of a resume file: a few thousand spans.
const maxResume = 1 << 20

// resume is <name>.part.json (docs/spec.md, § 4 "Resume"). It never claims
// bytes that aren't on the disk: it is written only after the file is synced.
// It sits in a library folder, which other users may read, so it names the
// download's identity by its SHA256: a direct link's token stays out.
type resume struct {
	Format   int    `json:"format"`
	Identity string `json:"identity"` // identityHash of the identity
	Size     int64  `json:"size"`
	ETag     string `json:"etag"`
	SHA256   string `json:"sha256"`
	Spans    []span `json:"spans"`
}

// span is a run of the file, [Start, End), written or not. It is stored as
// [start, end, done].
type span struct {
	Start, End int64
	Done       bool
}

func (s span) MarshalJSON() ([]byte, error) {
	return []byte("[" + strconv.FormatInt(s.Start, 10) + "," + strconv.FormatInt(s.End, 10) + "," + strconv.FormatBool(s.Done) + "]"), nil
}

func (s *span) UnmarshalJSON(b []byte) error {
	var v [3]json.RawMessage
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	if err := json.Unmarshal(v[0], &s.Start); err != nil {
		return err
	}
	if err := json.Unmarshal(v[1], &s.End); err != nil {
		return err
	}
	return json.Unmarshal(v[2], &s.Done)
}

// unwritten are the spans of a file of size bytes with none of it written:
// what a resume file holds as its partial file is made. None for a file of
// no known size, which no download carries on from.
func unwritten(size int64) []span {
	if size <= 0 {
		return []span{}
	}
	return []span{{Start: 0, End: size}}
}

func writeResume(name string, r resume) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return fsx.WriteFileAtomic(name, b, 0o644)
}

// readResume reads a resume file; a missing one is (nil, nil).
func readResume(name string) (*resume, error) {
	f, err := fsx.OpenRead(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var r resume
	dec := json.NewDecoder(httpx.LimitReader(f, maxResume))
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("reading %s: %w", name, err)
	}
	return &r, nil
}

// fits requires evidence that the file hasn't changed at the same size.
func (r *resume) fits(spec Spec) bool {
	// Format 1 could record a cached hash, so it needs a matching strong tag.
	if r.Format == 1 {
		if !strongETag(r.ETag) || r.ETag != spec.ETag {
			return false
		}
	} else if r.Format != resumeFormat {
		return false
	}
	if r.Identity != identityHash(spec.Identity) || r.Size != spec.Size {
		return false
	}
	return validatorsMatch(r.ETag, spec.ETag, r.SHA256, spec.resumeHash()) && tiles(r.Spans, r.Size)
}

func (s Spec) resumeHash() string {
	if s.CachedHash {
		return ""
	}
	return s.SHA256
}

// A strong entity tag is a quoted sequence of etagc bytes (RFC 9110 §8.8.3).
func strongETag(tag string) bool {
	if len(tag) < 2 || tag[0] != '"' || tag[len(tag)-1] != '"' {
		return false
	}
	for i := 1; i < len(tag)-1; i++ {
		if c := tag[i]; c < 0x21 || c == '"' || c == 0x7f {
			return false
		}
	}
	return true
}

// At least one validator must be shared, and every shared validator must match.
func validatorsMatch(oldTag, newTag, oldHash, newHash string) bool {
	tagCompared := strongETag(oldTag) && strongETag(newTag)
	hashCompared := oldHash != "" && newHash != ""
	if !tagCompared && !hashCompared {
		return false
	}
	if tagCompared && oldTag != newTag {
		return false
	}
	return !hashCompared || strings.EqualFold(oldHash, newHash)
}

// tiles reports whether spans run end to end from 0 to size.
func tiles(spans []span, size int64) bool {
	var at int64
	for _, s := range spans {
		if s.Start != at || s.End <= s.Start {
			return false
		}
		at = s.End
	}
	return at == size
}

// identityHash names an identity without giving it away.
func identityHash(identity string) string {
	sum := sha256.Sum256([]byte(identity))
	return hex.EncodeToString(sum[:])
}

// Resumes checks identity for path selection. Run checks validators before reuse.
func Resumes(path, identity string) bool {
	r, err := readResume(ResumePath(path))
	return err == nil && r != nil && r.Identity == identityHash(identity)
}

// Carried is how many bytes Run would carry on with from the partial file of
// spec's download of known size: what its resume file says is done, when that
// fits and the file holds it; 0 when Run would start afresh, moving the file
// aside.
func Carried(spec Spec) int64 {
	r, err := readResume(ResumePath(spec.Path))
	if err != nil || r == nil || !r.fits(spec) {
		return 0
	}
	if fi, err := os.Stat(PartPath(spec.Path)); err != nil || !holds(fi.Size(), spec.Size, r.Spans) {
		return 0
	}
	var n int64
	for _, s := range r.Spans {
		if s.Done {
			n += s.End - s.Start
		}
	}
	return n
}

// ReadChunks reads the runs of a download that isn't running from its resume
// file, done or not; nil when there is none.
func ReadChunks(path string) []Chunk {
	r, err := readResume(ResumePath(path))
	if err != nil || r == nil {
		return nil
	}
	out := make([]Chunk, 0, len(r.Spans))
	for _, s := range r.Spans {
		c := Chunk{Start: s.Start, End: s.End}
		if s.Done {
			c.Done = s.End - s.Start
		}
		out = append(out, c)
	}
	return out
}

// ReadPlan reads the chunk map of a download of size bytes that isn't
// running, for the page's expanded row: its resume file's runs cut as the
// transfer that carries on from them cuts them, and the planned chunk size.
// Nothing when there is no resume file, or it isn't one of size bytes whose
// runs tile the file (it is outside content: its numbers bound the work),
// or size is over MaxSize, which no transfer carries on from.
func ReadPlan(path string, size int64) ([]Chunk, int64) {
	if size > MaxSize {
		return nil, 0
	}
	r, err := readResume(ResumePath(path))
	if err != nil || r == nil || r.Size != size || !tiles(r.Spans, size) {
		return nil, 0
	}
	t := fromSpans(size, r.Spans, false)
	return t.snapshot(), t.step
}

// DonePlan is the chunk map of a finished file of size bytes: its planned
// chunks, each done. Nothing is kept of how it came (its resume file is
// gone), and every byte of it is there. Nothing for a size over MaxSize,
// which no transfer finished.
func DonePlan(size int64) ([]Chunk, int64) {
	if size > MaxSize {
		return nil, 0
	}
	t := newTable(size, false)
	for _, c := range t.chunks {
		c.done = c.end - c.start
	}
	return t.snapshot(), t.step
}
