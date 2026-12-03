package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	otea "ofam.dev/ochazuke/tea"
)

// driver feeds a Shell synchronously, without a terminal: every command a
// step returns runs at once and its message is fed back. It sets
// PrefixTimeout and MaxFPS to 0, so no timer commands are produced.
// (Copied from o-inventory's smoke.go, itself adapted from o-json's.)
type driver struct{ sh *otea.Shell }

func newDriver(sh *otea.Shell, w, h int) *driver {
	sh.Engine.PrefixTimeout, sh.MaxFPS = 0, 0
	d := &driver{sh: sh}
	d.send(tea.WindowSizeMsg{Width: w, Height: h})
	return d
}

func (d *driver) send(msg tea.Msg) {
	_, cmd := d.sh.Update(msg)
	d.pump(cmd)
}

func (d *driver) pump(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	done := make(chan tea.Msg, 1)
	go func() { done <- cmd() }()
	var m tea.Msg
	select {
	case m = <-done:
	case <-time.After(5 * time.Second):
		return
	}
	switch m := m.(type) {
	case tea.BatchMsg:
		for _, c := range m {
			d.pump(c)
		}
	case tea.QuitMsg, nil:
	default:
		d.send(m)
	}
}

// keys sends key presses by core name: "j", "G", "ctrl+d", "enter", "esc".
func (d *driver) keys(names ...string) {
	for _, n := range names {
		d.send(keyMsg(n))
	}
}

// typeText sends each rune of s as a key press.
func (d *driver) typeText(s string) {
	for _, r := range s {
		if r == ' ' {
			d.send(keyMsg("space"))
		} else {
			d.send(tea.KeyPressMsg{Code: r, Text: string(r)})
		}
	}
}

var namedKeys = map[string]rune{
	"enter": tea.KeyEnter, "esc": tea.KeyEscape, "tab": tea.KeyTab, "backspace": tea.KeyBackspace,
	"up": tea.KeyUp, "down": tea.KeyDown, "left": tea.KeyLeft, "right": tea.KeyRight, "pgup": tea.KeyPgUp, "pgdown": tea.KeyPgDown,
}

