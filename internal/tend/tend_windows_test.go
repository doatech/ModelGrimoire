package tend

import (
	"os"
	"testing"

	"github.com/doatech/modelgrimoire/internal/jobs"
	"golang.org/x/sys/windows"
)

// openElsewhere opens a file as ComfyUI keeps a model it has loaded: without
// letting it be renamed or deleted meanwhile.
func openElsewhere(t *testing.T, path string) {
	t.Helper()
	p, _ := windows.UTF16PtrFromString(path)
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { windows.CloseHandle(h) })
}

// A file another app opened after the plan was made stays, and the step
// says why; the rest of the plan carries on.
func TestALeftoverOpenInAnotherAppStays(t *testing.T) {
	f := newFixture(t)
	f.root(t, "models")
	open := f.file(t, "models/loras/a.safetensors.part", "partial")
	free := f.file(t, "models/loras/b.safetensors.part", "partial")
	f.scan(t)
	plan, err := f.t.Plan(t.Context(), picks(f.list(t, Leftovers, ""), "delete"))
	if err != nil || len(plan.Steps) != 2 {
		t.Fatalf("plan %+v %v", plan, err)
	}
	release := f.hold(t)
	j, err := f.t.Apply(t.Context(), plan.Confirm)
	if err != nil {
		t.Fatal(err)
	}
	openElsewhere(t, open)
	release()
	job, text := f.waitJob(t, j)
	want := "Applied 1 of the plan's 2 steps, freeing 7 B. 1 step was skipped: a.safetensors.part (it is open in another app, such as ComfyUI: close it there, then try again)."
	if job.State != jobs.Done || text != want {
		t.Fatalf("job %s, activity %q", job.State, text)
	}
	if _, err := os.Lstat(open); err != nil {
		t.Fatalf("the open file: %v", err)
	}
	if _, err := os.Lstat(free); err == nil {
		t.Fatal("the other file is still there")
	}
}
