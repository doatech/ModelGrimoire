// Package settings holds the person's settings: their shape, defaults and
// rules, and the service that loads, checks and saves settings.json.
//
// Settings are plain values. The service hands out copies; a change goes
// through Update or Replace, which check it, save it atomically and tell the
// rest of the app. Secrets are not settings (see package secrets), and neither
// are the library folders: those live in the database with the models that
// refer to them, so a lost settings file can't orphan anything.
package settings

import (
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"slices"

	"github.com/doatech/modelgrimoire/internal/apperr"
)

// Version is the shape of settings.json this build writes.
const Version = 1

// Settings is everything in settings.json. Field names follow docs/spec.md,
// section 11; the JSON is what the API sends.
type Settings struct {
	Version    int        `json:"version"`
	Library    Library    `json:"library"`
	Downloads  Downloads  `json:"downloads"`
	Sidecars   Sidecars   `json:"sidecars"`
	Pictures   Pictures   `json:"pictures"`
	Accounts   Accounts   `json:"accounts"`
	Background Background `json:"background"`
}

// Library preferences. The folders themselves are in the database.
type Library struct {
	Layout         string `json:"layout"` // "comfyui" or "forge"
	BaseSubfolders bool   `json:"baseSubfolders"`
	MoveSidecars   bool   `json:"moveSidecars"`
}

// Downloads settings.
type Downloads struct {
	StartAtOnce bool              `json:"startAtOnce"`
	QueueTop    bool              `json:"queueTop"`
	FilesAtOnce int               `json:"filesAtOnce"`
	Connections int               `json:"connections"`
	DiskKinds   map[string]string `json:"diskKinds"`  // drive ("D:") → "ssd" or "hdd"; absent means detect
	SpeedLimit  int64             `json:"speedLimit"` // bytes per second; 0 means none
	Timed       Timed             `json:"timed"`
	AutoRetry   bool              `json:"autoRetry"`
	SlowFloor   int64             `json:"slowFloor"` // bytes per second
	CheckHashes bool              `json:"checkHashes"`
	Notify      bool              `json:"notify"`
	// PauseMetered holds the queue while Windows says the network is
	// metered (docs/spec.md, § 4 "Network"). Off unless the person turns
	// it on: Windows marks networks metered unasked.
	PauseMetered bool `json:"pauseMetered"`
	// OfferCopied offers a service's link copied while the window was at
	// the back (docs/spec.md, § 3 "Inputs").
	OfferCopied bool `json:"offerCopied"`
}

// Timed is a second speed limit in a daily window, or a window that downloads
// keep to.
type Timed struct {
	Mode  string `json:"mode"`  // "off", "limit" or "window"
	Start string `json:"start"` // "HH:MM", local time
	End   string `json:"end"`   // may be earlier than Start: the window crosses midnight
	Limit int64  `json:"limit"` // bytes per second, for "limit"
}

// Sidecars are the files beside a model.
type Sidecars struct {
	Records       bool   `json:"records"`
	RecordsFolder string `json:"recordsFolder"` // "" beside the model, else an absolute mirror folder
	CivitaiInfo   bool   `json:"civitaiInfo"`
	Preview       bool   `json:"preview"`
	TriggerText   bool   `json:"triggerText"`
}

// Pictures settings.
type Pictures struct {
	FetchSamples    bool     `json:"fetchSamples"`
	CoverAdult      bool     `json:"coverAdult"`
	OutputFolders   []string `json:"outputFolders"` // absolute, chosen through a folder dialog
	WorkflowsFolder string   `json:"workflowsFolder"`
}

// Accounts settings; the tokens themselves are in secrets.dat.
type Accounts struct {
	CivitaiSite string `json:"civitaiSite"` // "civitai.com" or "civitai.red"
}

// Background work.
type Background struct {
	CheckModelUpdates bool `json:"checkModelUpdates"` // every day
	IdentifyNew       bool `json:"identifyNew"`
	HardLinkDupes     bool `json:"hardLinkDupes"` // after each scan
	LeftoverDays      int  `json:"leftoverDays"`  // remove leftovers older than this; 0 never
	CheckAppUpdates   bool `json:"checkAppUpdates"`
}

// Limits from the spec.
const (
	MinFilesAtOnce, MaxFilesAtOnce = 1, 8
	MinConnections, MaxConnections = 1, 64
	MaxLeftoverDays                = 365
	// Speeds are bytes a second: far past any connection, and well inside the
	// number they are kept in.
	MaxSpeedLimit int64 = 100000 << 20  // 100000 MB/s
	MaxSlowFloor  int64 = 1000000 << 10 // 1000000 KB/s
)

