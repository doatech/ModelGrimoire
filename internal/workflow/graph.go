package workflow

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/doatech/modelgrimoire/internal/layout"
)

// Spec § 8, "What is read" and "What a workflow names".

// maxDepth is how deep a widget value's arrays and objects are walked.
const maxDepth = 64

// ReadWorkflow reads what a workflow (ComfyUI's graph as the editor saves it)
// names: each model file in its nodes' widgets, the models it and its nodes
// declare, the embeddings in its text, and the same in its subgraphs, each
// subgraph once. A node muted or bypassed, or inside a subgraph used only by
// nodes that are, is off.
func ReadWorkflow(b []byte) ([]Entry, error) {
	if len(b) > MaxText {
		return nil, &Refused{Why: "The workflow is larger than 8 MiB."}
	}
	doc, err := decodeDoc(b)
	if err != nil {
		return nil, &Refused{Why: "That isn't a workflow: its JSON can't be read."}
	}
	return readWorkflowDoc(doc, nil)
}

// decodeDoc decodes a workflow's or prompt's JSON, numbers kept as written
// (a seed of 20 digits stays whole in a fixed copy).
func decodeDoc(b []byte) (map[string]any, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var doc map[string]any
	if err := d.Decode(&doc); err != nil {
		return nil, err
	}
	if d.More() {
		return nil, errors.New("more after the JSON")
	}
	return doc, nil
}

// readWorkflowDoc reads a decoded workflow. With fix, each name collected is
// written in doc as fix answers for its entry: the fixed copy walks exactly
// as the reading does, so each value is fixed as the entry it was joined to.
func readWorkflowDoc(doc map[string]any, fix func(i int, name string) string) ([]Entry, error) {
	nodes, ok := doc["nodes"].([]any)
	if !ok {
		return nil, &Refused{Why: "That isn't a ComfyUI workflow: it has no nodes."}
	}
	subs := map[string][]any{}
	var order []string
	if err := collectSubgraphs(doc, subs, &order); err != nil {
		return nil, err
	}
	total := len(nodes)
	for _, ns := range subs {
		total += len(ns)
	}
	if total > MaxNodes {
		return nil, refusedf("The workflow has more than %s nodes.", thousands(MaxNodes))
	}

	// How deep each subgraph's own subgraphs go, and which are used by a node
	// that is on.
	height := map[string]int{}
	var measure func(id string, path []string) (int, error)
	measure = func(id string, path []string) (int, error) {
		if h, ok := height[id]; ok {
			return h, nil
		}
		if slices.Contains(path, id) {
			return 0, &Refused{Why: "The workflow has a subgraph that contains itself."}
		}
		h := 1
		for _, n := range subs[id] {
			if t := typeOf(n); subs[t] != nil {
				c, err := measure(t, append(path, id))
				if err != nil {
					return 0, err
				}
				h = max(h, c+1)
			}
		}
		if h > MaxNesting {
			return 0, refusedf("The workflow's subgraphs are nested more than %d levels deep.", MaxNesting)
		}
		height[id] = h
		return h, nil
	}
	on := map[string]bool{}
	var reach func(id string)
	reach = func(id string) {
		if on[id] {
			return
		}
		on[id] = true
		for _, n := range subs[id] {
			if t := typeOf(n); subs[t] != nil && !off(n) {
				reach(t)
			}
		}
	}
	for _, id := range order {
		if _, err := measure(id, nil); err != nil {
			return nil, err
		}
	}
	for _, n := range nodes {
		if t := typeOf(n); subs[t] != nil && !off(n) {
			reach(t)
		}
	}

	c := newCollector()
	c.fix = fix
	for _, n := range nodes {
		c.node(n, "", off(n))
	}
	for _, id := range order {
		for _, n := range subs[id] {
			c.node(n, id, !on[id] || off(n))
		}
	}
	if ms, ok := doc["models"].([]any); ok {
		for _, m := range ms {
			c.declare(m, "", "", false)
		}
	}
	return c.list, c.err
}

