package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode"
)

// tool is one tool as tools/list lists it, and what runs it.
type tool struct {
	Name        string         `json:"name"`
	Title       string         `json:"title"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations map[string]any `json:"annotations"`
	run         func(ctx context.Context, api API, args json.RawMessage) (any, error)
}

func toolNamed(name string) (tool, bool) {
	for _, t := range tools {
		if t.Name == name {
			return t, true
		}
	}
	return tool{}, false
}

// Limits on what an assistant asks for, the app's own where it has one.
const (
	maxLimit    = 100
	maxProposed = 20
	maxLinkLen  = 4096
	maxSearch   = 200
)

// object is an input schema: properties, the required ones, nothing else.
func object(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

var (
	reads = map[string]any{"readOnlyHint": true, "destructiveHint": false, "openWorldHint": false}
	asks  = map[string]any{"readOnlyHint": true, "destructiveHint": false, "openWorldHint": true}
)

// modelKeys are what a model's row tells an assistant (offloaded: missing as
// the person freed its space, its source still having it); the rest of the list
// shape is for drawing it.
var modelKeys = []string{"id", "name", "file", "folder", "kind", "base", "version", "precision", "size",
	"source", "state", "offloaded", "status", "favourite", "newer"}

var tools = []tool{
	{
		Name:  "search_library",
		Title: "Search the library",
		Description: "Find models in the person's library with Model Grimoire's query language: plain words match " +
			"names, and filters narrow them, such as kind:lora, base:\"SDXL 1.0\", state:missing, source:civitai, " +
			"size:>2GB, added:<30d, collection:Favourites, sort:-size. The filters are kind, base, path, root, " +
			"state, source, format, prec, size, dim, used, added, unused, collection, is, has, hash and sort. " +
			"An empty query lists the newest. Answers how many match and the first of them, each with its id.",
		InputSchema: object(map[string]any{
			"query": map[string]any{"type": "string", "description": "The query, as typed in the library's search box."},
			"limit": map[string]any{"type": "integer", "minimum": 1, "maximum": maxLimit, "description": "How many models to answer (20 when left out)."},
		}),
		Annotations: reads,
		run:         searchLibrary,
	},
	{
		Name:  "get_model",
		Title: "Read a model",
		Description: "Everything the library knows of one model, by the id search_library gives: its file and " +
			"folder, kind and base model, header facts, trigger words, the person's note, its service page " +
			"and suggested settings, and whether a newer version is out.",
		InputSchema: object(map[string]any{
			"id": map[string]any{"type": "integer", "description": "The model's id."},
		}, "id"),
		Annotations: reads,
		run:         getModel,
	},
	{
		Name:  "check_workflow",
		Title: "Check a workflow's models",
		Description: "Read a ComfyUI workflow or API prompt (its JSON text) and say, for each model it names, " +
			"whether the library has it (and where), whether the workflow gives a link for it, or whether it " +
			"is missing. With find_online, the missing ones are looked up on Civitai and Hugging Face by hash " +
			"and name, which takes longer.",
		InputSchema: object(map[string]any{
			"workflow":    map[string]any{"type": "string", "description": "The workflow's or prompt's JSON text."},
			"find_online": map[string]any{"type": "boolean", "description": "Look the missing models up online (false when left out)."},
		}, "workflow"),
		Annotations: asks,
		run:         checkWorkflow,
	},
	{
		Name:  "search_online",
		Title: "Search Civitai or Hugging Face",
		Description: "Search one service for models by words: the most downloaded first, at most 20, each with " +
			"its page's link, which propose_downloads takes.",
		InputSchema: object(map[string]any{
			"service": map[string]any{"type": "string", "enum": []string{"civitai", "huggingface"}},
			"text":    map[string]any{"type": "string", "description": "The words to search for.", "maxLength": maxSearch},
		}, "service", "text"),
		Annotations: asks,
		run:         searchOnline,
	},
	{
		Name:  "propose_downloads",
		Title: "Propose downloads",
		Description: "Put links to models in Model Grimoire's add box, for the person to look up and download: " +
			"nothing is looked up or downloaded until they choose to. Take links from search_online, " +
			"check_workflow or the person: Civitai, Hugging Face or ModelScope pages or files, or a file's " +
			"https link. Check search_library first, so the person isn't offered what they have.",
		InputSchema: object(map[string]any{
			"links": map[string]any{"type": "array", "minItems": 1, "maxItems": maxProposed,
				"items": map[string]any{"type": "string", "maxLength": maxLinkLen}},
		}, "links"),
		Annotations: map[string]any{"readOnlyHint": false, "destructiveHint": false, "idempotentHint": false, "openWorldHint": false},
		run:         proposeDownloads,
	},
}

// args reads a tool's arguments strictly: an unknown or mistyped one says
// which, so the assistant can send them again.
func args(raw json.RawMessage, v any) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return sayf("The arguments couldn't be read: %v.", strings.TrimPrefix(err.Error(), "json: "))
	}
	return nil
}

func searchLibrary(ctx context.Context, api API, raw json.RawMessage) (any, error) {
	var a struct {
		Query string `json:"query"`
		Limit *int   `json:"limit"`
	}
	if err := args(raw, &a); err != nil {
		return nil, err
	}
	limit := 20
	if a.Limit != nil {
		limit = *a.Limit
	}
	if limit < 1 || limit > maxLimit {
		return nil, sayf("limit is 1 to %d.", maxLimit)
	}
	var w struct {
		Total int              `json:"total"`
		Size  int64            `json:"size"`
		Items []map[string]any `json:"items"`
	}
	q := url.Values{"q": {a.Query}, "limit": {fmt.Sprint(limit)}}
	if err := api.Do(ctx, "GET", "/api/models?"+q.Encode(), nil, &w); err != nil {
		return nil, err
	}
	models := make([]map[string]any, len(w.Items))
	for i, m := range w.Items {
		models[i] = pick(m, modelKeys...)
	}
	return map[string]any{"total": w.Total, "bytes": w.Size, "models": models}, nil
}

func getModel(ctx context.Context, api API, raw json.RawMessage) (any, error) {
	var a struct {
		ID *int64 `json:"id"`
	}
	if err := args(raw, &a); err != nil {
		return nil, err
	}
	if a.ID == nil {
		return nil, sayf("id is needed: search_library gives each model's.")
	}
	var m map[string]any
	if err := api.Do(ctx, "GET", fmt.Sprintf("/api/models/%d", *a.ID), nil, &m); err != nil {
		return nil, err
	}
	out := pick(m, slices.Concat(modelKeys, []string{"path", "title", "format", "parameters", "training", "triggers", "note",
		"mark", "used", "lastUsed", "strength", "update", "sha256", "shards"})...)
	if svc, ok := m["service"].(map[string]any); ok {
		out["service"] = pick(svc, "page", "about", "published", "settings", "repo")
	}
	return out, nil
}

func checkWorkflow(ctx context.Context, api API, raw json.RawMessage) (any, error) {
	var a struct {
		Workflow string `json:"workflow"`
		Find     bool   `json:"find_online"`
	}
	if err := args(raw, &a); err != nil {
		return nil, err
	}
	if strings.TrimSpace(a.Workflow) == "" {
		return nil, sayf("workflow is needed: the workflow's JSON text.")
	}
	path := "/api/workflows/needs"
	if a.Find {
		path = "/api/workflows/find"
	}
	var w struct {
		From  string           `json:"from"`
		Items []map[string]any `json:"items"`
	}
	if err := api.Do(ctx, "POST", path, map[string]string{"workflow": a.Workflow}, &w); err != nil {
		return nil, err
	}
	items := make([]map[string]any, len(w.Items))
	for i, it := range w.Items {
		items[i] = pick(it, "name", "kind", "node", "type", "off", "state", "url", "here", "found")
	}
	return map[string]any{"from": w.From, "models": items}, nil
}

func searchOnline(ctx context.Context, api API, raw json.RawMessage) (any, error) {
	var a struct {
		Service string `json:"service"`
		Text    string `json:"text"`
	}
	if err := args(raw, &a); err != nil {
		return nil, err
	}
	var out struct {
		Items []map[string]any `json:"items"`
	}
	if err := api.Do(ctx, "POST", "/api/search", a, &out); err != nil {
		return nil, err
	}
	for i, it := range out.Items {
		out.Items[i] = pick(it, "url", "title", "by", "kind", "base", "downloads", "likes", "adult")
	}
	return map[string]any{"models": out.Items}, nil
}

func proposeDownloads(ctx context.Context, api API, raw json.RawMessage) (any, error) {
	var a struct {
		Links []string `json:"links"`
	}
	if err := args(raw, &a); err != nil {
		return nil, err
	}
	if len(a.Links) == 0 || len(a.Links) > maxProposed {
		return nil, sayf("links is 1 to %d links.", maxProposed)
	}
	for i, l := range a.Links {
		l = strings.TrimSpace(l)
		if why := badLink(l); why != "" {
			return nil, sayf("Link %d %s Nothing was proposed.", i+1, why)
		}
		a.Links[i] = l
	}
	// Handed over as a second launch hands its link: held in the add box,
	// looked up only when the person asks, and never as a link they typed.
	if err := api.Do(ctx, "POST", "/api/app/open", map[string]string{"link": strings.Join(a.Links, "\n")}, nil); err != nil {
		return nil, err
	}
	n := "1 link waits"
	if len(a.Links) > 1 {
		n = fmt.Sprintf("%d links wait", len(a.Links))
	}
	return n + " in Model Grimoire's add box for the person to look up and download.", nil
}

// badLink says why l can't be proposed, "" when it can: one https link, no
// more. What it names is the app's to judge, as for a link pasted.
func badLink(l string) string {
	if len(l) > maxLinkLen {
		return "is too long."
	}
	if strings.IndexFunc(l, unicode.IsSpace) >= 0 {
		return "holds a space: give one link each."
	}
	u, err := url.Parse(l)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return "isn't an https:// link."
	}
	return ""
}

// said is an error in words for the assistant, who reads it as the tool's
// result.
type said string

func (s said) Error() string { return string(s) }

func sayf(format string, a ...any) error { return said(fmt.Sprintf(format, a...)) }

// pick copies the keys of m that are there.
func pick(m map[string]any, keys ...string) map[string]any {
	out := make(map[string]any, len(keys))
	for _, k := range keys {
		if v, ok := m[k]; ok {
			out[k] = v
		}
	}
	return out
}
