package app

import (
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/events"
	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/queue"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/source/direct"
	"github.com/doatech/modelgrimoire/internal/store"
)

// A download that ends adds an Activity entry, and a notification is offered
// (docs/spec.md, § 4).
func TestAnEndedDownloadIsTold(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	db, err := store.Open(t.Context(), filepath.Join(t.TempDir(), "grimoire.db"), log)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	hub := events.New("run")
	runner, err := jobs.New(t.Context(), db, hub, log)
	if err != nil {
		t.Fatal(err)
	}
	lib := library.New(db, hub, log, library.Options{})
	root, err := lib.AddRoot(t.Context(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var told []string
	ended := downloadEnded(runner, lib, log, func(title, text string) { told = append(told, title+": "+text) })

	size := int64(7086696038)
	ended(queue.Download{ID: 12, State: queue.Done, Title: "Aurora XL Base", File: "aurora.safetensors", Dest: &queue.Folder{Root: root.ID, Path: "checkpoints/SDXL"}, Size: &size, SHA256: "ab", Checked: true})
	ended(queue.Download{ID: 13, State: queue.Done, File: "moon.safetensors", Dest: &queue.Folder{Root: root.ID}, Note: "Already here: the same file was in the folder."})
	ended(queue.Download{ID: 14, State: queue.Failed, Title: "Glass LoRA", Error: &queue.Failure{Code: apperr.Code("gone"), Message: "The file is gone from the server."}})

	entries, err := runner.Activity(t.Context(), 0, 10)
	if err != nil || len(entries) != 3 {
		t.Fatalf("%d entries: %v", len(entries), err)
	}
	want := []struct {
		kind, text string
		id         int64
	}{
		{"download.failed", "Glass LoRA didn't download: The file is gone from the server.", 14},
		{"download.done", "moon.safetensors was already in " + root.Label + ".", 13},
		{"download.done", "Aurora XL Base downloaded to checkpoints / SDXL.", 12},
	}
	for i, w := range want {
		e := entries[i] // newest first
		if e.Kind != w.kind || e.Text != w.text || e.Ref["download"] != w.id {
			t.Errorf("entry %d: %+v, want %+v", i, e, w)
		}
	}
	// The notification as WinNotify draws it: the name and what came of it.
	// What the notifications say beyond the three entries: where it went
	// and nothing of how it was checked, a failure only its page helps, and
	// one whose reason says to retry already.
	_, _, _, line := endedNote(queue.Download{State: queue.Done, Title: "x", Dest: &queue.Folder{Path: "loras"}, SHA256: "computed"}, nil)
	if line != "In loras" {
		t.Errorf("no check words: %q", line)
	}
	// With several library folders, the library folder comes first.
	two := []library.Root{{ID: "r1", Label: "ComfyUI"}, {ID: "r2", Label: "Forge"}}
	_, _, _, line = endedNote(queue.Download{State: queue.Done, Title: "x", Dest: &queue.Folder{Root: "r1", Path: "loras/SDXL"}}, two)
	if line != "In ComfyUI › loras / SDXL" {
		t.Errorf("several library folders: %q", line)
	}
	_, _, _, line = endedNote(queue.Download{State: queue.Failed, Title: "x", Error: &queue.Failure{Code: source.CodeGated, Message: "Accept its terms."}}, nil)
	if line != "Accept its terms. Open the model's page from Downloads." {
		t.Errorf("gated: %q", line)
	}
	_, _, _, line = endedNote(queue.Download{State: queue.Failed, Title: "x", Error: &queue.Failure{Code: "hash_mismatch", Message: "It was kept aside. Retry downloads it again."}}, nil)
	if line != "It was kept aside. Retry downloads it again." {
		t.Errorf("a reason that says to retry: %q", line)
	}
	// A link that moved says both ways on, retry or add it again, once: its
	// own sentence says Retry, so nothing is added to it.
	for _, moved := range []string{direct.MovedIn, direct.MovedOut} {
		_, _, _, line = endedNote(queue.Download{State: queue.Failed, Title: "x", Error: &queue.Failure{Code: source.CodeAddAgain, Message: moved}}, nil)
		if line != moved {
			t.Errorf("a link that moved: %q", line)
		}
	}
	if len(told) != 3 || told[0] != "Aurora XL Base is downloaded: In checkpoints / SDXL, 6.6 GB" ||
		told[1] != "moon.safetensors was already here: In "+root.Label ||
		told[2] != "Glass LoRA failed: The file is gone from the server. Retry it in Downloads." {
		t.Errorf("told %q", told)
	}
}
