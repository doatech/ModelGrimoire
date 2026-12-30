package app

import (
	"cmp"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/doatech/modelgrimoire/internal/jobs"
	"github.com/doatech/modelgrimoire/internal/library"
	"github.com/doatech/modelgrimoire/internal/previews"
	"github.com/doatech/modelgrimoire/internal/queue"
	"github.com/doatech/modelgrimoire/internal/safepath"
	"github.com/doatech/modelgrimoire/internal/settings"
	"github.com/doatech/modelgrimoire/internal/sidecar"
	"github.com/doatech/modelgrimoire/internal/source"
)

// maxPreview caps the picture copied beside a model (docs/spec.md, § 6).
const maxPreview = 8 << 20

// besides writes the files beside a finished download (docs/spec.md, § 6
// "Files beside a model"): our record and the small shared files at once,
// in the queue's Finished hook, so a download that finishes as the app
// stops still has them; the sample picture and the library's model in a
// light background job, so a picture being fetched holds up neither the
// queue nor the person's own jobs. A model the job didn't make is found by
// the next scan, from the record.
type besides struct {
	runner   *jobs.Runner
	lib      *library.Library
	settings func() settings.Settings
	pictures *previews.Cache
	log      *slog.Logger
	// forget drops what the download kept of its resolved link, once the
	// files are written from it.
	forget func(ctx context.Context, id int64) error
}

// done writes the files for a download that finished, and starts the job.
func (b besides) done(d queue.Download) {
	if d.State != queue.Done || d.Dest == nil {
		return
	}
	// A repository's config file or readme comes with its model but is none:
	// a scan wouldn't list it, so it gets no record and isn't added, and
	// its download keeps nothing of its link to write one from.
	var size int64 // a finished download's is known
	if d.Size != nil {
		size = *d.Size
	}
	if !source.IsWeights(d.File, size) {
		if err := b.forget(context.Background(), d.ID); err != nil {
			b.log.Warn("couldn't forget a download's description", "id", d.ID, "err", err)
		}
		return
	}
	name := d.Title
	if name == "" {
		name = d.File
	}
	in := d.Info()
	ctx := context.Background() // written even while the app stops
	model, failed, err := b.writeLocal(ctx, d, in)
	if err != nil {
		b.log.Warn("couldn't write the files beside a download", "id", d.ID, "err", err)
		return
	}
	if model == "" {
		return // its library folder went meanwhile
	}
	_, err = b.runner.Add(ctx, jobs.Spec{Kind: "sidecars", Lane: jobs.Light, Title: "Writing the files beside " + name},
		func(ctx context.Context, _ *jobs.Task) error { return b.write(ctx, d, in, model, failed) })
	if err != nil {
		b.log.Warn("couldn't start writing the files beside a download", "id", d.ID, "err", err)
	}
}

// writeLocal writes our record and the shared files that need no request,
// from what the download kept of its resolved link, and answers the model's
// path ("" when its library folder is gone) and whether one failed. A file
// it can't write is logged, and the others go on.
func (b besides) writeLocal(ctx context.Context, d queue.Download, in queue.Info) (model string, failed bool, err error) {
	roots, err := b.lib.Roots(ctx)
	if err != nil {
		return "", false, err
	}
	var mirror []sidecar.Root
	for _, r := range roots {
		mirror = append(mirror, sidecar.Root{Label: r.Label, Path: r.Path, Main: r.Main})
		if r.ID == d.Dest.Root {
			dir, err := safepath.Join(r.Path, d.Dest.Path)
			if err != nil {
				return "", false, err
			}
			model = filepath.Join(dir, d.File)
		}
	}
	if model == "" {
		return "", false, nil
	}
	s := b.settings()
	dir, stem := filepath.Dir(model), sidecar.Stem(model)
	if s.Sidecars.Records {
		at := model + ".json"
		if s.Sidecars.RecordsFolder != "" {
			if at, err = sidecar.MirrorPath(s.Sidecars.RecordsFolder, mirror, model); err != nil {
				return "", false, err
			}
		}
		if _, err := sidecar.WriteRecord(at, record(d, in)); err != nil {
			b.log.Warn("couldn't write a record", "id", d.ID, "err", err)
			failed = true
		}
	}
	if s.Sidecars.CivitaiInfo && d.Source == source.Civitai && len(in.Raw) > 0 {
		if _, err := sidecar.WriteIfMissing(filepath.Join(dir, stem+".civitai.info"), in.Raw); err != nil {
			b.log.Warn("couldn't write a .civitai.info", "id", d.ID, "err", err)
			failed = true
		}
	}
	if s.Sidecars.TriggerText && len(in.About.Triggers) > 0 {
		if _, err := sidecar.WriteIfMissing(filepath.Join(dir, stem+".txt"), sidecar.TriggerText(in.About.Triggers)); err != nil {
			b.log.Warn("couldn't write the trigger words", "id", d.ID, "err", err)
			failed = true
		}
	}
	return model, failed, nil
}

