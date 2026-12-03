package main

import (
	"encoding/json"
	"slices"
	"testing"
)

// catalogCommands are the catalog's commands by id: their history kind
// (Meta history, also a tag) and tags.
func catalogCommands(t *testing.T) map[string][]string {
	t.Helper()
	out, _, err := cli(t, testTool(t, "http://127.0.0.1:1", "", nil), "catalog")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Commands []struct {
			ID   string         `json:"id"`
			Tags []string       `json:"tags"`
			Meta map[string]any `json:"meta"`
		} `json:"commands"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, c := range doc.Commands {
		h, _ := c.Meta["history"].(string)
		got[c.ID] = append([]string{h}, c.Tags...)
	}
	return got
}

// Every verb o-qbt defines declares its history kind (fetch, change or
// action: what a host records when it runs it), and the catalog carries it
// on the command (Meta history, and as its tag). A new verb without one
// fails here.
func TestEveryVerbDeclaresItsHistory(t *testing.T) {
	got := catalogCommands(t)
	for id, kinds := range got {
		if h := kinds[0]; !slices.Contains([]string{historyFetch, historyChange, historyAction}, h) || !slices.Contains(kinds[1:], h) {
			t.Errorf("catalog command %s: history %q, tags %v", id, h, kinds[1:])
		}
	}
	if n := len(testTool(t, "http://127.0.0.1:1", "", nil).verbs()); len(got) != n || n < 30 {
		t.Fatalf("the catalog has %d commands, the verbs %d; want every one", len(got), n)
	}
}

// A spot check of the kinds: reads are fetches, verbs that act on
// qBittorrent, the guard or a file are changes; torrent delete is
// destructive.
func TestVerbHistoryKinds(t *testing.T) {
	got := catalogCommands(t)
	for key, want := range map[string]string{
		"app.rows": historyFetch, "torrent.list": historyFetch,
		"tracker.hosts": historyFetch, "guard.show": historyFetch, "config.show": historyFetch,
		"torrent.pause": historyChange, "torrent.delete": historyChange, "torrent.export": historyChange,
		"guard.check": historyChange, "transfer.limit": historyChange, "config.set": historyChange,
	} {
		if kinds := got[Namespace+"."+key]; len(kinds) == 0 || kinds[0] != want {
			t.Errorf("%s: %v, want %q", key, kinds, want)
		}
	}
	if !slices.Contains(got[Namespace+".torrent.delete"], "destructive") {
		t.Errorf("torrent.delete is not tagged destructive: %v", got[Namespace+".torrent.delete"])
	}
}
