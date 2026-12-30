package app

import (
	"strings"
	"testing"
)

func TestCopiedLinkIsOneServiceLinkAndNothingMore(t *testing.T) {
	for _, c := range []struct{ text, link, service string }{
		{"https://civitai.com/models/4384?modelVersionId=128713", "https://civitai.com/models/4384?modelVersionId=128713", "civitai"},
		{"  https://huggingface.co/stabilityai/sdxl-vae/blob/main/sdxl_vae.safetensors\r\n", "https://huggingface.co/stabilityai/sdxl-vae/blob/main/sdxl_vae.safetensors", "huggingface"},
		{"huggingface.co/stabilityai/sdxl-vae", "huggingface.co/stabilityai/sdxl-vae", "huggingface"},
		{"https://modelscope.cn/models/AI-ModelScope/stable-diffusion-xl-base-1.0", "https://modelscope.cn/models/AI-ModelScope/stable-diffusion-xl-base-1.0", "modelscope"},
		{"https://civitai.com/models/4384.", "https://civitai.com/models/4384", "civitai"}, // copied with the sentence's full stop
		// Not offered: words, a bare repo, a direct link, a service page that
		// names no model, two links, a link in a sentence, too much text.
		{"hello", "", ""},
		{"stabilityai/sdxl-vae", "", ""},
		{"https://example.com/model.safetensors", "", ""},
		{"https://civitai.com/images/123", "", ""},
		{"https://civitai.com/models/1\nhttps://civitai.com/models/2", "", ""},
		{"see https://civitai.com/models/4384", "", ""},
		// Text stuck to it, which Find would take the link out of.
		{"see:https://civitai.com/models/1", "", ""},
		{"abchttps://civitai.com/models/1", "", ""},
		{"(https://civitai.com/models/1)", "", ""},
		{`"https://civitai.com/models/1"`, "", ""},
		{"<https://civitai.com/models/1>", "", ""},
		{"https://civitai.com/models/1,", "", ""},
		{"https://civitai.com/models/1'x", "", ""},
		{"https://civitai.com/models/4384?x=" + strings.Repeat("a", maxCopied), "", ""},
		{"", "", ""},
	} {
		link, service := copiedLink(c.text)
		if link != c.link || service != c.service {
			t.Errorf("copiedLink(%.60q) = %q, %q; want %q, %q", c.text, link, service, c.link, c.service)
		}
	}
}

func TestACopiedLinkIsOfferedOnceInARowAndOnlyWhenOn(t *testing.T) {
	on := true
	var got []map[string]string
	o := &copiedOffer{on: func() bool { return on }, publish: func(event string, data any) {
		if event != "clipboard.link" {
			t.Errorf("event %q", event)
		}
		got = append(got, data.(map[string]string))
	}}
	a, b := "https://civitai.com/models/1", "https://civitai.com/models/2"
	o.copied(a)
	o.copied(a)       // the window brought forward again with the same link
	o.copied("words") // not a link: the last link stays the last
	o.copied(a)
	o.copied(b)
	o.copied(a)
	on = false
	o.copied(b)
	if len(got) != 3 || got[0]["url"] != a || got[1]["url"] != b || got[2]["url"] != a || got[0]["service"] != "civitai" {
		t.Errorf("offered %v; want %s, %s, %s", got, a, b, a)
	}
}
