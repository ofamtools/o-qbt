package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/oden"
)

// complete (o qbt complete -- WORDS, what the completion script runs)
// answers the words the last one may be: after a noun its verbs, after a
// verb its --flags and their values (an enum, the filter words, the
// tracker names), the bare words of its first open positional parameter.
// Filter words complete too: the first word offers the commands, the
// shortcuts and the filter words; the words after a first word that is no
// command offer the filter words (not-WORD after "not-") and the filter's
// flags. A shortcut completes as the noun and verb it stands for.

func (t *Tool) completeCommand(app *oden.App) oden.Command {
	return oden.Command{Name: "complete", Summary: "complete a CLI word using the current argument values", Usage: "-- WORDS...",
		Run: func(_ context.Context, args []string) error {
			if len(args) > 0 && args[0] == "--" {
				args = args[1:]
			}
			for _, c := range t.complete(app, args) {
				fmt.Fprintln(t.Stdout, c)
			}
			return nil
		}}
}

// complete is the candidates for the last of words.
func (t *Tool) complete(app *oden.App, words []string) []string {
	if len(words) == 0 {
		return nil
	}
	if len(words) > 1 && shortcuts[words[0]] != nil {
		return t.complete(app, slices.Concat(shortcuts[words[0]], words[1:]))
	}
	if len(words) > 1 && isCommand(app, words[0]) {
		return t.completeVerb(app, words)
	}
	before, current := words[:len(words)-1], words[len(words)-1]
	v := t.verbOf(filterCommand[0], filterCommand[1])
	var cands []string
	switch {
	case strings.HasPrefix(current, "--") && !strings.Contains(current, "="):
		for _, p := range v.Params {
			cands = append(cands, "--"+p.Name)
		}
	case strings.HasPrefix(current, "--") || len(before) > 0 && flagTakesValue(v, before[len(before)-1]):
		return t.completeVerb(app, append(slices.Clone(filterCommand), words...))
	default:
		cands = t.wordCandidates(current)
		if len(before) == 0 {
			for _, e := range app.Catalog().Entries {
				cands = append(cands, e.Name)
			}
			for name := range shortcuts {
				cands = append(cands, name)
			}
		}
	}
	cands = slices.DeleteFunc(cands, func(c string) bool { return !strings.HasPrefix(strings.ToLower(c), strings.ToLower(current)) })
	slices.Sort(cands)
	return slices.Compact(cands)
}

// completeVerb completes words that start with a noun: its verbs, then the
// verb's flags and values.
func (t *Tool) completeVerb(app *oden.App, words []string) []string {
	res := app.Catalog().Resolve(words[0])
	if !res.Resolved() || !slices.Contains(nouns, res.Entry.Name) {
		return nil
	}
	noun, current := res.Entry.Name, words[len(words)-1]
	if len(words) == 2 {
		var out []string
		for _, v := range t.nounVerbs(noun) {
			if strings.HasPrefix(v.Name, current) {
				out = append(out, v.Name)
			}
		}
		return out
	}
	v := t.verbPrefix(noun, words[1])
	if v == nil {
		return nil
	}
	flags := words[2 : len(words)-1]
	name, prefix := "", ""
	switch {
	case strings.HasPrefix(current, "--") && !strings.Contains(current, "="):
		var out []string
		for _, p := range v.Params {
			if strings.HasPrefix("--"+p.Name, current) {
				out = append(out, "--"+p.Name)
			}
		}
		return out
	case strings.HasPrefix(current, "--"):
		flag, value, _ := strings.Cut(strings.TrimPrefix(current, "--"), "=")
		name, current, prefix = flag, value, "--"+flag+"="
	case len(flags) > 0 && flagTakesValue(v, flags[len(flags)-1]):
		name = strings.TrimPrefix(flags[len(flags)-1], "--")
	default:
		bare := 0
		for i, w := range flags {
			if !strings.HasPrefix(w, "-") && (i == 0 || !flagTakesValue(v, flags[i-1])) {
				bare++
			}
		}
		if bare < len(v.Positional) {
			name = v.Positional[bare]
		} else if n := len(v.Positional); n > 0 && slices.ContainsFunc(v.Params, func(p param) bool { return p.Name == v.Positional[n-1] && p.Rest }) {
			name = v.Positional[n-1]
		}
	}
	var out []string
	for _, c := range t.paramChoices(v, name, current) {
		if strings.HasPrefix(c, current) {
			out = append(out, prefix+c)
		}
	}
	return out
}

