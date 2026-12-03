package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"ofam.dev/oden"
)

// A verb is one noun's operation, as data: its name, help, history kind,
// parameters, the noun its --target names, whether it is destructive and
// the question it asks first, and what it answers. The command line
// (verbCommand), the catalog (manifest.go), completion (complete.go) and
// the TUI (tui.go) all read the same table (nouns.go).

// The history kinds a host records a verb under: a fetch reads, a change
// acts on qBittorrent, the guard or a file, an action only moves the UI.
const (
	historyFetch  = "fetch"
	historyChange = "change"
	historyAction = "action"
)

type verb struct {
	Noun, Name, Summary, History string
	Params                       []param
	Positional                   []string
	// Target is the noun whose row --target names ("" is torrent, as the
	// v0 shell revealed every target from the torrent list).
	Target      string
	Destructive bool
	Confirm     string // asked before running unless --yes; {{label}} is the target's label
	Run         func(c *call) (any, error)
}

func (v *verb) key() string { return v.Noun + "." + v.Name }

// targetNoun is the noun --target names.
func (v *verb) targetNoun() string {
	if v.Target == "" {
		return "torrent"
	}
	return v.Target
}

// usage is the verb's synopsis for its --help.
func (v *verb) usage() string {
	var parts []string
	for _, name := range v.Positional {
		parts = append(parts, "["+strings.ToUpper(name)+"]")
	}
	return strings.Join(append(parts, "[--target ID] [--FLAG VALUE...] [--json ARGS] [--yes]"), " ")
}

// call is one run of a verb: its arguments and target.
type call struct {
	t      *Tool
	ctx    context.Context
	v      *verb
	args   verbArgs
	target string // --target's id
	label  string // the target row's label
}

// verbCommand is v as an oden command.
func (t *Tool) verbCommand(v *verb) oden.Command {
	return oden.Command{Name: v.Name, Summary: v.Summary, Usage: v.usage(), Parameters: v.helpParams(),
		Run: func(ctx context.Context, args []string) error { return t.runVerb(ctx, v, args) }}
}

// runVerb parses args for v, reveals the target, asks a confirmation, runs
// v and prints its answer: its rendering (a Texter's for a person, unless
// --json was given; what --format asked for, always), else JSON.
func (t *Tool) runVerb(ctx context.Context, v *verb, args []string) error {
	r, err := parseRequest(v, args)
	if err != nil {
		return err
	}
	t.human = !r.json
	out, err := t.do(ctx, v, r, "")
	if err != nil {
		return err
	}
	_, err = io.WriteString(t.Stdout, out)
	return err
}

// do runs v for r and returns what it prints. label, when set, is the
// target's label already known (the TUI's focused row): no reveal.
func (t *Tool) do(ctx context.Context, v *verb, r request, label string) (string, error) {
	c := &call{t: t, ctx: ctx, v: v, args: r.args, target: r.target, label: label}
	if c.target != "" && c.label == "" {
		l, err := t.reveal(ctx, v.targetNoun(), c.target)
		if err != nil {
			return "", fmt.Errorf("target %s: %w", c.target, err)
		}
		c.label = l
	}
	if v.Confirm != "" && !r.yes {
		if err := t.confirm(strings.ReplaceAll(v.Confirm, "{{label}}", c.confirmLabel())); err != nil {
			return "", err
		}
	}
	t.text = nil
	value, err := v.Run(c)
	if err != nil {
		return "", err
	}
	if t.text != nil { // a rendering: a Texter's for a person, or what --format asked
		return *t.text, nil
	}
	var b bytes.Buffer
	err = writeJSONResult(&b, value)
	return b.String(), err
}

// confirmLabel is what a question names: the target's label, else the
// first selection argument given (a bulk delete's --hashes, --filter, ...).
func (c *call) confirmLabel() string {
	if c.label != "" {
		return c.label
	}
	for _, name := range []string{"hashes", "status", "filter", "category", "tag"} {
		if s := c.args.str(name); s != "" {
			return s
		}
	}
	return ""
}

// confirm asks question on stderr and reads the answer from stdin: y or
// yes goes on, anything else (end of input too) declines.
func (t *Tool) confirm(question string) error {
	fmt.Fprintf(t.Stderr, "%s [y/N] \n", question)
	var line string
	if t.Stdin != nil {
		line, _ = bufio.NewReader(t.Stdin).ReadString('\n')
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return nil
	}
	return errors.New("declined: " + question)
}

// reveal is the label of noun's row id, read from qBittorrent; an unknown
// id is an error.
func (t *Tool) reveal(ctx context.Context, noun, id string) (string, error) {
	var rows []Row
	var err error
	if noun == "category" {
		rows, err = t.categoryRows(ctx)
	} else {
		rows, err = t.torrentRows(ctx)
	}
	if err != nil {
		return "", err
	}
	for _, row := range rows {
		if row.ID == id || noun == "category" && row.ID == "category/"+id {
			return row.Label, nil
		}
	}
	if noun == "category" {
		return "", fmt.Errorf("no category %q (o qbt category list)", strings.TrimPrefix(id, "category/"))
	}
	return "", fmt.Errorf("no torrent with hash %s (o qbt torrent list)", id)
}

// answer keeps a Texter's rendering for a person.
func (t *Tool) answer(v any, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	if x, ok := v.(Texter); ok && t.human {
		s := x.Text()
		t.text = &s
	}
	return v, nil
}