// collectSubgraphs gathers the subgraphs a workflow defines, and those its
// subgraphs define, in the order they are written.
func collectSubgraphs(doc map[string]any, subs map[string][]any, order *[]string) error {
	defs, _ := doc["definitions"].(map[string]any)
	list, _ := defs["subgraphs"].([]any)
	for _, s := range list {
		sg, _ := s.(map[string]any)
		id, _ := sg["id"].(string)
		if id == "" || subs[id] != nil {
			continue
		}
		if len(*order) >= MaxSubgraphs {
			return refusedf("The workflow has more than %d subgraphs.", MaxSubgraphs)
		}
		ns, _ := sg["nodes"].([]any)
		if ns == nil {
			ns = []any{}
		}
		subs[id] = ns
		*order = append(*order, id)
		if err := collectSubgraphs(sg, subs, order); err != nil {
			return err
		}
	}
	return nil
}

// ReadPrompt reads what a prompt (ComfyUI's graph as it was sent to run)
// names: each model file in its nodes' inputs, and the embeddings in its
// text. Nothing in it is off: bypassed nodes are gone from it.
func ReadPrompt(b []byte) ([]Entry, error) {
	if len(b) > MaxText {
		return nil, &Refused{Why: "The prompt is larger than 8 MiB."}
	}
	doc, err := decodeDoc(b)
	if err != nil {
		return nil, &Refused{Why: "That isn't a prompt: its JSON can't be read."}
	}
	return readPromptDoc(doc, nil)
}