// verbPrefix is noun's verb word names, exactly or as a unique prefix.
func (t *Tool) verbPrefix(noun, word string) *verb {
	if v := t.verbOf(noun, word); v != nil {
		return v
	}
	var found *verb
	for _, v := range t.nounVerbs(noun) {
		if strings.HasPrefix(v.Name, word) {
			if found != nil {
				return nil
			}
			found = v
		}
	}
	return found
}

// paramChoices are the values v's parameter name offers: its enum, or the
// answer of its source (the filter words, the tracker names).
func (t *Tool) paramChoices(v *verb, name, current string) []string {
	i := slices.IndexFunc(v.Params, func(p param) bool { return p.Name == name })
	if i < 0 {
		return nil
	}
	p := v.Params[i]
	switch p.Source {
	case "torrent.vocabulary":
		return t.wordCandidates(current)
	case "tracker.registry":
		conf, _, _, _ := t.config()
		var out []string
		for _, e := range trackerTable(conf) {
			out = append(out, e.names()...)
		}
		return out
	}
	return p.Enum
}

// flagTakesValue reports whether word is a --NAME of a parameter of v that
// takes a value (not a boolean, not --NAME=VALUE).
func flagTakesValue(v *verb, word string) bool {
	name, ok := strings.CutPrefix(word, "--")
	if !ok || strings.Contains(name, "=") {
		return false
	}
	i := slices.IndexFunc(v.Params, func(p param) bool { return p.Name == name })
	return i >= 0 && v.Params[i].Type != "boolean"
}

// isCommand reports whether word, first, runs a command (a shortcut, or
// a command oden resolves, ambiguous included) rather than the filter.
func isCommand(app *oden.App, word string) bool {
	if shortcuts[word] != nil {
		return true
	}
	res := app.Catalog().Resolve(word)
	return res.Resolved() || res.Ambiguous
}

// wordCandidates are the filter words and aliases, with the not- forms
// when current starts with it.
func (t *Tool) wordCandidates(current string) []string {
	conf, _, _, _ := t.config()
	var out []string
	for _, w := range Vocabulary(trackerTable(conf)) {
		out = append(out, w.Name)
		out = append(out, w.Aliases...)
	}
	if strings.HasPrefix(strings.ToLower(current), NegatePrefix) {
		for i := range out {
			out[i] = NegatePrefix + out[i]
		}
	}
	return out
}

// completionCommand prints the bash or zsh script that asks complete.
// (Adapted from ochazuke v0.144.1's cli/completion.go.)
func completionCommand() oden.Command {
	return oden.Command{Name: "completion", Summary: "print a bash or zsh completion script", Usage: "bash|zsh",
		Handle: func(c *oden.Ctx) error {
			if len(c.Args) != 1 {
				return errors.New("completion takes bash or zsh")
			}
			bin := "'o-qbt'" // the script invokes this same bin
			switch c.Args[0] {
			case "bash":
				return c.Printf(`_ochazuke_complete() {
  local value
  COMPREPLY=()
  while IFS= read -r value; do COMPREPLY+=("$value"); done < <("${COMP_WORDS[0]}" complete -- "${COMP_WORDS[@]:1:COMP_CWORD}")
}
complete -F _ochazuke_complete %s
`, bin)
			case "zsh":
				return c.Printf(`_ochazuke_complete() {
  local -a values
  values=("${(@f)$("${words[1]}" complete -- "${words[@]:1:$((CURRENT-1))}")}")
  compadd -- "${values[@]}"
}
compdef _ochazuke_complete %s
`, bin)
			}
			return errors.New("completion takes bash or zsh")
		}}
}
