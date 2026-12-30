package transfer

import (
	"slices"
	"sync"
)

// Chunk sizes (docs/spec.md, § 4 "Chunks and connections").
const (
	minChunk = 8 << 20
	maxChunk = 64 << 20
	minSplit = 8 << 20 // a claimed chunk is split only with at least this much left
)

// chunkSize is the file size / 512, clamped to 8–64 MiB.
func chunkSize(size int64) int64 {
	return min(max(size/512, minChunk), maxChunk)
}

// chunk is a span [start, end) of the file. Bytes from start to start+done are
// written; a connection that owns it writes on from there.
type chunk struct {
	start, end int64
	done       int64 // bytes written from start
	pending    int64 // bytes being written by the owner, beyond done
	owner      int   // the connection writing it; 0 when free
}

func (c *chunk) left() int64 { return c.end - c.start - c.done }

// table is the chunk table: spans that tile the file, each free, claimed or
// done, guarded by one mutex (docs/architecture.md, "Downloads").
type table struct {
	mu      sync.Mutex
	chunks  []*chunk // in file order
	inOrder bool     // the file isn't sparse: take chunks in file order, never split far ahead
	splits  int
	step    int64 // the planned chunk size; splits make some smaller
}

func newTable(size int64, inOrder bool) *table {
	step := chunkSize(size)
	t := &table{inOrder: inOrder, step: step}
	for start := int64(0); start < size; start += step {
		t.chunks = append(t.chunks, &chunk{start: start, end: min(start+step, size)})
	}
	return t
}

// fromSpans rebuilds the table from a resume file's spans, cut again on the
// planned chunks' bounds, a chunk's done run and the rest of it one chunk
// again: the map shows the chunks it showed before the pause. A split the
// merged spans can't tell from one chunk (its second half not begun, or its
// first finished) is one again; its bytes are where they were either way.
func fromSpans(size int64, spans []span, inOrder bool) *table {
	step := chunkSize(size)
	t := &table{inOrder: inOrder, step: step}
	for _, s := range spans {
		for start := s.Start; start < s.End; {
			end := min((start/step+1)*step, s.End)
			if n := len(t.chunks); !s.Done && n > 0 {
				if p := t.chunks[n-1]; p.end == start && p.start/step == start/step && p.left() == 0 {
					p.end = end // the rest of a chunk begun
					start = end
					continue
				}
			}
			c := &chunk{start: start, end: end}
			if s.Done {
				c.done = end - start
			}
			t.chunks = append(t.chunks, c)
			start = end
		}
	}
	return t
}

// claim gives connection id the first free chunk with bytes left, or splits
// the claimed chunk with the most left at the middle of what remains. It
// returns nil when there is nothing left for another connection.
func (t *table) claim(id int) *chunk {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, c := range t.chunks {
		if c.owner == 0 && c.left() > 0 {
			c.owner = id
			return c
		}
	}
	if t.inOrder {
		return nil
	}
	var big *chunk
	for _, c := range t.chunks {
		if c.owner != 0 && (big == nil || c.left()-c.pending > big.left()-big.pending) {
			big = c
		}
	}
	if big == nil || big.left()-big.pending < minSplit {
		return nil
	}
	from := big.start + big.done + big.pending
	mid := from + (big.end-from)/2
	mid -= mid % (64 << 10) // keep writes aligned
	if mid <= from {
		return nil
	}
	c := &chunk{start: mid, end: big.end, owner: id}
	big.end = mid
	i := slices.Index(t.chunks, big)
	t.chunks = slices.Insert(t.chunks, i+1, c)
	t.splits++
	return c
}

// reserve says how many of n bytes, read for c at its write position, are
// still its own (a split may have moved its end), and marks them pending so a
// split meanwhile leaves them alone.
func (t *table) reserve(c *chunk, n int64) int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	n = min(n, c.left())
	c.pending = n
	return n
}

// commit marks n reserved bytes as written.
func (t *table) commit(c *chunk, n int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	c.done += n
	c.pending = 0
}

// release frees c for another connection, keeping what was written.
func (t *table) release(c *chunk) {
	t.mu.Lock()
	defer t.mu.Unlock()
	c.owner = 0
	c.pending = 0
}

// pos is where the owner of c writes next.
func (t *table) pos(c *chunk) (at, end int64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return c.start + c.done, c.end
}

// doneBytesOf is how much of c is written.
func (t *table) doneBytesOf(c *chunk) int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	return c.done
}

// doneBytes counts the bytes written.
func (t *table) doneBytes() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	var n int64
	for _, c := range t.chunks {
		n += c.done
	}
	return n
}

// prefix is how far from the start of the file every byte is written.
func (t *table) prefix() int64 {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, c := range t.chunks {
		if c.left() > 0 {
			return c.start + c.done
		}
	}
	if len(t.chunks) == 0 {
		return 0
	}
	return t.chunks[len(t.chunks)-1].end
}

// complete reports whether every byte is written.
func (t *table) complete() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, c := range t.chunks {
		if c.left() > 0 {
			return false
		}
	}
	return true
}

// spans are what the resume file holds: written and unwritten runs that tile
// the file, merged.
func (t *table) spans() []span {
	t.mu.Lock()
	defer t.mu.Unlock()
	var out []span
	add := func(start, end int64, done bool) {
		if start == end {
			return
		}
		if n := len(out); n > 0 && out[n-1].Done == done && out[n-1].End == start {
			out[n-1].End = end
			return
		}
		out = append(out, span{Start: start, End: end, Done: done})
	}
	for _, c := range t.chunks {
		add(c.start, c.start+c.done, true)
		add(c.start+c.done, c.end, false)
	}
	return out
}

// Chunk is one cell of the chunk map.
type Chunk struct {
	Start  int64 `json:"start"`
	End    int64 `json:"end"`
	Done   int64 `json:"done"`
	Active bool  `json:"active"`
}

func (t *table) snapshot() []Chunk {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]Chunk, len(t.chunks))
	for i, c := range t.chunks {
		out[i] = Chunk{Start: c.start, End: c.end, Done: c.done, Active: c.owner != 0}
	}
	return out
}
