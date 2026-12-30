package source

import (
	"slices"
	"testing"

	"github.com/doatech/modelgrimoire/internal/apperr"
)

func TestQuantNamesTheQuantisation(t *testing.T) {
	for p, want := range map[string]string{
		"Qwen3-8B-Q4_K_M.gguf":                  "Q4_K_M",
		"qwen3-8b-q8_0.gguf":                    "Q8_0",
		"flux1-dev-Q5_K_S.gguf":                 "Q5_K_S",
		"UD-Q4_K_XL/model-00001-of-00002.gguf":  "Q4_K_XL",
		"model.IQ3_XS.gguf":                     "IQ3_XS",
		"wan2.2-t2v-a14b-BF16.gguf":             "BF16",
		"model-f16.gguf":                        "F16",
		"Q4_K_M/Qwen3-235B-00002-of-00003.gguf": "Q4_K_M",
		"Qwen3-8B.gguf":                         "",
		"Qwen3-8B-Q4_K_M.safetensors":           "",
		"llama-3.1-8b-instruct-Q4_0_4_4.gguf":   "Q4_0_4_4",
	} {
		if got := Quant(p); got != want {
			t.Errorf("Quant(%q) = %q, want %q", p, got, want)
		}
	}
}

func files(names ...string) []File {
	var out []File
	for i, n := range names {
		dir, name := "", n
		if j := lastSlash(n); j >= 0 {
			dir, name = n[:j], n[j+1:]
		}
		out = append(out, File{Dir: dir, Name: name, Size: int64(i+1) << 30})
	}
	return out
}

func lastSlash(s string) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == '/' {
			return i
		}
	}
	return -1
}

func picked(fs []File) []string {
	var out []string
	for _, f := range fs {
		if f.Picked {
			p := f.Name
			if f.Dir != "" {
				p = f.Dir + "/" + p
			}
			out = append(out, p)
		}
	}
	return out
}

func TestPickTicksWhatTheSpecSays(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files []File
		quant string
		want  []string
	}{
		{"GGUF: Q4_K_M first", files("README.md", "m-Q2_K.gguf", "m-Q4_K_S.gguf", "m-Q4_K_M.gguf", "m-Q8_0.gguf", "mmproj-F16.gguf"), "",
			[]string{"m-Q4_K_M.gguf"}},
		{"GGUF: then Q4_K_S", files("m-Q2_K.gguf", "m-Q4_K_S.gguf", "m-Q5_K_M.gguf"), "", []string{"m-Q4_K_S.gguf"}},
		{"GGUF: then Q5_K_M", files("m-Q2_K.gguf", "m-Q5_K_M.gguf", "m-Q4_0.gguf"), "", []string{"m-Q5_K_M.gguf"}},
		{"GGUF: then Q4_0", files("m-Q2_K.gguf", "m-Q4_0.gguf", "m-Q8_0.gguf"), "", []string{"m-Q4_0.gguf"}},
		{"GGUF: else the middle size", files("m-Q2_K.gguf", "m-Q3_K_M.gguf", "m-Q6_K.gguf", "m-Q8_0.gguf"), "", []string{"m-Q3_K_M.gguf"}},
		{"GGUF: shards of one quant", files("Q4_K_M/m-00001-of-00002.gguf", "Q4_K_M/m-00002-of-00002.gguf", "Q8_0/m-00001-of-00002.gguf",
			"Q8_0/m-00002-of-00002.gguf"), "", []string{"Q4_K_M/m-00001-of-00002.gguf", "Q4_K_M/m-00002-of-00002.gguf"}},
		{":QUANT", files("m-Q4_K_M.gguf", "m-Q8_0.gguf"), "q8_0", []string{"m-Q8_0.gguf"}},
		{"one model with its configs: everything", files(".gitattributes", "README.md", "config.json", "model.safetensors", "tokenizer/vocab.json"), "",
			[]string{"README.md", "config.json", "model.safetensors", "tokenizer/vocab.json"}},
		{"one sharded model", files("config.json", "model-00001-of-00002.safetensors", "model-00002-of-00002.safetensors",
			"model.safetensors.index.json"), "", []string{"config.json", "model-00001-of-00002.safetensors", "model-00002-of-00002.safetensors",
			"model.safetensors.index.json"}},
		{"a folder of one model", files("vae/config.json", "vae/diffusion_pytorch_model.safetensors"), "",
			[]string{"vae/config.json", "vae/diffusion_pytorch_model.safetensors"}},
		{"several models: nothing", files("README.md", "flux1-dev.safetensors", "ae.safetensors"), "", nil},
		{"one file", files("lora.safetensors"), "", []string{"lora.safetensors"}},
		{"a small .bin isn't a model", []File{{Name: "model.safetensors", Size: 1 << 30}, {Name: "training_args.bin", Size: 5000}}, "",
			[]string{"model.safetensors", "training_args.bin"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := Pick(tc.files, tc.quant); err != nil {
				t.Fatal(err)
			}
			if got := picked(tc.files); !slices.Equal(got, tc.want) {
				t.Fatalf("picked %q, want %q", got, tc.want)
			}
		})
	}
}

func TestAQuantThatIsntThereListsThoseThatAre(t *testing.T) {
	err := Pick(files("m-Q4_K_M.gguf", "m-Q8_0.gguf"), "Q3_K_S")
	if !apperr.Is(err, CodeNoQuant) || apperr.From(err).Message != "This repo has no Q3_K_S. It has Q4_K_M, Q8_0." {
		t.Fatalf("%v", err)
	}
	if err := Pick(files("model.safetensors"), "Q4_K_M"); !apperr.Is(err, CodeNoQuant) || !Final(err) {
		t.Fatalf("a quant in a repo without GGUF: %v", err)
	}
}

func TestPlainTextKeepsWordsNotMarkup(t *testing.T) {
	in := `<p>A <b>LoRA</b> for &quot;moonlit&quot; lakes.</p><p>Use <a href="https://civitai.com/models/1" target="_blank">the base</a>,` +
		` or <a href="javascript:alert(1)">this</a>.</p><script>alert(1)</script><ul><li>one</li><li>two</li></ul><img src=x onerror=alert(1)>` +
		`<p>3 &lt; 4 &amp;&amp; <i>done</i></p>`
	want := "A LoRA for \"moonlit\" lakes.\nUse the base (https://civitai.com/models/1), or this javascript:alert(1).\n\n• one\n• two\n3 < 4 && done"
	if got := PlainText(in); got != want {
		t.Fatalf("PlainText =\n%q\nwant\n%q", got, want)
	}
	if got := PlainText("<p>" + string(make([]byte, 100000)) + "</p>"); len(got) > maxText+4 {
		t.Fatalf("%d bytes kept", len(got))
	}
}