// readPromptDoc reads a decoded prompt; fix is as readWorkflowDoc's.
func readPromptDoc(doc map[string]any, fix func(i int, name string) string) ([]Entry, error) {
	ids := make([]string, 0, len(doc))
	for id, v := range doc {
		if n, ok := v.(map[string]any); ok {
			if _, ok := n["class_type"].(string); ok {
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return nil, &Refused{Why: "That isn't a ComfyUI prompt: it has no nodes."}
	}
	if len(ids) > MaxNodes {
		return nil, refusedf("The prompt has more than %s nodes.", thousands(MaxNodes))
	}
	slices.SortFunc(ids, naturally)
	c := newCollector()
	c.fix = fix
	for _, id := range ids {
		n := doc[id].(map[string]any)
		t := n["class_type"].(string)
		ins, _ := n["inputs"].(map[string]any)
		names := make([]string, 0, len(ins))
		for k := range ins {
			names = append(names, k)
		}
		slices.Sort(names)
		for _, in := range names {
			ins[in] = walk(ins[in], in, 0, func(input, s string) string {
				s, _ = c.value(s, id, t, input, -1, false)
				return s
			})
		}
	}
	return c.list, c.err
}

// collector keeps one entry per file: a file named by several nodes is one
// entry, off only when every node naming it is. Two names alike are one file
// only when their kinds are alike, or one is unknown: a VAE and a ControlNet
// may share a file name in their own folders.
type collector struct {
	list     []Entry
	byKey    map[string][]int // Key(name) → its entries
	byBase   map[string][]int // Key(Base(name)) → its entries, in the list's order
	declared int              // the models declared so far
	err      error            // more entries, or models declared, than maxEntries
	// fix, when set, rewrites each name collected: given its entry, it
	// answers what to write (a fixed copy).
	fix func(i int, name string) string
}

// maxEntries is the most files a workflow may name: the text cap alone would
// let one node's widgets name hundreds of thousands. It may declare as many
// models and no more: each is looked up among the entries of its file name,
// so the two caps together bound the work, not only what is kept.
const maxEntries = 10_000

func newCollector() *collector {
	return &collector{byKey: map[string][]int{}, byBase: map[string][]int{}}
}

// tooMany refuses a file that names more files, or declares more models,
// than maxEntries, in the sentence that says which.
func (c *collector) tooMany(sentence string) {
	if c.err == nil {
		c.err = refusedf(sentence, thousands(maxEntries))
	}
}

// node collects a workflow node's names: its widgets' model files (the k-th
// one is its loader's k-th input), the embeddings in its text, and the models
// it declares.
func (c *collector) node(n any, sub string, isOff bool) {
	m, _ := n.(map[string]any)
	id := idOf(m["id"])
	if sub != "" {
		id = sub + ":" + id
	}
	t := typeOf(n)
	k := 0
	if v, ok := m["widgets_values"]; ok {
		m["widgets_values"] = walk(v, "", 0, func(input, s string) string {
			s, file := c.value(s, id, t, input, k, isOff)
			if file {
				k++
			}
			return s
		})
	}
	props, _ := m["properties"].(map[string]any)
	if ms, ok := props["models"].([]any); ok {
		for _, d := range ms {
			c.declare(d, id, t, isOff)
		}
	}
}

// value collects a string a node holds: a model file, or text naming
// embeddings. It answers the string, fixed when the collector fixes, and
// whether it is a model file.
func (c *collector) value(s, id, t, input string, k int, isOff bool) (string, bool) {
	if IsModelName(s) {
		in, kind := loaderKind(t, input, k)
		i := c.add(Entry{Name: s, Kind: kind, Node: id, Type: t, Input: in}, isOff)
		if c.fix != nil && i >= 0 {
			s = c.fix(i, s)
		}
		return s, true
	}
	n := 0
	fixed := embeddingRe.ReplaceAllStringFunc(s, func(m string) string {
		if n++; n > 100 {
			return m
		}
		name := strings.TrimRight(m[len("embedding:"):], ".")
		if name == "" || len(name) > maxName {
			return m
		}
		i := c.add(Entry{Name: name, Kind: layout.Embedding, Node: id, Type: t, Input: input}, isOff)
		if c.fix == nil || i < 0 {
			return m
		}
		return "embedding:" + c.fix(i, name) + m[len("embedding:")+len(name):]
	})
	return fixed, false
}

// embeddingRe finds an embedding named in a prompt's text: embedding:name,
// up to a space, a comma, a bracket or a weight's colon.
var embeddingRe = regexp.MustCompile(`embedding:([^\s,:()\[\]{}<>"'|]+)`)

// find is the entry name of kind is one with: the same name, and the same kind
// or either unknown; -1 for none.
func (c *collector) find(name string, kind layout.Kind) int {
	for _, i := range c.byKey[Key(name)] {
		if k := c.list[i].Kind; k == kind || k == "" || kind == "" {
			return i
		}
	}
	return -1
}

// add collects e, named by a node that is off or on, and answers its entry;
// -1 past maxEntries.
func (c *collector) add(e Entry, isOff bool) int {
	if i := c.find(e.Name, e.Kind); i >= 0 {
		x := &c.list[i]
		if x.Off && !isOff {
			// Its first node that is on says where it is used.
			x.Off, x.Node, x.Type, x.Input = false, e.Node, e.Type, e.Input
		}
		if x.Kind == "" {
			x.Kind = e.Kind
		}
		if x.Tensors == "" {
			x.Tensors = e.Tensors
		}
		return i
	}
	if len(c.list) >= maxEntries {
		c.tooMany("The file names more than %s files.")
		return -1
	}
	e.Off = isOff
	key, base := Key(e.Name), Key(Base(e.Name))
	c.byKey[key] = append(c.byKey[key], len(c.list))
	c.byBase[base] = append(c.byBase[base], len(c.list))
	c.list = append(c.list, e)
	return len(c.list) - 1
}

// declare collects a model a workflow (id "") or a node declares: {name,
// directory, url, hash, hash_type}. A file it names is one entry with it: the
// same name, or the same file name in another folder of a kind alike (in the
// same node, for a node's). Only a node switches an entry on: a model the
// workflow declares is used only where a node that is on names it.
func (c *collector) declare(d any, id, t string, isOff bool) {
	m, _ := d.(map[string]any)
	name, _ := m["name"].(string)
	if name == "" || len(name) > maxName || strings.ContainsAny(name, "\n\r\x00") {
		return
	}
	if c.declared++; c.declared > maxEntries {
		c.tooMany("The file declares more than %s models.")
		return
	}
	dir, _ := m["directory"].(string)
	if len(dir) > maxName {
		dir = ""
	}
	kind, known := layout.KindOfFolder(dir)
	if !known {
		kind = ""
	}
	i := c.find(name, kind)
	if i < 0 {
		for _, j := range c.byBase[Key(Base(name))] {
			if x := &c.list[j]; x.Kind != layout.Embedding && (kind == "" || x.Kind == "" || x.Kind == kind) && (id == "" || x.Node == id) {
				i = j
				break
			}
		}
	}
	if i < 0 {
		if i = c.add(Entry{Name: name, Kind: kind, Node: id, Type: t}, isOff); i < 0 {
			return
		}
	} else if id != "" && c.list[i].Off && !isOff {
		c.list[i].Off = false
	}
	x := &c.list[i]
	if k, known := layout.KindOfFolder(dir); known {
		x.Kind = k // the folder it declares comes before its loader
	}
	if dir != "" {
		x.Directory = dir
	}
	if u, _ := m["url"].(string); offerable(u) {
		x.URL = u
	}
	if h, _ := m["hash"].(string); isSHA256(h) {
		if ht, _ := m["hash_type"].(string); ht == "" || strings.EqualFold(ht, "sha256") {
			x.Hash = strings.ToLower(h)
		}
	}
	if c.fix != nil {
		m["name"] = c.fix(i, name)
	}
}

// offerable reports whether u is a link Add may be handed: http or https,
// with a host. It is offered, never followed (security.md).
func offerable(u string) bool {
	if u == "" || len(u) > 2048 {
		return false
	}
	p, err := url.Parse(u)
	return err == nil && (p.Scheme == "https" || p.Scheme == "http") && p.Host != "" && p.User == nil
}

func isSHA256(h string) bool {
	if len(h) != 64 {
		return false
	}
	for _, r := range h {
		if !strings.ContainsRune("0123456789abcdefABCDEF", r) {
			return false
		}
	}
	return true
}

// walk calls fn with each string in v and the name of the input it is under
// (an object's key, else the input it was given), in a fixed order, and puts
// what fn answers in its place. It answers v.
func walk(v any, input string, depth int, fn func(input, s string) string) any {
	if depth > maxDepth {
		return v
	}
	switch x := v.(type) {
	case string:
		return fn(input, x)
	case []any:
		for i, e := range x {
			x[i] = walk(e, input, depth+1, fn)
		}
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			x[k] = walk(x[k], k, depth+1, fn)
		}
	}
	return v
}

func typeOf(n any) string {
	m, _ := n.(map[string]any)
	t, _ := m["type"].(string)
	return t
}

// off reports whether a node is muted (mode 2, never) or bypassed (mode 4).
func off(n any) bool {
	m, _ := n.(map[string]any)
	mode, _ := m["mode"].(json.Number)
	return mode == "2" || mode == "4"
}

func idOf(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case json.Number:
		return x.String()
	}
	return ""
}

// naturally orders ids part by part (a subgraph's nodes are 6:1, 6:2:1), a
// part as a number where both are, so node 9 comes before 10; numbers come
// before other text. It is a total order, so the order never depends on the
// map's.
func naturally(a, b string) int {
	pa, pb := strings.Split(a, ":"), strings.Split(b, ":")
	for i := range min(len(pa), len(pb)) {
		x, errX := strconv.Atoi(pa[i])
		y, errY := strconv.Atoi(pb[i])
		var c int
		switch {
		case errX == nil && errY == nil:
			c = cmp.Compare(x, y)
		case errX == nil:
			c = -1
		case errY == nil:
			c = 1
		default:
			c = strings.Compare(pa[i], pb[i])
		}
		if c != 0 {
			return c
		}
	}
	return cmp.Or(cmp.Compare(len(pa), len(pb)), strings.Compare(a, b))
}

func thousands(n int) string {
	s := strconv.Itoa(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
