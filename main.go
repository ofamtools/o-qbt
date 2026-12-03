// Command o-qbt is the family tool for qBittorrent (Web API v2) on the NAS:
// the server's version and speeds as a credentials test, torrents and
// categories as rows, transfer limits, and the free-space guard that stops
// downloads (never seeds) before they fill the volume. It is an oden app
// (so o qbt ARGS runs it) on ochazuke/cli's shell (NewApp): every noun's
// verbs are commands (nouns.go), app rows answers every list as JSON
// Lines, catalog describes it all for a host (manifest.go), and a bare
// o-qbt at a terminal opens the TUI (tui.go).
//
//	o-qbt config init|show|set KEY [VALUE] [--stdin]
//	o-qbt app info|prefs|rows
//	o-qbt torrent list [--filter F] [--category C] [--tag T] [--sort FIELD] [--reverse] [--limit N]
//	o-qbt torrent export --out FILE | summary | overview  (o-qbt overview)
//	o-qbt torrent show|pause|resume|recheck|delete [--target HASH|--all]
//	o-qbt WORD... [--tracker P] [--name P] [--match substring|fuzzy|regex|glob]  (torrent find: filter words, filter.go)
//	o-qbt words | space [FIELD] [--bytes]                                        (torrent vocabulary, guard disk)
//
// Every list-like verb takes --format table|json|jsonl|tsv|csv|md|toon,
// --columns a,b,c and --out FILE (format.go).
//
//	o-qbt transfer info|limit [--dl N] [--up N]|speed-limits-toggle
//	o-qbt guard check|show|rebase|resume|install|uninstall|log [N]
//	o-qbt category list
//	o-qbt catalog | query | capabilities | binding list|check | inspect | config export | version | smoke
//
// A verb a person reads (app info, guard show, config show, ...) prints a
// short table; with --json '{...}' (how a host calls) every verb prints JSON.
// qBittorrent bans an IP after repeated failed logins: a process logs in at
// most once and never retries.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/term"
	ocli "ofam.dev/ochazuke/cli"
	"ofam.dev/ochazuke/core"
	"ofam.dev/oden"
)

// Tool is one invocation's world: streams, environment, home, and the
// seams a test replaces (the clock, df over ssh, external commands).
type Tool struct {
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	Env            []string
	Home           string
	UID            int
	Prog           string // "o qbt" under o, else "o-qbt"; messages only
	TTY            bool   // stdout is a terminal: list verbs default to table

	// Terminal reports whether stdin and stdout are a terminal (the TUI
	// can run); nil reads the process's.
	Terminal func() bool

	now   func() time.Time
	df    func(context.Context, Config) (int64, error)
	run   func(ctx context.Context, name string, args ...string) (string, error)
	cl    *Client // this process's session: one login at most
	text  *string // a person's rendering of the last answer (Texter), when human
	human bool
	table []*verb // the verbs, built once (nouns.go)
}

// Texter is an answer with a rendering for a person.
type Texter interface{ Text() string }

// Summary is what o-qbt is, for help and capabilities.
const Summary = "qBittorrent on the NAS: torrents, categories, trackers, transfer limits and the free-space guard"

func main() {
	home, err := os.UserHomeDir()
	if err == nil {
		home, err = filepath.Abs(home)
	}
	prog := progName(os.Getenv)
	if err != nil {
		os.Exit(oden.Report(os.Stderr, prog, err))
	}
	t := &Tool{Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr, Env: os.Environ(), Home: home, UID: os.Getuid(), Prog: prog, TTY: term.IsTerminal(os.Stdout.Fd())}
	os.Exit(oden.Report(os.Stderr, t.Prog, t.Main(context.Background(), os.Args[1:])))
}

// progName is how messages name this command: the word under the parent
// oden app that ran it, else the bin name.
func progName(getenv func(string) string) string {
	if parent := getenv(oden.EnvParent); parent != "" {
		return parent + " qbt"
	}
	return "o-qbt"
}

func (t *Tool) getenv(name string) string {
	for i := len(t.Env) - 1; i >= 0; i-- {
		if k, v, ok := strings.Cut(t.Env[i], "="); ok && k == name {
			return v
		}
	}
	return ""
}

// Main runs one command: a noun's verb (oden resolves a unique prefix of
// the noun and the verb), one the library's shell gives every app
// (binding, inspect, catalog, query, capabilities, config export, version,
// smoke, help), complete or completion, a shortcut (torrents is torrent
// list, overview torrent overview, words torrent vocabulary, space guard
// disk), the TUI with no words, else filter words (torrent find WORDS; a
// first word that is no filter word either is oden's not found, with its
// suggestions): a first word that names a command always runs the command.
func (t *Tool) Main(ctx context.Context, args []string) error {
	if t.now == nil {
		t.now = time.Now
	}
	if t.df == nil {
		t.df = t.sshDF
	}
	t.human = !slices.ContainsFunc(args, func(a string) bool { return a == "--json" || strings.HasPrefix(a, "--json=") })
	return t.app(args).Run(ctx)
}

