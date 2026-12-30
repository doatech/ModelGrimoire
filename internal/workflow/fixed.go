package workflow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/doatech/modelgrimoire/internal/apperr"
	"github.com/doatech/modelgrimoire/internal/fsx"
	"github.com/doatech/modelgrimoire/internal/layout"
	"github.com/doatech/modelgrimoire/internal/queue"
)

// Spec § 8, "Fixed copies".

// Fixed is a fixed copy: the workflow, or a prompt read alone, with each name
// that is here written as ComfyUI lists it on this PC.
type Fixed struct {
	From string `json:"from"` // workflow or prompt
	JSON string `json:"json"`
}

// Fixed makes a fixed copy of what t holds: of its workflow, else of its
// prompt. Parameters give none.
func (s *Service) Fixed(ctx context.Context, t Texts) (Fixed, error) {
	return s.fixed(ctx, t, filepath.Separator)
}

func (s *Service) fixed(ctx context.Context, t Texts, sep byte) (Fixed, error) {
	var (
		from    string
		text    string
		entries []Entry
		err     error
	)
	switch {
	case t.Workflow != "":
		from, text = "workflow", t.Workflow
		entries, err = ReadWorkflow([]byte(t.Workflow))
	case t.Prompt != "":
		from, text = "prompt", t.Prompt
		entries, err = ReadPrompt([]byte(t.Prompt))
	case t.Parameters != "":
		return Fixed{}, &Refused{Why: "A1111 parameters contain no workflow, so there's no fixed copy to make."}
	default:
		return Fixed{}, &Refused{Why: "The file contains no ComfyUI workflow or prompt."}
	}
	if err != nil {
		return Fixed{}, err
	}
	needs, err := s.Match(ctx, entries)
	if err != nil {
		return Fixed{}, err
	}
	out, err := rewrite([]byte(text), from, needs, sep)
	if err != nil {
		return Fixed{}, err
	}
	return Fixed{From: from, JSON: string(out)}, nil
}

// Local is a model's name as ComfyUI lists it: its path inside its kind
// folder, with sep between folders (\ on Windows).
func Local(p Place, sep byte) string {
	return strings.ReplaceAll(inner(p.Path), "/", string(sep))
}

// listed is the place of a model here that ComfyUI lists: the first in a
// folder it reads, else the first (the main folder's).
func listed(n Need) Place {
	for _, p := range n.Here {
		if p.Reads {
			return p
		}
	}
	return n.Here[0]
}

// rewrite writes text again with each name that is here as its local name.
// It walks the text exactly as the reading did, so each widget value, input,
// declared name and embedding is written as the entry it was joined to; a
// missing name stays.
func rewrite(text []byte, from string, needs []Need, sep byte) ([]byte, error) {
	doc, err := decodeDoc(text)
	if err != nil {
		return nil, &Refused{Why: "The workflow's JSON can't be read."}
	}
	fix := func(i int, name string) string {
		if i >= len(needs) || needs[i].State != "here" {
			return name
		}
		l := Local(listed(needs[i]), sep)
		if needs[i].Kind == layout.Embedding && !IsModelName(name) {
			l = strings.TrimSuffix(l, filepath.Ext(l)) // named without its extension, it stays so
		}
		return l
	}
	if from == "prompt" {
		_, err = readPromptDoc(doc, fix)
	} else {
		_, err = readWorkflowDoc(doc, fix)
	}
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// SaveNew writes data at path, never over a file: a name taken gets the next
// free one, as downloads' names do (name-2.json, name-3.json, …). It writes a
// temporary file beside it first and renames it without replacing, so a file
// at the name is never half written. It answers the path written.
func SaveNew(path string, data []byte) (string, error) {
	p, err := fsx.WriteNew(filepath.Dir(path), queue.Names(filepath.Base(path), ""), data)
	if err != nil {
		return "", writeErr(err)
	}
	return p, nil
}

// CodeWriteFailed is a fixed copy that couldn't be written where the person
// chose: the folder's fault, not the workflow's.
const CodeWriteFailed apperr.Code = "write_failed"

// writeErr says why a fixed copy couldn't be written where the person chose,
// in words of ours: the error's own name our temporary file.
func writeErr(err error) error {
	why := "Choose another folder."
	switch {
	case errors.Is(err, fsx.ErrNamesTaken):
		why = "Every name for it is already taken there. Choose another folder."
	case errors.Is(err, fs.ErrPermission):
		why = "That folder can't be written to. Choose another."
	case errors.Is(err, fs.ErrNotExist):
		why = "That folder isn't there any more. Choose another."
	}
	return apperr.Wrap(err, CodeWriteFailed, "The fixed workflow couldn't be saved in that folder. "+why)
}
