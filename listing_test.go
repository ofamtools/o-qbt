package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"slices"

	"ofam.dev/ochazuke/core"
)

// golden compares got with testdata/NAME (rewritten with -update).
func golden(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("%s differs (go test -update):\n%s", path, got)
	}
}

func run(t *testing.T, tool *Tool, args ...string) string {
	t.Helper()
	out, _, err := cli(t, tool, args...)
	if err != nil {
		t.Fatalf("%v: %v", args, err)
	}
	return out
}

func TestListQueryIsPassedThrough(t *testing.T) {
	f := newFake(t)
	tool := testTool(t, f.URL, "good", nil)
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"torrent", "list"}, ""},
		{[]string{"torrent", "list", "--filter", "seeding", "--category", "tv", "--tag", "hd"}, "category=tv&filter=seeding&tag=hd"},
		{[]string{"torrent", "list", "--category", ""}, "category="},
		{[]string{"torrent", "list", "--sort", "completed_on", "--reverse", "--limit", "2"}, "limit=2&reverse=true&sort=completion_on"},
		{[]string{"torrent", "export", "--filter", "active", "--out", filepath.Join(t.TempDir(), "x.csv")}, "filter=active"},
		{[]string{"torrent", "summary", "--filter", "stalled_downloading"}, "filter=stalled_downloading"},
	}
	for _, tc := range cases {
		run(t, tool, tc.args...)
		if got := f.queries[len(f.queries)-1]; got != tc.want {
			t.Errorf("%v sent %q, want %q", tc.args, got, tc.want)
		}
	}
	// A value outside a parameter's choices is accepted and passed on
	// (ochazuke v0.142.0, no refusals).
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"torrent", "list", "--filter", "nope"}, "filter=nope"},
		{[]string{"torrent", "list", "--sort", "colour"}, "sort="},
	} {
		if _, _, err := cli(t, tool, tc.args...); err != nil {
			t.Errorf("%v: %v", tc.args, err)
		} else if got := f.queries[len(f.queries)-1]; !strings.Contains(got, tc.want) {
			t.Errorf("%v sent %q, want it to hold %q", tc.args, got, tc.want)
		}
	}
	if _, _, err := cli(t, tool, "torrent", "export"); err == nil || !strings.Contains(err.Error(), "needs --out FILE") {
		t.Errorf("export without --out: %v", err)
	}
}

func TestSortLimitReverseAndPresets(t *testing.T) {
	f := newFake(t)
	tool := testTool(t, f.URL, "good", nil)
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "aaa,ccc,bbb"}, // by name, here
		{[]string{"--reverse"}, "bbb,ccc,aaa"},
		{[]string{"--sort", "size"}, "bbb,aaa,ccc"},
		{[]string{"--sort", "size", "--reverse", "--limit", "2"}, "ccc,aaa"},
		{[]string{"--sort", "added_on"}, "ccc,bbb,aaa"},
		{[]string{"--filter", "downloading"}, "aaa"},
		{[]string{"--tag", "new"}, "ccc"},
	} {
		args := append([]string{"torrent", "list", "--format", "csv", "--columns", "hash"}, tc.args...)
		got := strings.Join(strings.Fields(strings.TrimPrefix(run(t, tool, args...), "hash\n")), ",")
		if got != tc.want {
			t.Errorf("%v: %s, want %s", tc.args, got, tc.want)
		}
	}
	for verb, want := range map[string]string{"active": "aaa,bbb", "seeding": "bbb", "downloading": "aaa", "paused": "ccc", "errored": "", "stalled": "bbb"} {
		got := strings.Join(strings.Fields(strings.TrimPrefix(run(t, tool, "torrent", "list", "--filter", verb, "--format", "tsv", "--columns", "hash"), "hash\n")), ",")
		if got != want {
			t.Errorf("torrent %s: %q, want %q", verb, got, want)
		}
	}
}

func TestFormatsGolden(t *testing.T) {
	f := newFake(t)
	tool := testTool(t, f.URL, "good", nil)
	for _, format := range Formats {
		golden(t, "formats/torrent."+format, run(t, tool, "torrent", "list", "--format", format))
	}
	golden(t, "formats/torrent-columns.csv", run(t, tool, "torrent", "list", "--format", "csv", "--columns", "name,tags,ratio,added_on"))
	golden(t, "formats/torrent-columns.table", run(t, tool, "torrent", "list", "--format", "table", "--columns", "name,upspeed,ratio,added_on,completed_on"))
	golden(t, "formats/category.toon", run(t, tool, "category", "list", "--format", "toon"))
	golden(t, "formats/transfer.md", run(t, tool, "transfer", "info", "--format", "md"))
	golden(t, "formats/app.csv", run(t, tool, "app", "info", "--format", "csv", "--columns", "version,webapi_version,free_space_on_disk"))
	if _, _, err := cli(t, tool, "torrent", "list", "--format", "csv", "--columns", "name,colour"); err == nil || !strings.Contains(err.Error(), `torrent has no column "colour" (columns: hash,name,status,progress,size,dlspeed,eta,upspeed,ratio`) {
		t.Errorf("unknown column: %v", err)
	}
}