// Defaults are the settings of a fresh install.
func Defaults() Settings {
	return Settings{
		Version: Version,
		Library: Library{
			Layout:         "comfyui",
			BaseSubfolders: true,
			MoveSidecars:   true,
		},
		Downloads: Downloads{
			StartAtOnce: true,
			FilesAtOnce: 2,
			Connections: 16,
			DiskKinds:   map[string]string{},
			Timed:       Timed{Mode: "off", Start: "01:00", End: "07:00"},
			AutoRetry:   true,
			SlowFloor:   64 << 10,
			CheckHashes: true,
			Notify:      true,
			OfferCopied: true,
		},
		Sidecars: Sidecars{Records: true, CivitaiInfo: true, Preview: true},
		Pictures: Pictures{FetchSamples: true, CoverAdult: true, OutputFolders: []string{}},
		Accounts: Accounts{CivitaiSite: "civitai.com"},
		Background: Background{
			CheckModelUpdates: true,
			CheckAppUpdates:   true,
		},
	}
}

// Clone returns a deep copy, so a caller can't change the service's settings.
func (s Settings) Clone() Settings {
	s.Downloads.DiskKinds = maps.Clone(s.Downloads.DiskKinds)
	s.Pictures.OutputFolders = slices.Clone(s.Pictures.OutputFolders)
	return s
}

var (
	clock = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)
	drive = regexp.MustCompile(`^[A-Z]:$`)
)

// A rule is one thing a setting must pass, written once: Check refuses a
// change that breaks it, and repair mends a file that does.
type rule struct {
	field string
	// wrong returns the sentence that refuses s, or "" when s passes.
	wrong func(s *Settings) string
	// mend makes s pass, from the defaults where the rule has no nearer
	// value. It must not break a rule before it: repair walks them once.
	mend func(s, def *Settings)
}

// is makes the wrong of a rule whose sentence doesn't depend on the value.
func is(bad func(*Settings) bool, format string, args ...any) func(*Settings) string {
	sentence := fmt.Sprintf(format, args...)
	return func(s *Settings) string {
		if bad(s) {
			return sentence
		}
		return ""
	}
}

func badDiskKind(k, v string) bool { return !drive.MatchString(k) || (v != "ssd" && v != "hdd") }
func badFolder(p string) bool      { return !filepath.IsAbs(p) }

func resetTimes(s, def *Settings) {
	s.Downloads.Timed.Start, s.Downloads.Timed.End = def.Downloads.Timed.Start, def.Downloads.Timed.End
}

