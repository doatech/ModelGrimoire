package app

import (
	"context"
	"log/slog"
	"slices"
	"strings"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/httpx"
	"github.com/doatech/modelgrimoire/internal/polite"
	"github.com/doatech/modelgrimoire/internal/source"
	"github.com/doatech/modelgrimoire/internal/source/civitai"
	"github.com/doatech/modelgrimoire/internal/source/direct"
	"github.com/doatech/modelgrimoire/internal/source/huggingface"
	"github.com/doatech/modelgrimoire/internal/source/modelscope"

	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/queue"
)

// services are the services links are resolved by: api asks their APIs,
// files fetches bytes and follows redirects by hand, token gives a service's
// token in force, and civitaiSite the Civitai site in settings.
func services(api, files httpx.Doer, pacer *polite.Pacer, token func(service string) string, civitaiSite func() string) *source.Registry {
	return source.New(
		civitai.New(api, files, civitai.Options{Pacer: pacer, Site: civitaiSite, Token: func() string { return token(source.Civitai) }}),
		huggingface.New(api, files, huggingface.Options{Pacer: pacer, Token: func() string { return token(source.HuggingFace) }}),
		modelscope.New(api, files, modelscope.Options{Pacer: pacer}),
		direct.New(files, direct.Options{}),
	)
}

// endedNote is the Activity entry for a download that ended done, or failed
// for good (docs/spec.md, § 4): its kind, its sentence, and the title and
// line of a notification as WinNotify draws them ("Juggernaut XL v10 is
// downloaded", "In checkpoints / SDXL, 6.6 GB"). The notification says where
// the file went as the library writes a folder; how it was checked is the
// log's.
func endedNote(d queue.Download, roots []library.Root) (kind, text, title, line string) {
	name := d.Title
	if name == "" {
		name = d.File
	}
	if d.State == queue.Done {
		shown := folderWords(d.Dest, roots)
		if d.Note != "" {
			return "download.done", name + " was already in " + shown + ".", name + " was already here", "In " + shown
		}
		line := "In " + shown
		if d.Size != nil {
			line += ", " + queue.SizeText(*d.Size)
		}
		return "download.done", name + " downloaded to " + shown + ".", name + " is downloaded", line
	}
	why := "it failed."
	if d.Error != nil {
		why = d.Error.Message
	}
	// What to do next, unless the reason says it: only its service's page
	// helps one gated, in early access or paid.
	next := " Retry it in Downloads."
	if d.Error != nil && slices.Contains([]apperr.Code{source.CodeGated, source.CodeEarlyAccess, source.CodePaid}, d.Error.Code) {
		next = " Open the model's page from Downloads."
	} else if strings.Contains(why, "Retry") {
		next = ""
	}
	return "download.failed", name + " didn't download: " + why, name + " failed", why + next
}

// folderWords names a download's folder as the library writes folders on
// screen (docs/design.md, "Formats"): "loras / SDXL", the library folder
// first where there are several ("ComfyUI › loras / SDXL").
func folderWords(dest *queue.Folder, roots []library.Root) string {
	if dest == nil {
		return "its folder"
	}
	path := strings.Join(strings.FieldsFunc(dest.Path, func(r rune) bool { return r == '/' }), " / ")
	label := ""
	for _, r := range roots {
		if r.ID == dest.Root {
			label = r.Label
		}
	}
	switch {
	case label == "" && path == "":
		return "its folder"
	case label == "":
		return path
	case path == "":
		return label
	case len(roots) > 1:
		return label + " › " + path
	}
	return path
}

// downloadEnded is the queue's Finished hook: an Activity entry for the
// download, a notification through notify, which decides whether one shows,
// and then whatever more there is to do (the files beside it).
func downloadEnded(runner *jobs.Runner, lib *library.Library, log *slog.Logger, notify func(title, text string), then ...func(queue.Download)) func(queue.Download) {
	return func(d queue.Download) {
		defer func() {
			for _, fn := range then {
				fn(d)
			}
		}()
		ctx := context.Background() // the entry is kept even while the app stops
		roots, err := lib.Roots(ctx)
		if err != nil {
			log.Warn("couldn't read the library folders", "err", err)
		}
		kind, text, title, line := endedNote(d, roots)
		if _, err := runner.AddActivity(ctx, kind, text, jobs.Ref{"download": d.ID}); err != nil {
			log.Warn("couldn't add an activity entry", "err", err)
		}
		notify(title, line)
	}
}
