package app

import (
	"strings"
	"sync"

	"github.com/doatech/modelgrimoire/internal/source"
)

// maxCopied is the most copied text read for a link: an address copied from
// a browser is far shorter, and anything longer is not a link to add.
const maxCopied = 4096

// copiedLink is the link to offer from what was copied (docs/spec.md, § 3
// "Inputs"): text that is one link and nothing more, to a service's model
// (Civitai, Hugging Face, ModelScope), and its service; "" when there is none.
// A bare "org/name" is left out: copied words read as one too often.
func copiedLink(text string) (link, service string) {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > maxCopied || strings.ContainsFunc(text, func(r rune) bool { return r <= ' ' }) || source.BareRepo(text) {
		return "", ""
	}
	// Find takes a link out of the text around it; the text must be the
	// link alone, a full stop after it aside.
	found := source.Find(text)
	if len(found) != 1 || found[0].Link != strings.TrimSuffix(text, ".") {
		return "", ""
	}
	switch f := found[0]; f.Service {
	case source.Civitai, source.HuggingFace, source.ModelScope:
		return f.Link, f.Service
	}
	return "", ""
}

// copiedOffer tells the page of a link copied while the window was at the
// back, once for each link in a row: copying it again, or bringing the
// window forward again, doesn't offer it twice.
type copiedOffer struct {
	on      func() bool // Settings › Downloads › Offer a link I copy
	publish func(event string, data any)

	mu   sync.Mutex
	last string
}

func (o *copiedOffer) copied(text string) {
	if !o.on() {
		return
	}
	link, service := copiedLink(text)
	if link == "" {
		return
	}
	o.mu.Lock()
	same := link == o.last
	o.last = link
	o.mu.Unlock()
	if !same {
		o.publish("clipboard.link", map[string]string{"url": link, "service": service})
	}
}
