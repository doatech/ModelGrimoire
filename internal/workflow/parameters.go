package workflow

import (
	"regexp"
	"slices"
	"strings"

	"github.com/doatech/modelgrimoire/internal/layout"
)

// Spec § 8, "What is read": A1111's and Forge's parameters.

// ReadParameters reads the models A1111's or Forge's parameters name: the
// checkpoint (Model, with Model hash, the start of its SHA256), the LoRAs of
// Lora hashes and of each <lora:name:weight> in the prompt, and the
// embeddings of TI hashes. A LoRA's or embedding's short hash is of its
// tensors, so only the checkpoint's is matched to the library; theirs are
// kept as Tensors, for Find.
func ReadParameters(text string) []Entry {
	if len(text) > MaxText {
		return nil
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	// The settings are on the last line that starts with Steps, else the last.
	last := -1
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.HasPrefix(strings.TrimSpace(lines[i]), "Steps:") {
			last = i
			break
		}
	}
	params := map[string]string{}
	prompt := lines
	if last >= 0 {
		params = settingsLine(lines[last])
		prompt = lines[:last]
	}
	// The prompt is what comes before Negative prompt.
	for i, l := range prompt {
		if strings.HasPrefix(l, "Negative prompt:") {
			prompt = prompt[:i]
			break
		}
	}

	c := newCollector()
	if name, hash := params["Model"], strings.ToLower(params["Model hash"]); name != "" || isShortHash(hash) {
		if name == "" {
			name = hash
		}
		if len(name) <= maxName {
			c.add(Entry{Name: name, Kind: layout.Checkpoint, Input: "Model"}, false)
			if isShortHash(hash) {
				c.list[len(c.list)-1].ShortHash = hash
			}
		}
	}
	for _, p := range pairs(params["Lora hashes"]) {
		c.add(Entry{Name: p.name, Kind: layout.LoRA, Input: "Lora hashes", Tensors: p.hash}, false)
	}
	for _, m := range loraTag.FindAllStringSubmatch(strings.Join(prompt, "\n"), 1000) {
		name := strings.TrimSpace(m[1])
		if name == "" || len(name) > maxName {
			continue
		}
		// Lora hashes name it without its folder; the tag says where it is.
		// Only a name of Lora hashes is taken so, and only once.
		if i := slices.IndexFunc(c.list, func(x Entry) bool {
			return x.Input == "Lora hashes" && !strings.ContainsAny(x.Name, `/\`) && Key(x.Name) == Key(Base(name))
		}); i >= 0 {
			c.byKey[Key(c.list[i].Name)] = slices.DeleteFunc(c.byKey[Key(c.list[i].Name)], func(j int) bool { return j == i })
			c.list[i].Name, c.list[i].Input = name, "prompt"
			c.byKey[Key(name)] = append(c.byKey[Key(name)], i)
			continue
		}
		c.add(Entry{Name: name, Kind: layout.LoRA, Input: "prompt"}, false)
	}
	for _, p := range pairs(params["TI hashes"]) {
		c.add(Entry{Name: p.name, Kind: layout.Embedding, Input: "TI hashes", Tensors: p.hash}, false)
	}
	return c.list
}

// loraTag is <lora:name:weight> or <lora:name>; the name may hold colons only
// before the weight.
var loraTag = regexp.MustCompile(`<lora:([^:<>]+)(?::[^<>]*)?>`)

// settingsLine reads "Key: value, Key: "quoted, value", …".
func settingsLine(line string) map[string]string {
	out := map[string]string{}
	s := line
	for s != "" {
		s = strings.TrimLeft(s, " ,")
		colon := strings.Index(s, ":")
		if colon <= 0 {
			break
		}
		key := strings.TrimSpace(s[:colon])
		s = strings.TrimLeft(s[colon+1:], " ")
		var value string
		if strings.HasPrefix(s, `"`) {
			end := 1
			for end < len(s) && s[end] != '"' {
				if s[end] == '\\' {
					end++
				}
				end++
			}
			if end >= len(s) {
				value, s = s[1:], ""
			} else {
				value, s = s[1:end], s[end+1:]
			}
			value = strings.ReplaceAll(value, `\"`, `"`)
		} else if i := strings.Index(s, ","); i >= 0 {
			value, s = s[:i], s[i+1:]
		} else {
			value, s = s, ""
		}
		if _, dup := out[key]; !dup {
			out[key] = strings.TrimSpace(value)
		}
	}
	return out
}

// pair is a name and its hash, of "name: hash"; the hash "" unless it is 12
// hex, as A1111 writes a tensors hash.
type pair struct{ name, hash string }

// pairs reads "name: hash, name: hash".
func pairs(v string) []pair {
	var out []pair
	for p := range strings.SplitSeq(v, ",") {
		name, hash, ok := strings.Cut(p, ":")
		if name = strings.TrimSpace(name); ok && name != "" && len(name) <= maxName {
			hash = strings.ToLower(strings.TrimSpace(hash))
			if len(hash) != 12 || strings.Trim(hash, "0123456789abcdef") != "" {
				hash = ""
			}
			out = append(out, pair{name, hash})
		}
	}
	return out
}

func isShortHash(h string) bool {
	if len(h) != 10 {
		return false
	}
	for _, r := range h {
		if !strings.ContainsRune("0123456789abcdef", r) {
			return false
		}
	}
	return true
}
