package transfer

import (
	"path/filepath"
	"slices"
	"testing"
)

const mib = 1 << 20

func TestChunkSizeIsAFiveHundredTwelfthClamped(t *testing.T) {
	for _, tc := range []struct{ size, want int64 }{
		{1, 8 * mib},
		{100 * mib, 8 * mib},
		{512 * 20 * mib, 20 * mib},
		{100 << 30, 64 * mib},
	} {
		if got := chunkSize(tc.size); got != tc.want {
			t.Errorf("chunkSize(%d) = %d, want %d", tc.size, got, tc.want)
		}
	}
}

func TestChunksTileTheFile(t *testing.T) {
	tb := newTable(20*mib+5, false)
	if len(tb.chunks) != 3 || tb.chunks[2].start != 16*mib || tb.chunks[2].end != 20*mib+5 {
		t.Fatalf("chunks %+v", tb.snapshot())
	}
	if got := tb.spans(); len(got) != 1 || got[0] != (span{0, 20*mib + 5, false}) {
		t.Fatalf("spans of a new table: %+v", got)
	}
}

func TestAFreeConnectionTakesTheFirstFreeChunkThenSplits(t *testing.T) {
	tb := newTable(32*mib, false) // 4 chunks of 8 MiB
	for id := 1; id <= 4; id++ {
		if c := tb.claim(id); c == nil || c.start != int64(id-1)*8*mib {
			t.Fatalf("connection %d claimed %+v", id, c)
		}
	}
	// None free: the one with most left is split at the middle of what's left.
	first := tb.chunks[0]
	n := tb.reserve(first, 2*mib)
	tb.commit(first, n)
	tb.chunks[1].done = 6 * mib
	if c := tb.claim(5); c == nil || c.start != 20*mib || c.end != 24*mib {
		t.Fatalf("split claimed %+v, want [20, 24) MiB of the third chunk", c)
	}
	if tb.chunks[2].end != 20*mib || tb.splits != 1 {
		t.Fatalf("the split chunk now ends at %d", tb.chunks[2].end)
	}
	// Less than 8 MiB left anywhere: no split.
	for _, c := range tb.chunks {
		c.done = max(c.end-c.start-4*mib, 0)
	}
	if c := tb.claim(6); c != nil {
		t.Fatalf("claimed %+v with too little left to split", c)
	}
}

func TestASplitLeavesBytesBeingWrittenAlone(t *testing.T) {
	tb := newTable(16*mib, false) // 2 chunks
	a, _ := tb.claim(1), tb.claim(2)
	// Connection 1 has read 1 MiB and is about to write it.
	if n := tb.reserve(a, mib); n != mib {
		t.Fatalf("reserved %d", n)
	}
	c := tb.claim(3)
	if c == nil || c.start < mib {
		t.Fatalf("a split took bytes being written: %+v", c)
	}
	tb.commit(a, mib)
	// And bytes read past a split end are not the old chunk's.
	at, end := tb.pos(a)
	if n := tb.reserve(a, 64*mib); n != end-at {
		t.Fatalf("reserved %d past the chunk's end %d", n, end)
	}
}

func TestInOrderTablesNeverSplit(t *testing.T) {
	tb := newTable(64*mib, true)
	for id := 1; id <= 8; id++ {
		tb.claim(id)
	}
	if c := tb.claim(9); c != nil {
		t.Fatalf("a file that can't be sparse split a chunk: %+v", c)
	}
}

func TestSpansMergeAndRebuild(t *testing.T) {
	tb := newTable(24*mib, false)
	tb.chunks[0].done = 8 * mib
	tb.chunks[1].done = 3 * mib
	want := []span{{0, 11 * mib, true}, {11 * mib, 24 * mib, false}}
	got := tb.spans()
	if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("spans %+v, want %+v", got, want)
	}
	re := fromSpans(24*mib, got, false)
	if re.doneBytes() != 11*mib || re.prefix() != 11*mib || re.complete() {
		t.Fatalf("rebuilt: done %d, prefix %d", re.doneBytes(), re.prefix())
	}
	if c := re.claim(1); c == nil || c.start+c.done != 11*mib {
		t.Fatalf("the first claim after a resume: %+v", c)
	}
}

