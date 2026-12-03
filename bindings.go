package main

import (
	_ "embed"
	"slices"
	"strings"

	"ofam.dev/ochazuke/config"
	"ofam.dev/ochazuke/core"
	"ofam.dev/ochazuke/traits"
)

// bindings.json holds o-qbt's own key rows as data: the page's, the filter
// and words lines', the detail, confirm and help windows', and each list
// noun's (scope NOUN). The library's rows are added to them here: its
// standard motions in every mode that moves a table, and its filter
// trait's rows (/ and friends) where a table has the focus. (Adapted from
// o-inventory's bindings.go.)

//go:embed bindings.json
var bindingsJSON []byte

// The TUI's modes: the page, its filter line and its filter-words line,
// the detail window, the confirmation, the help window and its filter line.
const (
	modeNormal     = "normal"
	modeFilter     = "filter"
	modeWords      = "words"
	modeDetail     = "detail"
	modeConfirm    = "confirm"
	modeHelp       = "help"
	modeHelpFilter = "help-filter"
)

var modes = []core.Mode{{Name: modeNormal}, {Name: modeFilter}, {Name: modeWords}, {Name: modeDetail}, {Name: modeConfirm}, {Name: modeHelp}, {Name: modeHelpFilter}}

// unusedMotions are standard motions a table has no use for: they would
// only shadow the list nouns' keys (w, b, e) in the footer and help.
var unusedMotions = []string{"motion.word.next", "motion.word.prev", "motion.word.end", "motion.group.next", "motion.group.prev",
	"motion.left", "motion.right", "motion.start", "motion.end", "motion.block.next", "motion.block.prev"}

// standardMotions are the library's motion rows for mode, less unusedMotions.
func standardMotions(mode string) []core.Binding {
	var out []core.Binding
	for _, b := range core.StandardBindings(mode) {
		if !slices.Contains(unusedMotions, b.Command) {
			out = append(out, b)
		}
	}
	return out
}

// defaultBindings are the embedded rows, then the library's. The file is
// embedded, so a row that does not parse is a build error (TestBindingCheck).
func defaultBindings() []core.Binding {
	out, err := config.LoadBindings(bindingsJSON)
	if err != nil {
		panic("bindings.json: " + err.Error())
	}
	for _, mode := range []string{modeNormal, modeDetail, modeHelp} {
		out = append(out, standardMotions(mode)...)
	}
	out = append(out, traits.DefaultTraitBindings(modeNormal, traits.TraitFilter)...)
	return append(out, traits.DefaultTraitBindings(modeHelp, traits.TraitFilter)...)
}

// pageCommands are the page's and the windows' own commands; user ones
// are offered in help and the palette, the rest only bound in their mode.
var pageCommands = []struct {
	id, desc string
	user     bool
}{
	{"noun.next", "Show the next list", true},
	{"noun.prev", "Show the previous list", true},
	{"row.show", "Show the focused row's fields", true},
	{"list.reload", "Read the rows from qBittorrent again", true},
	{"help.open", "Show the keys active here", true},
	{"filter.start", "Filter the rows", true},
	{"filter.clear", "Clear the filter", true},
	{"filter.insert", "Type into the filter", false},
	{"filter.backspace", "Delete the last filter character", false},
	{"filter.accept", "Keep the filter and return to the table", false},
	{"filter.cancel", "Clear the filter and return to the table", false},
	{"words.insert", "Type filter words", false},
	{"words.backspace", "Delete the last filter-words character", false},
	{"words.accept", "Find the torrents the words select", false},
	{"words.cancel", "Leave the filter words as they were", false},
	{"detail.close", "Close the window", false},
	{"confirm.accept", "Answer yes", false},
	{"confirm.cancel", "Answer no", false},
	{"help.close", "Close help", false},
	{"help.filter.insert", "Type into the help filter", false},
	{"help.filter.backspace", "Delete the last help filter character", false},
	{"help.filter.accept", "Keep the help filter", false},
	{"help.filter.cancel", "Clear the help filter", false},
}

// commandSpecs are every command a row can name: the page's, the windows'
// and every verb of every noun, so binding check knows them all.
func (t *Tool) commandSpecs() []core.CommandSpec {
	var specs []core.CommandSpec
	for _, c := range pageCommands {
		s := core.CommandSpec{ID: c.id, Description: c.desc}
		if c.user {
			s.Tags = []string{"user"}
		}
		specs = append(specs, s)
	}
	for _, v := range t.verbs() {
		tags := []string{"user", v.History}
		if v.Destructive {
			tags = append(tags, "destructive")
		}
		specs = append(specs, core.CommandSpec{ID: v.key(), Description: strings.ToUpper(v.Summary[:1]) + v.Summary[1:], Tags: tags})
	}
	return specs
}