func TestDefaultFormatFollowsTheTerminal(t *testing.T) {
	f := newFake(t)
	tool := testTool(t, f.URL, "good", nil)
	if got := run(t, tool, "torrent", "list"); got != run(t, tool, "torrent", "list", "--format", "json") {
		t.Errorf("no terminal is not json:\n%s", got)
	}
	if got := run(t, tool, "torrents", "--json", "{}"); !strings.Contains(got, `"label":"downloading  42.2%  alpha"`) {
		t.Errorf("--json is not the rows:\n%s", got)
	}
	if got := run(t, tool, "torrents", "--json", `{"format":"toon"}`); !strings.HasPrefix(got, "torrent[3]{") {
		t.Errorf("--json with format:\n%s", got)
	}
	tool.TTY = true
	if got := run(t, tool, "torrent", "list"); got != run(t, tool, "torrent", "list", "--format", "table") || !strings.HasPrefix(got, "hash ") {
		t.Errorf("a terminal is not table:\n%s", got)
	}
}

func TestOutWritesTheFile(t *testing.T) {
	f := newFake(t)
	tool := testTool(t, f.URL, "good", nil)
	dir := t.TempDir()
	for _, tc := range []struct{ args []string }{
		{[]string{"torrent", "list", "--out", filepath.Join(dir, "a.md")}},
		{[]string{"torrent", "export", "--format", "toon", "--out", filepath.Join(dir, "a.txt")}},
		{[]string{"torrent", "export", "--out", filepath.Join(dir, "a.out")}},
	} {
		out := run(t, tool, tc.args...)
		path := tc.args[len(tc.args)-1]
		want := map[string]string{".md": "md", ".txt": "toon", ".out": "json"}[filepath.Ext(path)]
		if out != "wrote 3 torrent rows to "+path+" ("+want+")\n" {
			t.Errorf("%v printed %q", tc.args, out)
		}
		data, _ := os.ReadFile(path)
		if string(data) != run(t, tool, "torrent", "list", "--format", want) {
			t.Errorf("%s holds:\n%s", path, data)
		}
	}
	out := run(t, tool, "torrent", "export", "--out", filepath.Join(dir, "b.csv"), "--json", "{}")
	if !strings.Contains(out, `"message": "wrote 3 torrent rows to `) {
		t.Errorf("--json export: %s", out)
	}
}

func TestSummaryAndOverviewGolden(t *testing.T) {
	f := newFake(t)
	free := int64(100 * gib)
	tool := testTool(t, f.URL, "good", &free)
	golden(t, "summary.table", run(t, tool, "torrent", "summary", "--format", "table"))
	golden(t, "summary.json", run(t, tool, "torrent", "summary"))
	golden(t, "overview.table", run(t, tool, "overview", "--format", "table"))
	if err := tool.writeBaseline(628000000000 + 2*gib); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(tool.markerPath(), []byte("2026-10-25T12:00:00-0400\n"), 0o600)
	golden(t, "overview-guard.table", run(t, tool, "torrent", "overview", "--format", "table"))
	golden(t, "overview.json", run(t, tool, "torrent", "overview"))
	golden(t, "overview.md", run(t, tool, "torrent", "overview", "--format", "md"))
}

// The adjectives that were torrent verbs (seeding, downloading, paused,
// errored, stalled) are the torrent noun's saved filters, and the verbs are
// gone: each is a filter word selecting its states, the catalog's torrent
// view offers it, and a TUI key row runs torrent find with it.
func TestAdjectivesAreSavedFilters(t *testing.T) {
	tool := testTool(t, "http://127.0.0.1:1", "", nil)
	vocab := Vocabulary(DefaultTrackers)
	view, _ := tool.manifest().Views[schemaKind("torrent")].(map[string]any)
	offered, _ := view["filters"].([]savedFilter)
	for _, f := range torrentFilters {
		var states []string
		for _, word := range strings.Fields(f.Terms) {
			w, err := resolveWord(word, vocab)
			if err != nil || w.Category != "status" {
				t.Errorf("%s: word %s: %+v, %v", f.Name, word, w, err)
			}
			states = append(states, w.Selects...)
		}
		slices.Sort(states)
		want := slices.Sorted(slices.Values(f.Statuses))
		if !slices.Equal(states, want) {
			t.Errorf("%s: %q selects %v, want %v", f.Name, f.Terms, states, want)
		}
		if !slices.ContainsFunc(offered, func(o savedFilter) bool { return o.Name == f.Name && o.Terms == f.Terms }) {
			t.Errorf("%s: not in the catalog's torrent filters %v", f.Name, offered)
		}
		if !slices.ContainsFunc(defaultBindings(), func(b core.Binding) bool {
			return b.Scope == "torrent" && b.Command == "torrent.find" && b.Args["terms"] == f.Terms
		}) {
			t.Errorf("%s: no torrent.find key row", f.Name)
		}
		if tool.verbOf("torrent", f.Name) != nil {
			t.Errorf("torrent %s is still a verb", f.Name)
		}
	}
}