// rules are in the order Check reports them. The times' rules come after the
// mode's, and the limit's last: each reads what the one before it mended.
var rules = []rule{
	{
		"library.layout",
		is(func(s *Settings) bool { return s.Library.Layout != "comfyui" && s.Library.Layout != "forge" },
			"The layout must be ComfyUI or Forge."),
		func(s, def *Settings) { s.Library.Layout = def.Library.Layout },
	},
	{
		"downloads.filesAtOnce",
		is(func(s *Settings) bool {
			return s.Downloads.FilesAtOnce < MinFilesAtOnce || s.Downloads.FilesAtOnce > MaxFilesAtOnce
		}, "Simultaneous downloads must be between %d and %d.", MinFilesAtOnce, MaxFilesAtOnce),
		func(s, def *Settings) {
			s.Downloads.FilesAtOnce = clamp(s.Downloads.FilesAtOnce, MinFilesAtOnce, MaxFilesAtOnce, def.Downloads.FilesAtOnce)
		},
	},
	{
		"downloads.connections",
		is(func(s *Settings) bool {
			return s.Downloads.Connections < MinConnections || s.Downloads.Connections > MaxConnections
		}, "Connections per file must be between %d and %d.", MinConnections, MaxConnections),
		func(s, def *Settings) {
			s.Downloads.Connections = clamp(s.Downloads.Connections, MinConnections, MaxConnections, def.Downloads.Connections)
		},
	},
	{
		"downloads.speedLimit",
		is(func(s *Settings) bool { return s.Downloads.SpeedLimit < 0 || s.Downloads.SpeedLimit > MaxSpeedLimit },
			"The speed limit must be between 0 and 100,000 MB/s."),
		func(s, _ *Settings) { s.Downloads.SpeedLimit = min(max(s.Downloads.SpeedLimit, 0), MaxSpeedLimit) },
	},
	{
		"downloads.slowFloor",
		is(func(s *Settings) bool { return s.Downloads.SlowFloor < 0 || s.Downloads.SlowFloor > MaxSlowFloor },
			"The minimum connection speed must be between 0 and 1,000,000 KB/s."),
		func(s, _ *Settings) { s.Downloads.SlowFloor = min(max(s.Downloads.SlowFloor, 0), MaxSlowFloor) },
	},
	{
		"downloads.timed.mode",
		is(func(s *Settings) bool {
			m := s.Downloads.Timed.Mode
			return m != "off" && m != "limit" && m != "window"
		}, "Download hours must be off, a limit, or downloads only during those hours."),
		func(s, _ *Settings) { s.Downloads.Timed.Mode = "off" },
	},
	{
		"downloads.timed.start",
		is(func(s *Settings) bool { return !clock.MatchString(s.Downloads.Timed.Start) }, "Start must be a time like 01:00."),
		resetTimes,
	},
	{
		"downloads.timed.end",
		is(func(s *Settings) bool { return !clock.MatchString(s.Downloads.Timed.End) }, "End must be a time like 07:00."),
		resetTimes,
	},
	{
		"downloads.timed.end",
		is(func(s *Settings) bool {
			t := s.Downloads.Timed
			return t.Start == t.End && t.Mode != "off"
		}, "Download hours can't start and end at the same time."),
		resetTimes,
	},
	{
		"downloads.timed.limit",
		is(func(s *Settings) bool { return s.Downloads.Timed.Mode == "limit" && s.Downloads.Timed.Limit <= 0 },
			"The speed limit for download hours must be above zero."),
		// No speed to limit to: off, not a speed the person never chose.
		func(s, _ *Settings) { s.Downloads.Timed.Mode = "off" },
	},
	{
		"downloads.timed.limit",
		is(func(s *Settings) bool { return s.Downloads.Timed.Limit > MaxSpeedLimit },
			"The speed limit for download hours must be at most 100,000 MB/s."),
		func(s, _ *Settings) { s.Downloads.Timed.Limit = MaxSpeedLimit },
	},
	{
		"downloads.diskKinds",
		is(func(s *Settings) bool {
			for k, v := range s.Downloads.DiskKinds {
				if badDiskKind(k, v) {
					return true
				}
			}
			return false
		}, "Each drive type must name a drive (like D:) and be ssd or hdd."),
		func(s, _ *Settings) { maps.DeleteFunc(s.Downloads.DiskKinds, badDiskKind) },
	},
	{
		"sidecars.recordsFolder",
		is(func(s *Settings) bool { return s.Sidecars.RecordsFolder != "" && badFolder(s.Sidecars.RecordsFolder) },
			"The records folder must be a full path."),
		func(s, _ *Settings) { s.Sidecars.RecordsFolder = "" },
	},
	{
		"pictures.outputFolders",
		is(func(s *Settings) bool { return slices.ContainsFunc(s.Pictures.OutputFolders, badFolder) },
			"Output folders must be full paths."),
		func(s, _ *Settings) {
			s.Pictures.OutputFolders = slices.DeleteFunc(s.Pictures.OutputFolders, badFolder)
		},
	},
	{
		"pictures.workflowsFolder",
		is(func(s *Settings) bool {
			return s.Pictures.WorkflowsFolder != "" && badFolder(s.Pictures.WorkflowsFolder)
		},
			"The workflows folder must be a full path."),
		func(s, _ *Settings) { s.Pictures.WorkflowsFolder = "" },
	},
	{
		"accounts.civitaiSite",
		is(func(s *Settings) bool {
			return s.Accounts.CivitaiSite != "civitai.com" && s.Accounts.CivitaiSite != "civitai.red"
		}, "The Civitai site must be civitai.com or civitai.red."),
		func(s, def *Settings) { s.Accounts.CivitaiSite = def.Accounts.CivitaiSite },
	},
	{
		"background.leftoverDays",
		is(func(s *Settings) bool {
			return s.Background.LeftoverDays < 0 || s.Background.LeftoverDays > MaxLeftoverDays
		},
			"Leftover days must be between 0 and %d.", MaxLeftoverDays),
		func(s, _ *Settings) {
			s.Background.LeftoverDays = clamp(s.Background.LeftoverDays, 0, MaxLeftoverDays, 0)
		},
	},
}

// Check reports the first thing wrong with s, as an apperr.Invalid naming the
// field. It changes nothing: a person's change is accepted whole or refused.
func Check(s Settings) error {
	if s.Version != Version {
		return apperr.Invalidf("version", "This version of Model Grimoire can't read settings version %d.", s.Version)
	}
	for _, r := range rules {
		if why := r.wrong(&s); why != "" {
			return apperr.Invalidf(r.field, "%s", why)
		}
	}
	return nil
}

// repair brings settings read from disk into shape without refusing them:
// missing parts get defaults, numbers are brought into range, broken entries
// are dropped. It reports what it changed, for the log: the field of each
// rule it mended.
func repair(s *Settings) []string {
	var fixed []string
	if s.Version < Version {
		// Fields an older file lacks already hold their defaults. When a new
		// version changes what a stored field means, convert it here first.
		if s.Version != 0 {
			fixed = append(fixed, fmt.Sprintf("upgraded from version %d", s.Version))
		}
		s.Version = Version
	}
	// A null in the file isn't wrong, but the page reads a list and a map.
	if s.Downloads.DiskKinds == nil {
		s.Downloads.DiskKinds = map[string]string{}
	}
	if s.Pictures.OutputFolders == nil {
		s.Pictures.OutputFolders = []string{}
	}
	def := Defaults()
	for _, r := range rules {
		if r.wrong(s) != "" {
			r.mend(s, &def)
			fixed = append(fixed, r.field)
		}
	}
	return fixed
}

func clamp(v, lo, hi, zero int) int {
	if v == 0 {
		return zero
	}
	return min(max(v, lo), hi)
}
