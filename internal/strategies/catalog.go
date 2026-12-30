// Package strategies ships the Flowseal zapret2 strategy catalogs and turns
// their placeholder-bearing arguments into concrete engine command lines.
//
// Two catalogs are embedded:
//
//   - strategies.json: the Windows catalog generated from the `general*.bat`
//     launchers of Flowseal/zapret-discord-youtube 2.0.0 by
//     scripts/gen-strategies.mjs (winws2 arguments).
//   - linux_strategies.json: the Linux catalog generated from the `general*.bat`
//     launchers of Flowseal/zapret-discord-youtube 1.9.9a by
//     scripts/gen-strategies-linux.mjs (nfqws + nftables arguments).
//
// Arguments keep the Flowseal placeholders (%LISTS%, %LUA%, %BIN%,
// %GameFilterTCP%, %GameFilterUDP%, %YoutubeWSOptions%, %YoutubeWSProfile%) so
// the same catalog can be expanded for any install location on the target
// machine.
//
// All/Get/IDs/SourceInfo serve the catalog for the running OS (the Linux
// catalog on linux, the Windows catalog everywhere else). WindowsAll/Get/… and
// LinuxAll/Get/… address one catalog explicitly, for deterministic tests and
// tools.
package strategies

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"runtime"
)

//go:embed strategies.json
var windowsCatalogJSON []byte

//go:embed linux_strategies.json
var linuxCatalogJSON []byte

// Strategy is one named engine launch profile.
type Strategy struct {
	ID   string   `json:"id"`
	Name string   `json:"name"`
	File string   `json:"file"`
	Args []string `json:"args"`
}

// Source describes the upstream release the catalog was generated from.
type Source struct {
	Repo      string `json:"repo"`
	Version   string `json:"version"`
	TagCommit string `json:"tag_commit"`
	Published string `json:"published,omitempty"`
	Engine    string `json:"engine"`
	Fetched   string `json:"fetched"`
}

type catalog struct {
	Source     Source     `json:"source"`
	Strategies []Strategy `json:"strategies"`
}

type catalogSet struct {
	source Source
	all    []Strategy
	byID   map[string]Strategy
}

var (
	windowsCatalog catalogSet
	linuxCatalog   catalogSet
)

func init() {
	windowsCatalog = loadCatalog("strategies.json", windowsCatalogJSON)
	linuxCatalog = loadCatalog("linux_strategies.json", linuxCatalogJSON)
}

func loadCatalog(name string, data []byte) catalogSet {
	var c catalog
	if err := json.Unmarshal(data, &c); err != nil {
		panic(fmt.Sprintf("strategies: embedded catalog %s is invalid: %v", name, err))
	}
	if len(c.Strategies) == 0 {
		panic(fmt.Sprintf("strategies: embedded catalog %s is empty", name))
	}
	set := catalogSet{
		source: c.Source,
		all:    make([]Strategy, len(c.Strategies)),
		byID:   make(map[string]Strategy, len(c.Strategies)),
	}
	copy(set.all, c.Strategies)
	for _, s := range set.all {
		if _, dup := set.byID[s.ID]; dup {
			panic(fmt.Sprintf("strategies: embedded catalog %s has duplicate id %q", name, s.ID))
		}
		set.byID[s.ID] = s
	}
	return set
}

// platformCatalog returns the catalog for the running OS: the Linux nfqws
// catalog on linux, the Windows winws2 catalog everywhere else.
func platformCatalog() *catalogSet {
	if runtime.GOOS == "linux" {
		return &linuxCatalog
	}
	return &windowsCatalog
}

func (c *catalogSet) allCopy() []Strategy {
	out := make([]Strategy, len(c.all))
	for i, s := range c.all {
		out[i] = clone(s)
	}
	return out
}

func (c *catalogSet) get(id string) (Strategy, bool) {
	s, ok := c.byID[id]
	if !ok {
		return Strategy{}, false
	}
	return clone(s), true
}

func (c *catalogSet) ids() []string {
	out := make([]string, len(c.all))
	for i, s := range c.all {
		out[i] = s.ID
	}
	return out
}

// All returns a copy of the catalog for the running platform. The returned
// strategies own their Args slices, so callers may mutate them freely.
func All() []Strategy { return platformCatalog().allCopy() }

// Get returns the platform catalog strategy with the given id.
func Get(id string) (Strategy, bool) { return platformCatalog().get(id) }

// IDs lists the platform catalog ids in catalog order.
func IDs() []string { return platformCatalog().ids() }

// SourceInfo returns the upstream release metadata of the platform catalog.
func SourceInfo() Source { return platformCatalog().source }

// WindowsAll returns a copy of the Windows (winws2) catalog. Unlike All it
// ignores runtime.GOOS, for deterministic tests and tools.
func WindowsAll() []Strategy { return windowsCatalog.allCopy() }

// WindowsGet returns the Windows (winws2) catalog strategy with the given id.
func WindowsGet(id string) (Strategy, bool) { return windowsCatalog.get(id) }

// WindowsIDs lists the Windows (winws2) catalog ids in catalog order.
func WindowsIDs() []string { return windowsCatalog.ids() }

// WindowsSourceInfo returns the upstream release metadata of the Windows
// (winws2) catalog.
func WindowsSourceInfo() Source { return windowsCatalog.source }

// LinuxAll returns a copy of the Linux (nfqws) catalog. Unlike All it ignores
// runtime.GOOS, for deterministic tests and tools.
func LinuxAll() []Strategy { return linuxCatalog.allCopy() }

// LinuxGet returns the Linux (nfqws) catalog strategy with the given id.
func LinuxGet(id string) (Strategy, bool) { return linuxCatalog.get(id) }

// LinuxIDs lists the Linux (nfqws) catalog ids in catalog order.
func LinuxIDs() []string { return linuxCatalog.ids() }

// LinuxSourceInfo returns the upstream release metadata of the Linux (nfqws)
// catalog.
func LinuxSourceInfo() Source { return linuxCatalog.source }

func clone(s Strategy) Strategy {
	s.Args = append([]string(nil), s.Args...)
	return s
}
