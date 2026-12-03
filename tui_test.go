package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tuiFixture is a TUI over the fake qBittorrent holding n torrents
// (t00 ...), with the user's settings.json when settings is set.
func tuiFixture(t *testing.T, n int, settings string) (*tuiApp, *driver, *fakeQBT) {
	t.Helper()
	f := newFake(t)
	f.list = nil
	for i := range n {
		f.list = append(f.list, map[string]any{"hash": fmt.Sprintf("h%02d", i), "name": fmt.Sprintf("t%02d", i), "state": "stalledUP", "progress": 1.0,
			"size": 1024.0, "dlspeed": 0.0, "upspeed": 0.0, "eta": 0.0, "ratio": 1.0, "category": "", "tags": "", "added_on": float64(i), "completion_on": float64(i), "save_path": "/d"})
	}
	free := int64(50 << 30)
	tool := testTool(t, f.URL, "good", &free)
	if settings != "" {
		dir := tool.ConfigDir()
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(settings), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	a := newTUI(tool, loadConfig(tool.ConfigDir()))
	return a, newDriver(a.shell(), 120, 30), f
}

// TestMainTableView drives the torrent list through the real keymap and
// renderer: the library's motions move and scroll the table it holds, /
// filters it, enter opens the focused row's fields, a filter-words key row
// narrows it and a torrent verb's key acts on the focused row.
func TestMainTableView(t *testing.T) {
	a, d, f := tuiFixture(t, 60, "")
	if fr := d.frame(); !strings.Contains(fr, "torrent · 60 of 60 rows") || !strings.Contains(fr, "t00") || !strings.Contains(fr, "tab next list") {
		t.Fatalf("torrent list:\n%s", fr)
	}
	for _, step := range []struct {
		keys    []string
		id      string
		visible bool // the first row, t00, is drawn
	}{
		{[]string{"j", "j"}, "h02", true},
		{[]string{"G"}, "h59", false},
		{[]string{"g", "g"}, "h00", true},
		{[]string{"ctrl+d"}, fmt.Sprintf("h%02d", a.pageRows()/2), true},
	} {
		d.keys(step.keys...)
		r, _ := a.focused(a.tab())
		if drawn := strings.Contains(d.frame(), "t00"); r.ID != step.id || drawn != step.visible {
			t.Fatalf("%v: focused %s, want %s; t00 drawn %v, want %v\n%s", step.keys, r.ID, step.id, drawn, step.visible, d.frame())
		}
	}
	d.keys("/")
	d.typeText("t42")
	d.keys("enter")
	if r, _ := a.focused(a.tab()); r.ID != "h42" || !strings.Contains(d.frame(), "torrent · 1 of 60 rows") {
		t.Fatalf("/t42: focused %s\n%s", r.ID, d.frame())
	}
	d.keys("enter")
	if fr := d.frame(); d.sh.State.ActiveFrame().ID != modalDetail || !strings.Contains(fr, "save_path") {
		t.Fatalf("enter:\n%s", fr)
	}
	d.keys("esc", "o") // torrent.resume on the focused row
	if posted := f.posted(); len(posted) != 1 || posted[0] != "torrents/start h42" {
		t.Fatalf("o: posted %v\n%s", posted, d.frame())
	}
	d.keys("esc", "esc", "g", "p") // the paused saved filter: none here
	if fr := d.frame(); !strings.Contains(fr, "torrent · 0 of 0 rows · words: paused") {
		t.Fatalf("g p:\n%s", fr)
	}
}

// TestHelpWindowMoves drives the ? window: the library's motions move and
// scroll it, and / filters it.
func TestHelpWindowMoves(t *testing.T) {
	a, d, _ := tuiFixture(t, 3, "")
	d.keys("?")
	m := a.helpT
	if m == nil || !strings.Contains(d.frame(), "Help · keys active where you were") || !strings.Contains(d.frame(), "esc close help") {
		t.Fatalf("? did not open help with its footer:\n%s", d.frame())
	}
	command := m.Columns[0].Key
	for _, c := range m.Columns {
		if c.Title == "Command" {
			command = c.Key
		}
	}
	first := fmt.Sprint(m.Rows[0].Cells[command])
	last := m.FilteredCount() - 1
	if last < a.windowRows() {
		t.Fatalf("help has %d rows, too few to scroll %d", last+1, a.windowRows())
	}
	for _, step := range []struct {
		keys    []string
		sel     int
		visible bool // the first row is drawn
	}{
		{[]string{"j", "j"}, 2, true},
		{[]string{"G"}, last, false},
		{[]string{"g", "g"}, 0, true},
		{[]string{"ctrl+d"}, a.windowRows() / 2, true},
		{[]string{"ctrl+u"}, 0, true},
	} {
		d.keys(step.keys...)
		if drawn := strings.Contains(d.frame(), first); m.SelectedIdx != step.sel || drawn != step.visible {
			t.Fatalf("%v: selected %d, want %d; %q drawn %v, want %v\n%s", step.keys, m.SelectedIdx, step.sel, first, drawn, step.visible, d.frame())
		}
	}
	d.keys("/")
	d.typeText("reload")
	d.keys("enter")
	if f := d.frame(); m.FilteredCount() != 1 || !strings.Contains(f, "/reload") || d.sh.State.ActiveFrame().Mode != modeHelp {
		t.Fatalf("/ filter: %d rows, mode %s\n%s", m.FilteredCount(), d.sh.State.ActiveFrame().Mode, f)
	}
}

// Each setting, off: footer.hints drops the page's key footer, help.hints
// the help window's, tui.open-at-terminal keeps a bare o-qbt at a terminal
// on the command list. (On is the default the tests above use.)
func TestSettingsOff(t *testing.T) {
	a, d, _ := tuiFixture(t, 3, `{"footer.hints": false, "help.hints": false, "tui.open-at-terminal": false}`)
	if f := d.frame(); strings.Contains(f, "tab next list") {
		t.Fatalf("footer.hints false:\n%s", f)
	}
	d.keys("?")
	if f := d.frame(); !strings.Contains(f, "Help · keys") || strings.Contains(f, "esc close help") {
		t.Fatalf("help.hints false:\n%s", f)
	}
	terminal := func() bool { return true }
	a.t.Terminal = terminal
	if a.t.opensTUI(loadConfig(a.t.ConfigDir()), nil) {
		t.Fatal("tui.open-at-terminal false opens the TUI")
	}
	on, _, _ := tuiFixture(t, 1, "")
	on.t.Terminal = terminal
	if !on.t.opensTUI(loadConfig(on.t.ConfigDir()), nil) || on.t.opensTUI(loadConfig(on.t.ConfigDir()), []string{"--x"}) {
		t.Fatal("tui.open-at-terminal true: a bare call at a terminal opens the TUI, a word does not")
	}
}

// TestBindingCheck: the embedded rows and the library's name known
// commands and collide nowhere (binding check exits 0), and a list noun's
// rows apply where its table has the focus.
func TestBindingCheck(t *testing.T) {
	out, _, err := cli(t, testTool(t, "http://127.0.0.1:1", "", nil), "binding", "check", "--json")
	if err != nil || !strings.Contains(out, `"errors": 0`) {
		t.Fatalf("binding check: %v\n%s", err, out)
	}
	a, d, _ := tuiFixture(t, 2, "")
	d.keys("M") // torrent scope: torrent.get on the focused row
	if a.detail == nil || d.sh.State.ActiveFrame().ID != modalDetail || !strings.Contains(d.frame(), `"hash": "h00"`) {
		t.Fatalf("torrent scope M (torrent.get) did not show the row:\n%s", d.frame())
	}
}