func BenchmarkClaimAndSplit(b *testing.B) {
	for b.Loop() {
		tb := newTable(32<<30, false)
		for id := 1; id <= 64; id++ {
			tb.claim(id)
		}
		for _, c := range tb.chunks {
			c.done = c.end - c.start
		}
		tb.chunks[len(tb.chunks)-1].done = 0
		for id := 65; id <= 70; id++ {
			tb.claim(id)
		}
	}
}

// A paused download's map is its resume file's runs cut again on the planned
// chunks' bounds, as the transfer resuming from it cuts them; a resume file
// that isn't one of the download's size, or whose runs don't tile it, gives
// nothing (its numbers would bound the work).
func TestAResumeFileIsReadAsThePlannedChunks(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.safetensors")
	spans := []span{{0, 11 * mib, true}, {11 * mib, 24 * mib, false}}
	if err := writeResume(ResumePath(path), resume{Format: resumeFormat, Size: 24 * mib, Spans: spans}); err != nil {
		t.Fatal(err)
	}
	got, size := ReadPlan(path, 24*mib)
	want := []Chunk{{Start: 0, End: 8 * mib, Done: 8 * mib}, {Start: 8 * mib, End: 16 * mib, Done: 3 * mib}, {Start: 16 * mib, End: 24 * mib}}
	if size != 8*mib || !slices.Equal(got, want) {
		t.Fatalf("%d × %d: %+v", len(got), size, got)
	}
	// A chunk split for a slow connection stays two.
	split := []span{{0, 2 * mib, true}, {2 * mib, 5 * mib, false}, {5 * mib, 6 * mib, true}, {6 * mib, 24 * mib, false}}
	if err := writeResume(ResumePath(path), resume{Format: resumeFormat, Size: 24 * mib, Spans: split}); err != nil {
		t.Fatal(err)
	}
	got, _ = ReadPlan(path, 24*mib)
	want = []Chunk{{Start: 0, End: 5 * mib, Done: 2 * mib}, {Start: 5 * mib, End: 8 * mib, Done: 1 * mib}, {Start: 8 * mib, End: 16 * mib}, {Start: 16 * mib, End: 24 * mib}}
	if !slices.Equal(got, want) {
		t.Fatalf("split: %+v", got)
	}
	if got, size := ReadPlan(path, 1<<50); got != nil || size != 0 {
		t.Fatalf("another size: %+v %d", got, size)
	}
	for _, bad := range [][]span{{{0, 11 * mib, true}}, {{0, 11 * mib, true}, {12 * mib, 24 * mib, false}}, {{0, 1 << 50, false}}} {
		if err := writeResume(ResumePath(path), resume{Format: resumeFormat, Size: 24 * mib, Spans: bad}); err != nil {
			t.Fatal(err)
		}
		if got, size := ReadPlan(path, 24*mib); got != nil || size != 0 {
			t.Errorf("%+v: %+v %d", bad, got, size)
		}
	}
	if got, size := ReadPlan(filepath.Join(t.TempDir(), "none"), 24*mib); got != nil || size != 0 {
		t.Fatalf("no resume file: %+v %d", got, size)
	}
	// A size over MaxSize has no plan, whatever a resume file says of it:
	// its chunks would be made in proportion to it.
	if err := writeResume(ResumePath(path), resume{Format: resumeFormat, Size: MaxSize + 1, Spans: []span{{0, MaxSize + 1, false}}}); err != nil {
		t.Fatal(err)
	}
	if got, size := ReadPlan(path, MaxSize+1); got != nil || size != 0 {
		t.Fatalf("a resume file of a size over MaxSize: %d chunks of %d", len(got), size)
	}
	if got, size := DonePlan(MaxSize + 1); got != nil || size != 0 {
		t.Fatalf("a finished file of a size over MaxSize: %d chunks of %d", len(got), size)
	}
}