// app is the oden app: ochazuke/cli's shell (NewApp) with this tool's nouns
// added. A noun the shell already names (config: its config export) joins
// the shell's group (mergeGroup).
func (t *Tool) app(args []string) *oden.App {
	var app *oden.App
	info := ocli.AppInfo{
		Name:         "o-qbt",
		Version:      Version,
		Summary:      Summary,
		Modes:        func() []core.Mode { return modes },
		Bindings:     t.keyBindings,
		Specs:        t.commandSpecs,
		ExportConfig: t.exportConfig,
		RunTUI:       func(ctx context.Context, rest []string) error { return t.runTUI(app, rest) },
		RunSmoke:     func(out io.Writer, dump bool) error { return runSmoke(out, dump) },
		Manifest:     t.manifest(),
		Capabilities: &oden.Capabilities{Name: "o-qbt", Version: Version, Summary: Summary, Capabilities: []string{"query", "catalog", "tui"}},
		Query:        t.query,
	}
	app = ocli.NewApp(info, args, oden.WithStdio(t.Stdin, t.Stdout, t.Stderr), oden.WithEnv(t.Env))
	shell := app.Catalog() // the library shell's commands, before this tool's
	var own []oden.Command
	for _, noun := range nouns {
		c := t.nounCommand(noun)
		if e := shell.Lookup(noun); e != nil && e.Kind == oden.KindInline && e.Command != nil && e.Command.Children != nil {
			mergeGroup(e.Command, c)
			continue
		}
		own = append(own, c)
	}
	own = append(own, t.completeCommand(app), completionCommand())
	app.Add(own...)
	app.Default = func(ctx context.Context, args []string) error {
		if len(args) == 0 {
			return t.runTUI(app, nil)
		}
		if words := shortcuts[args[0]]; words != nil {
			return t.runWords(ctx, append(slices.Clone(words), args[1:]...))
		}
		// Anything else is filter words: o qbt avz nyaa completed.
		if !t.filterWord(args[0]) {
			return oden.ErrNotFound
		}
		return t.runWords(ctx, append(slices.Clone(filterCommand), args...))
	}
	return app
}

// runWords runs NOUN VERB ARGS... (a shortcut's or the filter's).
func (t *Tool) runWords(ctx context.Context, words []string) error {
	v := t.verbOf(words[0], words[1])
	if v == nil {
		return fmt.Errorf("no verb %s %s", words[0], words[1])
	}
	return t.runVerb(ctx, v, words[2:])
}

// shortcuts are top-level words that stand for a noun and verb.
var shortcuts = map[string][]string{"torrents": {"torrent", "list"}, "categories": {"category", "list"}, "overview": {"torrent", "overview"}, "words": {"torrent", "vocabulary"}, "space": {"guard", "disk"}}

// filterCommand is what a first word that is no command and no shortcut
// runs, with every word: the filter (filter.go).
var filterCommand = []string{"torrent", "find"}

// nounCommand is noun's command group, one child per verb.
func (t *Tool) nounCommand(noun string) oden.Command {
	var kids []oden.Command
	var own, std []string
	for _, v := range t.nounVerbs(noun) {
		kids = append(kids, t.verbCommand(v))
		if slices.Contains(standardNames[noun], v.Name) {
			std = append(std, v.Name)
		} else {
			own = append(own, v.Name)
		}
	}
	summary := strings.Join(own, " ")
	if len(std) > 0 {
		summary += " · std " + strings.Join(std, " ")
	}
	return oden.Command{Name: noun, Summary: summary, Children: kids}
}

// mergeGroup adds c's children to group, a group the library's shell gives
// every app (config): each under its name when the group does not have it,
// else under its first free alias.
func mergeGroup(group *oden.Command, c oden.Command) {
	taken := map[string]bool{}
	for _, k := range group.Children {
		taken[k.Name] = true
		for _, a := range k.Aliases {
			taken[a] = true
		}
	}
	for _, k := range c.Children {
		var free []string
		for _, name := range append([]string{k.Name}, k.Aliases...) {
			if !taken[name] {
				free = append(free, name)
			}
		}
		if len(free) == 0 {
			continue
		}
		k.Name, k.Aliases = free[0], free[1:]
		for _, n := range free {
			taken[n] = true
		}
		group.Children = append(group.Children, k)
	}
	if c.Summary != "" {
		group.Summary = c.Summary + " · export"
	}
}

// ConfigDir holds config.json and the user's bindings.json, themes.json
// and settings.json: $XDG_CONFIG_HOME/o-qbt, else ~/.config/o-qbt.
func (t *Tool) ConfigDir() string { return filepath.Dir(t.ConfigPath()) }

// client is the process's API session for c.
func (t *Tool) client(c Config) *Client {
	if t.cl == nil {
		t.cl = newClient(c)
	}
	return t.cl
}

// exec runs an external command (t.run in tests); its combined output.
func (t *Tool) exec(ctx context.Context, name string, args ...string) (string, error) {
	if t.run != nil {
		return t.run(ctx, name, args...)
	}
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = t.Env
	out, err := cmd.CombinedOutput()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		err = fmt.Errorf("%s timed out", name)
	}
	return strings.TrimSpace(string(out)), err
}
