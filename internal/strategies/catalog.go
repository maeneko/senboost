// Package strategies ships the Flowseal zapret2 strategy catalog and turns its
// placeholder-bearing arguments into concrete winws2 command lines.
//
// The catalog is generated from the `general*.bat` launchers of
// Flowseal/zapret-discord-youtube 2.0.0 by scripts/gen-strategies.mjs. Arguments
// keep the Flowseal placeholders (%LISTS%, %LUA%, %BIN%, %GameFilterTCP%,
// %GameFilterUDP%, %YoutubeWSOptions%, %YoutubeWSProfile%) so the same catalog
// can be expanded for any install location on the target machine.
package strategies

import (
	_ "embed"
	"encoding/json"
	"fmt"
)

//go:embed strategies.json
var catalogJSON []byte

// Strategy is one named winws2 launch profile.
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
	Published string `json:"published"`
	Engine    string `json:"engine"`
	Fetched   string `json:"fetched"`
}

type catalog struct {
	Source     Source     `json:"source"`
	Strategies []Strategy `json:"strategies"`
}

var (
	catalogSource Source
	all           []Strategy
	byID          map[string]Strategy
)

func init() {
	var c catalog
	if err := json.Unmarshal(catalogJSON, &c); err != nil {
		panic(fmt.Sprintf("strategies: embedded catalog is invalid: %v", err))
	}
	if len(c.Strategies) == 0 {
		panic("strategies: embedded catalog is empty")
	}
	all = make([]Strategy, len(c.Strategies))
	copy(all, c.Strategies)
	byID = make(map[string]Strategy, len(all))
	for _, s := range all {
		byID[s.ID] = s
	}
	catalogSource = c.Source
}

// All returns a copy of the full catalog. The returned strategies own their
// Args slices, so callers may mutate them freely.
func All() []Strategy {
	out := make([]Strategy, len(all))
	for i, s := range all {
		out[i] = clone(s)
	}
	return out
}

// Get returns the strategy with the given id.
func Get(id string) (Strategy, bool) {
	s, ok := byID[id]
	if !ok {
		return Strategy{}, false
	}
	return clone(s), true
}

// IDs lists the catalog ids in catalog order.
func IDs() []string {
	out := make([]string, len(all))
	for i, s := range all {
		out[i] = s.ID
	}
	return out
}

// SourceInfo returns the upstream release metadata recorded in the catalog.
func SourceInfo() Source { return catalogSource }

func clone(s Strategy) Strategy {
	s.Args = append([]string(nil), s.Args...)
	return s
}