func keyMsg(n string) tea.KeyPressMsg {
	var mod tea.KeyMod
	for {
		if rest, ok := strings.CutPrefix(n, "ctrl+"); ok && rest != "" {
			mod, n = mod|tea.ModCtrl, rest
		} else if rest, ok := strings.CutPrefix(n, "shift+"); ok && rest != "" {
			mod, n = mod|tea.ModShift, rest
		} else {
			break
		}
	}
	if r, ok := namedKeys[n]; ok {
		return tea.KeyPressMsg{Code: r, Mod: mod}
	}
	if n == "space" {
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " ", Mod: mod}
	}
	r := []rune(n)[0]
	if mod != 0 {
		return tea.KeyPressMsg{Code: r, Mod: mod}
	}
	return tea.KeyPressMsg{Code: r, Text: n}
}

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;:?<=>]*[ -/]*[@-~]|\x1b\][^\x07]*\x07`)

func (d *driver) frame() string { return ansiRe.ReplaceAllString(d.sh.View().Content, "") }

// smokeTorrents are the torrents the smoke's stand-in qBittorrent lists.
var smokeTorrents = []map[string]any{
	{"hash": "aaa", "name": "alpha", "state": "downloading", "progress": 0.42, "size": 4096, "dlspeed": 3565158, "eta": 60, "category": "", "tracker": "https://tracker.example.org/announce"},
	{"hash": "bbb", "name": "beta", "state": "stalledUP", "progress": 1.0, "size": 2048, "category": "tv"},
	{"hash": "ccc", "name": "gamma", "state": "pausedDL", "progress": 0.5, "size": 8192, "category": "movies"},
}

// smokeServer is a stand-in qBittorrent on a loopback port: login, the
// torrents and the categories; it never reaches a real one.
func smokeServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v2/auth/login":
			http.SetCookie(w, &http.Cookie{Name: "SID", Value: "smoke", Path: "/"})
			fmt.Fprint(w, "Ok.")
		case "/api/v2/torrents/info":
			json.NewEncoder(w).Encode(smokeTorrents)
		case "/api/v2/torrents/categories":
			fmt.Fprint(w, `{"tv":{"name":"tv","savePath":"/downloads/tv"},"movies":{"name":"movies","savePath":"/downloads/movies"}}`)
		case "/api/v2/torrents/properties":
			fmt.Fprint(w, `{"save_path":"/downloads","comment":"smoke"}`)
		default:
			fmt.Fprint(w, "{}")
		}
	}))
}

// smokeTool is a Tool over a temporary home whose qBittorrent is url, with
// a fixed free space for the guard and no external commands.
func smokeTool(home, url string) *Tool {
	free := int64(50 << 30)
	return &Tool{Stdin: strings.NewReader(""), Stdout: io.Discard, Stderr: io.Discard, Home: home, UID: 501, Prog: "o-qbt",
		Env: []string{"HOME=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, ".config"), "XDG_DATA_HOME=" + filepath.Join(home, ".local", "share"),
			"O_QBT_URL=" + url, "O_QBT_PASS=smoke"},
		now: time.Now,
		df:  func(context.Context, Config) (int64, error) { return free, nil },
		run: func(_ context.Context, name string, _ ...string) (string, error) {
			return "", fmt.Errorf("%s: not run in the smoke", name)
		},
	}
}

// runSmoke drives a scripted 120x30 session over a temporary home and a
// stand-in qBittorrent through the real keymap, engine, shell and
// renderer; dump prints every frame.
func runSmoke(out io.Writer, dump bool) error {
	home, err := os.MkdirTemp("", "o-qbt-smoke-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(home)
	srv := smokeServer()
	defer srv.Close()
	t := smokeTool(home, srv.URL)
	a := newTUI(t, loadConfig(t.ConfigDir()))
	d := newDriver(a.shell(), 120, 30)
	fails := 0
	check := func(name string, ok bool) {
		mark := "ok  "
		if !ok {
			mark, fails = "FAIL", fails+1
		}
		fmt.Fprintf(out, "%s %s\n", mark, name)
		if dump || !ok {
			fmt.Fprintln(out, d.frame())
		}
	}
	check("opens on the torrent list", strings.Contains(d.frame(), "torrent · 3 of 3 rows") && strings.Contains(d.frame(), "alpha"))
	d.keys("j", "j")
	r, _ := a.focused(a.tab())
	check("j moves the cursor", r.ID == "ccc")
	d.keys("g", "g")
	r, _ = a.focused(a.tab())
	check("gg goes to the top", r.ID == "aaa")
	d.keys("/")
	d.typeText("beta")
	d.keys("enter")
	check("/ filters the rows", strings.Contains(d.frame(), "torrent · 1 of 3 rows") && strings.Contains(d.frame(), "/beta"))
	d.keys("esc")
	check("esc clears the filter", strings.Contains(d.frame(), "torrent · 3 of 3 rows"))
	d.keys("g", "s")
	check("g s finds the seeding torrents", strings.Contains(d.frame(), "torrent · 1 of 1 rows · words: seeding") && strings.Contains(d.frame(), "beta"))
	d.keys("g", "A")
	check("g A shows every torrent", strings.Contains(d.frame(), "torrent · 3 of 3 rows"))
	d.keys("enter")
	check("enter shows the row's fields", strings.Contains(d.frame(), "save_path") && d.sh.State.ActiveFrame().ID == modalDetail)
	d.keys("esc")
	check("esc closes the fields", len(d.sh.State.Modals) == 0)
	d.keys("tab")
	check("tab shows the categories", strings.Contains(d.frame(), "category · 2 of 2 rows") && strings.Contains(d.frame(), "/downloads/tv"))
	d.keys("?")
	check("? opens help", strings.Contains(d.frame(), "Help · keys active where you were"))
	d.keys("j", "esc")
	check("esc closes help", len(d.sh.State.Modals) == 0)
	if fails > 0 {
		return fmt.Errorf("smoke: %d of the checks failed", fails)
	}
	return nil
}