// write is the job: the sample picture beside the model, then the model in
// the library. Once every file is written, the download forgets what it kept
// of its resolved link; one that failed, here or before, keeps it.
func (b besides) write(ctx context.Context, d queue.Download, in queue.Info, model string, failed bool) error {
	s := b.settings()
	if s.Sidecars.Preview && s.Pictures.FetchSamples {
		if err := b.preview(ctx, filepath.Dir(model), sidecar.Stem(model), in.About.Pictures); err != nil {
			b.log.Info("no preview beside a download", "id", d.ID, "err", err)
			failed = true
		}
	}
	// A model at once, with what the download knew, without waiting for a
	// scan; the files just written beside it say the same.
	a := in.About
	_, err := b.lib.AddDownloaded(ctx, library.Downloaded{Folder: library.Folder{Root: d.Dest.Root, Path: d.Dest.Path}, File: d.File,
		Identity: d.Identity(), Source: d.Source, Title: cmp.Or(a.ModelName, d.Title), Version: a.VersionName, Kind: in.Kind,
		KindFrom: in.Reading.From, Base: cmp.Or(a.Base, in.Base), SHA256: d.SHA256, Triggers: a.Triggers, Adult: a.Adult,
		Page: a.Page})
	if err != nil {
		b.log.Warn("couldn't add a download to the library", "id", d.ID, "err", err)
		failed = true
	}
	if !failed {
		if err := b.forget(ctx, d.ID); err != nil {
			b.log.Warn("couldn't forget a download's description", "id", d.ID, "err", err)
		}
	}
	return nil
}

// preview copies the first sample picture beside the model as
// <stem>.preview.<ext>, unless one is there already, by any extension.
func (b besides) preview(ctx context.Context, dir, stem string, pics []source.Picture) error {
	if entries, err := os.ReadDir(dir); err == nil {
		for _, e := range entries {
			if strings.HasPrefix(strings.ToLower(e.Name()), strings.ToLower(stem)+".preview.") {
				return nil
			}
		}
	}
	for _, p := range pics {
		if p.Type != "image" {
			continue
		}
		pic, err := b.pictures.Fetch(ctx, p.URL)
		if err != nil {
			return err
		}
		if pic.Size > maxPreview {
			return nil
		}
		f, _, err := b.pictures.Open(pic.Key)
		if err != nil {
			return err
		}
		data, err := io.ReadAll(io.LimitReader(f, maxPreview))
		f.Close()
		if err != nil {
			return err
		}
		_, err = sidecar.WriteIfMissing(filepath.Join(dir, stem+".preview"+pic.Ext), data)
		return err
	}
	return nil
}

// record is a download's record: what its service said, what it was placed
// as, and its hash. Its link is the one a finished download keeps, without
// the query that may sign it, on the revision its identity names.
func record(d queue.Download, in queue.Info) sidecar.Record {
	a := in.About
	r := sidecar.Record{
		Filename:     d.File,
		DownloadedAt: time.Now().Format("2006-01-02T15:04:05-0700"),
		Source: sidecar.Source{Provider: d.Source, URL: source.RecordLink(d.Link, d.Identity()), Page: a.Page, RepoID: a.Repo, Commit: a.Commit,
			ModelID: a.ModelID, VersionID: a.VersionID, ModelName: a.ModelName, VersionName: a.VersionName,
			PublishedAt: a.Published, About: a.Text},
		Integrity: sidecar.Integrity{SHA256: d.SHA256},
		Classification: sidecar.Classification{Category: in.Kind, Confidence: in.Reading.From, Reason: in.Reading.Reason,
			ServiceCalledIt: string(in.Reading.Service)},
		Usage: sidecar.Usage{BaseModel: a.Base, TriggerWords: a.Triggers, Precision: in.Precision, NSFW: a.Adult,
			SuggestedStrength: a.Strength, SuggestedSettings: a.Settings},
	}
	if d.Source == source.Civitai {
		var id struct{ File int64 }
		json.Unmarshal([]byte(d.Identity()), &id)
		r.Source.FileID = id.File // the version's other files are other models
	}
	if r.Source.ModelName == "" {
		r.Source.ModelName = d.Title
	}
	if r.Usage.BaseModel == "" {
		r.Usage.BaseModel = in.Base
	}
	if d.Size != nil {
		r.Integrity.Size = *d.Size
	}
	for _, p := range a.Pictures {
		r.Previews = append(r.Previews, sidecar.Preview{URL: p.URL, Type: p.Type, NSFW: p.Adult, Meta: p.Meta})
	}
	return r
}
