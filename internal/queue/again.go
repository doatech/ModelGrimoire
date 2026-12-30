package queue

import (
	"context"
	"slices"

	"github.com/doatech/modelgrimoire/internal/apperr"
)

// Queueing for a job, which has no one to show an error to: what the person
// could be told is a why, read in Activity and in a plan's results as part of
// a sentence (apperr.Part), one line cut short (apperr.Said). An internal
// error stays an error.

// LookUp resolves a link as Resolve does, reading headers, for a job: the
// link is one the person didn't type (a model's identity, an export's link),
// so a direct link to their own network, or over plain HTTP, is refused. It answers why the
// link couldn't be looked up, "" when it was; a cancelled context answers
// its cause.
func (q *Queue) LookUp(ctx context.Context, link string) (Resolution, string, error) {
	res, err := q.Resolve(ctx, link, true)
	if err != nil {
		if ctx.Err() != nil {
			return Resolution{}, "", context.Cause(ctx)
		}
		return Resolution{}, apperr.Part(apperr.Said(apperr.From(err).Message)), nil
	}
	return res, "", nil
}

// TryAdd queues a file of a kept resolution as AddResolved does. It answers
// why it wasn't queued, "" when it was.
func (q *Queue) TryAdd(ctx context.Context, id string, p Pick) (string, error) {
	if _, err := q.AddResolved(ctx, id, p); err != nil {
		if apperr.From(err).Code == apperr.Internal {
			return "", err
		}
		return apperr.Part(apperr.Said(apperr.From(err).Message)), nil
	}
	return "", nil
}

// AddAgain queues the file an identity names from the link that fetches it,
// to a folder under a name: a model's file, to be the model again. It
// answers why it wasn't queued, "" when it was. Only the file with that
// identity is taken: a source's only file under another identity is another
// file.
func (q *Queue) AddAgain(ctx context.Context, link, identity string, dest Folder, name string) (string, error) {
	return q.addAgain(ctx, link, identity, Pick{Dest: &dest, Name: name})
}

// AddBeside queues the file an identity names, as AddAgain finds it, to a
// folder under the file's own name, for a model that was there and that the
// file isn't (one linked by hand to its page): never under not, that
// model's name, so the download is a model of its own and the other stays
// as it is. It answers why it wasn't queued, "" when it was.
func (q *Queue) AddBeside(ctx context.Context, link, identity string, dest Folder, not string) (string, error) {
	return q.addAgain(ctx, link, identity, Pick{Dest: &dest, Avoid: not})
}

// addAgain queues the file of a link that has an identity, as p places it.
func (q *Queue) addAgain(ctx context.Context, link, identity string, p Pick) (string, error) {
	res, why, err := q.LookUp(ctx, link)
	if err != nil {
		return "", err
	}
	if why != "" {
		return "its source couldn't be looked up: " + why, nil
	}
	i := slices.IndexFunc(res.Files, func(f Placed) bool { return f.Identity == identity })
	if i < 0 {
		return "its source no longer has that file", nil
	}
	if f := res.Files[i]; f.Refused != nil {
		return "its source refused the file: " + apperr.Part(apperr.Said(f.Refused.Message)), nil
	}
	p.File = i
	return q.TryAdd(ctx, res.ID, p)
}
