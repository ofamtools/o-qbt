package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"

	"ofam.dev/ochazuke/config"
	"ofam.dev/ochazuke/core"
	"ofam.dev/ochazuke/layout"
	otea "ofam.dev/ochazuke/tea"
	"ofam.dev/ochazuke/ui"
	"ofam.dev/ochazuke/widgets/bindings"
	otable "ofam.dev/ochazuke/widgets/table"
	"ofam.dev/oden"
)

// The TUI: one page of lists (torrent, category, and the guard's and the
// settings file's records as lines), each a library table.Model the page
// holds and routes commands to (motions, paging and the / filter are the
// library's own). The tab line names the lists; enter opens the focused
// row's fields in a window. Every verb of every noun is a command: a key
// row names it (bindings.json, scoped to its noun), its args are the
// verb's arguments (the torrent.find rows carry filter words), the focused
// row is its --target when the verb targets the shown noun, and what it
// prints opens in the window. A verb that asks first (torrent delete)
// asks in a confirmation window. ? opens the keys active where you are.
// (Adapted from o-inventory's tui.go.)

const (
	pageID       = "main"
	nodeTable    = "table"
	modalDetail  = "detail"
	modalHelp    = "help"
	modalConfirm = "confirm"
)

// tabNouns are the lists in tab order.
var tabNouns = []string{"torrent", "category", "guard", "config"}

// tuiRow is one row of a list: its cells and the fields enter shows.
type tuiRow struct {
	ID, Label string
	Cells     []string
	Fields    [][2]string
}

// tab is a list as the page holds it; model is nil until it is first drawn.
type tab struct {
	noun  string
	model *otable.Model
	rows  map[string]tuiRow
	err   string
}

// pendingVerb is a verb waiting for its confirmation.
type pendingVerb struct {
	v        *verb
	args     verbArgs
	question string
}

// tuiApp is the page's state: the tabs, the windows and the session's
// keys, theme and settings.
type tuiApp struct {
	t     *Tool // the tool the verbs run on: output captured, no prompts
	tabs  []*tab
	cur   int
	set   *config.Settings
	theme ui.Theme
	match otable.MatchMode

	bindings []core.Binding
	specs    []core.CommandSpec
	km       *core.Keymap
	help     *bindings.Model

	detail      *otable.Model
	detailTitle string
	helpT       *otable.Model
	pending     *pendingVerb

	words, wordsEdit string // the torrent list's filter words, and the words line

	w, h         int
	status, tone string
}

func newTUI(t *Tool, cfg userConfig) *tuiApp {
	vt := *t
	vt.Stdin, vt.Stdout, vt.Stderr = strings.NewReader(""), io.Discard, io.Discard
	vt.human, vt.TTY = true, true
	vt.table = nil // the verbs close over their tool: build them over this one
	a := &tuiApp{t: &vt, set: cfg.Settings, theme: ui.DefaultDarkTheme(), w: 80, h: 24}
	if cfg.Theme != nil {
		a.theme = *cfg.Theme
	}
	if a.set == nil {
		a.set, _ = config.LoadSettings(nil, defaultSettings)
	}
	for _, noun := range tabNouns {
		a.tabs = append(a.tabs, &tab{noun: noun})
	}
	notes := cfg.Notes
	switch m := otable.MatchMode(a.set.String("matchMode", "substring")); m {
	case otable.MatchSubstring, otable.MatchFuzzy, otable.MatchRegex:
		a.match = m
	default:
		a.match = otable.MatchSubstring
		notes = append(notes, "settings.json: matchMode must be substring, fuzzy or regex")
	}
	a.specs = t.commandSpecs()
	for _, d := range config.CheckBindings(modes, cfg.Bindings, a.specs...) {
		if d.Severity == config.SevError {
			notes = append(notes, fmt.Sprintf("bindings.json #%d: %s", d.Index, d.Message))
		}
	}
	a.bindings = config.MergeBindings(defaultBindings(), cfg.Bindings)
	km, err := core.NewKeymap(modes, a.bindings, a.specs...)
	if err != nil {
		notes = append(notes, "bindings: "+strings.ReplaceAll(err.Error(), "\n", "; "))
	}
	a.km, a.help = km, bindings.New(modes, a.bindings, a.specs...)
	if len(notes) > 0 {
		a.note("warning", strings.Join(notes, " · "))
	}
	return a
}

func (a *tuiApp) note(tone, msg string) { a.status, a.tone = msg, tone }

// tab is the shown list.
func (a *tuiApp) tab() *tab { return a.tabs[a.cur] }

// tabOf is the list of noun, nil when noun has none.
func (a *tuiApp) tabOf(noun string) *tab {
	for _, tb := range a.tabs {
		if tb.noun == noun {
			return tb
		}
	}
	return nil
}

// show makes tb the shown list.
func (a *tuiApp) show(tb *tab) {
	if i := slices.Index(a.tabs, tb); i >= 0 {
		a.cur = i
	}
}

// tableRows are a domain Table's default columns and its rows, ids[i]
// naming row i and fields[i] what enter shows of it.
func tableRows(tb Table, ids []string, fields func(i int) [][2]string) ([]otable.Column, []tuiRow) {
	names := tb.Default
	if names == nil {
		for _, c := range tb.Columns {
			names = append(names, c.Name)
		}
	}
	var cols []otable.Column
	var idx []int
	for _, n := range names {
		i := slices.IndexFunc(tb.Columns, func(c Column) bool { return c.Name == n })
		if i < 0 || n == "hash" { // the hash is the row's id, not a column
			continue
		}
		align := ""
		if tb.Columns[i].Right {
			align = "right"
		}
		cols = append(cols, otable.Column{Key: "c" + strconv.Itoa(len(cols)), Title: tb.Columns[i].heading(), Align: align})
		idx = append(idx, i)
	}
	rows := make([]tuiRow, len(tb.Rows))
	for r, vals := range tb.Rows {
		cells := make([]string, len(idx))
		for k, i := range idx {
			cells[k] = tb.Columns[i].human(vals[i])
		}
		rows[r] = tuiRow{ID: ids[r], Label: strings.Join(cells, "  "), Cells: cells, Fields: fields(r)}
	}
	return cols, rows
}

// fieldsOf are v's JSON fields, sorted, as enter shows them.
func fieldsOf(v any) [][2]string {
	m, err := asMap(v)
	if err != nil {
		return [][2]string{{"error", err.Error()}}
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([][2]string, len(keys))
	for i, k := range keys {
		s, ok := m[k].(string)
		if !ok {
			data, _ := json.Marshal(m[k])
			s = string(data)
		}
		out[i] = [2]string{k, s}
	}
	return out
}

// textRows are a record's text lines as rows of one column.
func textRows(title string, x Texter, err error) ([]otable.Column, []tuiRow, error) {
	cols := []otable.Column{{Key: "c0", Title: title}}
	if err != nil {
		return cols, nil, err
	}
	var rows []tuiRow
	for i, line := range strings.Split(strings.TrimRight(x.Text(), "\n"), "\n") {
		rows = append(rows, tuiRow{ID: title + ":" + strconv.Itoa(i), Label: line, Cells: []string{line}, Fields: [][2]string{{title, line}}})
	}
	return cols, rows, nil
}

// rowsOf are noun's columns and rows, read from qBittorrent, the guard's
// files or the settings file.
func (a *tuiApp) rowsOf(noun string) ([]otable.Column, []tuiRow, error) {
	t, ctx := a.t, context.Background()
	switch noun {
	case "torrent":
		ts, _, err := t.filtered(ctx, verbArgs{"terms": a.words})
		ids := make([]string, len(ts))
		for i, x := range ts {
			ids[i] = x.Hash
		}
		cols, rows := tableRows(TorrentTable(ts, t.loc()), ids, func(i int) [][2]string { return fieldsOf(ts[i]) })
		return cols, rows, err
	case "category":
		cs, err := t.categories(ctx)
		ids := make([]string, len(cs))
		for i, x := range cs {
			ids[i] = "category/" + x.Name
		}
		cols, rows := tableRows(CategoryTable(cs), ids, func(i int) [][2]string { return fieldsOf(cs[i]) })
		return cols, rows, err
	case "guard":
		conf, _, _, err := t.config()
		if err != nil {
			return textRows("guard", nil, err)
		}
		gs, err := guardSettings(conf, nil)
		if err != nil {
			return textRows("guard", nil, err)
		}
		st, err := t.GuardStatusOf(ctx, gs)
		return textRows("guard", st, err)
	}
	v, err := t.ConfigShow()
	return textRows("config", v, err)
}

// model is tb's table, its rows read the first time.
func (a *tuiApp) model(tb *tab) *otable.Model {
	if tb.model != nil {
		return tb.model
	}
	cols, rows, err := a.rowsOf(tb.noun)
	tb.err, tb.rows = "", map[string]tuiRow{}
	if err != nil {
		tb.err = err.Error()
	}
	var trs []otable.Row
	for _, r := range rows {
		tb.rows[r.ID] = r
		cells := map[string]any{}
		for i, c := range r.Cells {
			cells["c"+strconv.Itoa(i)] = c
		}
		trs = append(trs, otable.Row{ID: r.ID, Scope: tb.noun, Cells: cells})
	}
	tb.model = otable.New(cols, trs)
	tb.model.MatchMode = a.match
	return tb.model
}

// focused is tb's focused row.
func (a *tuiApp) focused(tb *tab) (tuiRow, bool) {
	r, ok := a.model(tb).FocusedRow()
	if !ok {
		return tuiRow{}, false
	}
	tr, ok := tb.rows[r.ID]
	return tr, ok
}

// reload forgets every list's rows, so each is read again when drawn.
func (a *tuiApp) reload() {
	for _, tb := range a.tabs {
		tb.model = nil
	}
}

// openDetail opens the focused row's fields, one per line.
func (a *tuiApp) openDetail(tb *tab) {
	r, ok := a.focused(tb)
	if !ok {
		a.note("info", "no "+tb.noun+" row to show")
		return
	}
	var rows []otable.Row
	for i, f := range r.Fields {
		rows = append(rows, otable.Row{ID: strconv.Itoa(i), Cells: map[string]any{"field": f[0], "value": f[1]}})
	}
	a.detail = otable.New([]otable.Column{{Key: "field", Title: "field", Width: 16}, {Key: "value", Title: "value"}}, rows)
	a.detail.MatchMode = a.match
	a.detailTitle = r.Label
}

// openOutput opens what a verb printed, one row per line.
func (a *tuiApp) openOutput(title, out string) {
	var rows []otable.Row
	for i, line := range strings.Split(strings.TrimRight(out, "\n"), "\n") {
		rows = append(rows, otable.Row{ID: strconv.Itoa(i), Cells: map[string]any{"line": line}})
	}
	a.detail = otable.New([]otable.Column{{Key: "line", Title: title}}, rows)
	a.detail.MatchMode = a.match
	a.detailTitle = title
}

// request is the call a key makes of v: the row's args, and the focused
// row as --target (and its label) when v targets the shown list's noun.
func (a *tuiApp) request(v *verb, args map[string]any) (request, string) {
	r := request{args: verbArgs{}, yes: true}
	for k, x := range args {
		r.args[k] = x
	}
	tb := a.tab()
	if v.targetNoun() != tb.noun || !slices.Contains(listNouns, tb.noun) {
		return r, ""
	}
	row, ok := a.focused(tb)
	if !ok {
		return r, ""
	}
	r.target = row.ID
	return r, row.Label
}

// runVerb is a key's verb: list shows its noun's list, torrent.find sets
// the torrent list's filter words (none given: type them), app.quit quits,
// yank copies, a verb that asks first asks, any other runs and shows
// what it printed.
func (a *tuiApp) runVerb(s core.State, v *verb, args map[string]any) (core.State, []core.Effect) {
	switch {
	case v.key() == "app.quit":
		return s, []core.Effect{core.QuitEffect{}}
	case v.Name == "list" && a.tabOf(v.Noun) != nil:
		tb := a.tabOf(v.Noun)
		tb.model = nil
		a.show(tb)
		return s, nil
	case v.key() == strings.Join(filterCommand, "."):
		terms, ok := args["terms"]
		if !ok {
			a.wordsEdit = a.words
			return pageMode(s, modeWords), nil
		}
		a.findWords(fmt.Sprint(terms))
		return s, nil
	case v.Name == "yank":
		return s, a.yank(v, args)
	case v.Confirm != "":
		r, label := a.request(v, args)
		if r.target == "" && !deleteSelects(r.args) {
			a.note("error", v.key()+" needs a focused "+v.targetNoun()+" row")
			return s, nil
		}
		q := strings.ReplaceAll(v.Confirm, "{{label}}", (&call{label: label, args: r.args}).confirmLabel())
		a.pending = &pendingVerb{v: v, args: args, question: q}
		return openModal(s, modalConfirm, modeConfirm, nil), nil
	}
	return a.withDetail(s, func() { a.exec(v, args) }), nil
}

// findWords makes words the torrent list's filter words and shows it.
func (a *tuiApp) findWords(words string) {
	a.words = strings.TrimSpace(words)
	tb := a.tabOf("torrent")
	tb.model = nil
	a.show(tb)
	if a.model(tb); tb.err == "" {
		if a.words == "" {
			a.note("info", "every torrent")
		} else {
			a.note("info", "filter words: "+a.words)
		}
	}
}

// exec runs v and opens what it printed; a change reads the lists again.
func (a *tuiApp) exec(v *verb, args map[string]any) {
	r, label := a.request(v, args)
	out, err := a.t.do(context.Background(), v, r, label)
	if err != nil {
		a.note("error", v.Noun+" "+v.Name+": "+err.Error())
		return
	}
	if v.History == historyChange {
		a.reload()
	}
	a.note("success", v.Noun+" "+v.Name+" done")
	if strings.TrimSpace(out) != "" {
		a.openOutput(v.Noun+" "+v.Name, out)
	}
}

// yank copies the verb's answer (a row's label) to the clipboard (OSC 52).
func (a *tuiApp) yank(v *verb, args map[string]any) []core.Effect {
	r, label := a.request(v, args)
	a.t.human = false
	out, err := a.t.do(context.Background(), v, r, label)
	a.t.human = true
	var text string
	if err == nil {
		err = json.Unmarshal([]byte(out), &text)
	}
	switch {
	case err != nil:
		a.note("error", v.Noun+" "+v.Name+": "+err.Error())
		return nil
	case text == "":
		a.note("info", "nothing to copy")
		return nil
	}
	a.note("success", "copied "+text)
	return []core.Effect{core.CustomEffect{Kind: "clipboard", Data: text}}
}

// --- engine -------------------------------------------------------------

var motionIDs = []string{"motion.down", "motion.up", "motion.top", "motion.bottom", "motion.page.down", "motion.page.up",
	"motion.half.down", "motion.half.up", "motion.scroll.down", "motion.scroll.up"}

func pageMode(s core.State, mode string) core.State {
	f := s.Pages[pageID]
	f.Mode = mode
	return s.WithActiveFrame(f)
}

func (a *tuiApp) engine() *core.Engine {
	e := core.NewEngine(a.km)
	h := func(id string, f func(s core.State, c core.Command) (core.State, []core.Effect)) {
		e.Handle(id, func(s core.State, c core.Command) core.StepResult {
			s, eff := f(s, c)
			return core.Next(s, eff...)
		})
	}
	tableCmd := func(s core.State, c core.Command) (core.State, []core.Effect) {
		m := a.model(a.tab())
		m.PageSize = a.pageRows()
		m.HandleCommand(c)
		return s, nil
	}
	for _, id := range motionIDs {
		h(id, tableCmd)
		e.HandleScope(modeDetail, id, func(s core.State, c core.Command) core.StepResult {
			if a.detail != nil {
				a.detail.PageSize = a.windowRows()
				a.detail.HandleCommand(c)
			}
			return core.Next(s)
		})
	}
	edit := func(get func() string, put func(string)) (insert, backspace func(core.State, core.Command) (core.State, []core.Effect)) {
		return func(s core.State, c core.Command) (core.State, []core.Effect) {
				put(get() + c.Arg("text"))
				return s, nil
			}, func(s core.State, _ core.Command) (core.State, []core.Effect) {
				put(dropLast(get()))
				return s, nil
			}
	}
	filterInsert, filterBack := edit(func() string { return a.model(a.tab()).Query }, func(q string) { a.model(a.tab()).Filter(q, "") })
	wordsInsert, wordsBack := edit(func() string { return a.wordsEdit }, func(q string) { a.wordsEdit = q })
	for id, f := range map[string]func(s core.State, c core.Command) (core.State, []core.Effect){
		"noun.next": func(s core.State, _ core.Command) (core.State, []core.Effect) {
			a.cur = (a.cur + 1) % len(a.tabs)
			return s, nil
		},
		"noun.prev": func(s core.State, _ core.Command) (core.State, []core.Effect) {
			a.cur = (a.cur + len(a.tabs) - 1) % len(a.tabs)
			return s, nil
		},
		"list.reload": func(s core.State, _ core.Command) (core.State, []core.Effect) {
			a.reload()
			a.note("success", "read the rows again")
			return s, nil
		},
		"row.show": func(s core.State, _ core.Command) (core.State, []core.Effect) {
			return a.withDetail(s, func() { a.openDetail(a.tab()) }), nil
		},
		"filter.start": func(s core.State, _ core.Command) (core.State, []core.Effect) { return pageMode(s, modeFilter), nil },
		"filter.clear": func(s core.State, _ core.Command) (core.State, []core.Effect) {
			a.model(a.tab()).Filter("", "")
			return s, nil
		},
		"filter.insert":    filterInsert,
		"filter.backspace": filterBack,
		"filter.accept":    func(s core.State, _ core.Command) (core.State, []core.Effect) { return pageMode(s, modeNormal), nil },
		"filter.cancel": func(s core.State, _ core.Command) (core.State, []core.Effect) {
			a.model(a.tab()).Filter("", "")
			return pageMode(s, modeNormal), nil
		},
		"words.insert":    wordsInsert,
		"words.backspace": wordsBack,
		"words.accept": func(s core.State, _ core.Command) (core.State, []core.Effect) {
			a.findWords(a.wordsEdit)
			return pageMode(s, modeNormal), nil
		},
		"words.cancel": func(s core.State, _ core.Command) (core.State, []core.Effect) { return pageMode(s, modeNormal), nil },
		"detail.close": func(s core.State, _ core.Command) (core.State, []core.Effect) {
			a.detail = nil
			return closeModal(s, modalDetail), nil
		},
		"confirm.accept": func(s core.State, _ core.Command) (core.State, []core.Effect) {
			p := a.pending
			a.pending = nil
			s = closeModal(s, modalConfirm)
			if p == nil {
				return s, nil
			}
			return a.withDetail(s, func() { a.exec(p.v, p.args) }), nil
		},
		"confirm.cancel": func(s core.State, _ core.Command) (core.State, []core.Effect) {
			if a.pending != nil {
				a.note("info", "declined: "+a.pending.question)
			}
			a.pending = nil
			return closeModal(s, modalConfirm), nil
		},
		"help.open": a.helpOpen,
	} {
		h(id, f)
	}
	for _, id := range helpCmdIDs {
		e.HandleScope(modeHelp, id, func(s core.State, c core.Command) core.StepResult {
			s, eff := a.helpCmd(s, c)
			return core.Next(s, eff...)
		})
	}
	for _, v := range a.t.verbs() {
		h(v.key(), func(s core.State, c core.Command) (core.State, []core.Effect) { return a.runVerb(s, v, c.Args) })
	}
	return e
}

// withDetail runs f and opens the detail window when f filled it.
func (a *tuiApp) withDetail(s core.State, f func()) core.State {
	before := a.detail
	f()
	if a.detail != nil && a.detail != before {
		return openModal(s, modalDetail, modeDetail, nil)
	}
	return s
}

func dropLast(s string) string {
	if r := []rune(s); len(r) > 0 {
		return string(r[:len(r)-1])
	}
	return s
}

func openModal(s core.State, id, mode string, data any) core.State {
	s = closeModal(s, id)
	s.Modals = append(slices.Clone(s.Modals), core.Frame{ID: id, Kind: core.FrameModal, Mode: mode, FocusID: id, Data: data})
	return s
}

func closeModal(s core.State, id string) core.State {
	if i := slices.IndexFunc(s.Modals, func(f core.Frame) bool { return f.ID == id }); i >= 0 {
		s.Modals = slices.Delete(slices.Clone(s.Modals), i, i+1)
	}
	return s
}

// shell is the tea shell over the engine and the view. A clipboard effect
// becomes the terminal's OSC 52 copy.
func (a *tuiApp) shell() *otea.Shell {
	s := core.NewState(core.Frame{ID: pageID, FocusID: nodeTable, Mode: modeNormal})
	sh := otea.New(a.engine(), s, a.view, a.theme)
	sh.OnCustom = func(e core.CustomEffect) tea.Cmd {
		if text, ok := e.Data.(string); ok && e.Kind == "clipboard" {
			return tea.SetClipboard(text)
		}
		return nil
	}
	return sh
}

// --- view ---------------------------------------------------------------

// pageRows is how many table rows the page shows: the screen less the tab
// line, the panel's frame and header, the filter, status and footer lines.
func (a *tuiApp) pageRows() int { return max(a.h-7, 1) }

// windowRows is how many rows a window (detail, help) shows: 85% of the
// screen less its frame, header and footer.
func (a *tuiApp) windowRows() int { return max(a.h*85/100-5, 1) }

func textLine(t, tone string) ui.ViewNode {
	return ui.ViewNode{Kind: ui.KindText, Tone: tone, Props: map[string]any{"text": t}}
}

func clipText(s string, w int) string {
	if r := []rune(s); w > 1 && len(r) > w {
		return string(r[:w-1]) + "…"
	}
	return s
}

// tabLine names every list, the shown one marked.
func (a *tuiApp) tabLine() ui.ViewNode {
	line := " o-qbt  "
	var spans []ui.ToneSpan
	for i, tb := range a.tabs {
		name := " " + tb.noun + " "
		from := len([]rune(line))
		line += name
		if i == a.cur {
			spans = append(spans, ui.ToneSpan{From: from, To: from + len([]rune(name)), Tone: "badge.accent"})
		}
	}
	n := textLine(clipText(line, a.w), "title")
	n.Props["spans"] = spans
	return n
}

func (a *tuiApp) view(s core.State) ui.ViewNode {
	if s.Width > 0 && s.Height > 0 {
		a.w, a.h = s.Width, s.Height
	}
	tb := a.tab()
	m := a.model(tb)
	m.PageSize = a.pageRows()
	tv := m.View(nodeTable)
	title := fmt.Sprintf("%s · %d of %d rows", tb.noun, m.FilteredCount(), len(m.Rows))
	if tb.noun == "torrent" && a.words != "" {
		title += " · words: " + a.words
	}
	panel := ui.ViewNode{ID: "list", Kind: ui.KindPanel, Border: true, Title: title, Box: layout.Constraints{Flex: 1}, Children: []ui.ViewNode{tv}}
	kids := []ui.ViewNode{a.tabLine(), panel}
	page := s.Pages[pageID]
	if page.Mode == modeFilter || m.Query != "" {
		line := "/" + m.Query
		if page.Mode == modeFilter {
			line += "▏"
		}
		kids = append(kids, textLine(line, "accent"))
	}
	if page.Mode == modeWords {
		kids = append(kids, textLine("words: "+a.wordsEdit+"▏", "accent"))
	}
	status, tone := a.status, a.tone
	if tb.err != "" {
		status, tone = tb.err, "error"
	} else if status == "" && len(m.Rows) == 0 {
		status, tone = "no "+tb.noun+" rows", "muted"
	}
	kids = append(kids, textLine(clipText(status, a.w), tone))
	if a.set.Bool("footer.hints", true) {
		chain := append(tv.ContextFrames(), core.ContextFrame{Scope: "app"})
		kids = append(kids, textLine(clipText(a.modeHints(page.Mode, chain, nil), a.w), "muted"))
	}
	root := ui.ViewNode{ID: "root", Kind: ui.KindVStack, Children: []ui.ViewNode{{ID: "page", Kind: ui.KindVStack, Scope: "page", Children: kids}}}
	for _, f := range s.Modals {
		switch {
		case f.ID == modalHelp:
			if a.helpT != nil {
				root.Children = append(root.Children, a.helpView(f))
			}
		case f.ID == modalDetail && a.detail != nil:
			a.detail.PageSize = a.windowRows()
			root.Children = append(root.Children, ui.ViewNode{ID: "detail.overlay", Kind: ui.KindOverlay, Scope: modeDetail, Title: clipText(a.detailTitle, a.w*85/100-4),
				Props: map[string]any{"widthPct": 85, "heightPct": 85}, Children: []ui.ViewNode{a.detail.View(modalDetail)}})
		case f.ID == modalConfirm && a.pending != nil:
			kids := []ui.ViewNode{textLine(a.pending.question, "warning")}
			if a.set.Bool("footer.hints", true) {
				kids = append(kids, textLine(a.modeHints(modeConfirm, []core.ContextFrame{{Scope: modeConfirm}}, nil), "muted"))
			}
			root.Children = append(root.Children, ui.ViewNode{ID: "confirm.overlay", Kind: ui.KindOverlay, Scope: modeConfirm, Title: "Confirm",
				Props: map[string]any{"widthPct": 60, "heightPct": 20}, Children: kids})
		}
	}
	return root
}

// modeHints lists "keys hint" for each row of mode that has a hint, runs
// one of cmds (any command when cmds is nil) and wins its keys under chain
// now: the footer comes from the bindings.
func (a *tuiApp) modeHints(mode string, chain []core.ContextFrame, cmds []string) string {
	if a.km == nil {
		return ""
	}
	if mode == "" {
		mode = modeNormal
	}
	var out []string
	seen := map[string]bool{}
	for _, b := range a.bindings {
		if b.Mode != mode || b.Hint == "" || len(b.Keys) == 0 || seen[b.Command] || (cmds != nil && !slices.Contains(cmds, b.Command)) {
			continue
		}
		q := core.KeyQuery{Chain: chain, Mode: mode}
		var res core.Resolution
		for _, k := range b.Keys {
			q.Key, q.Text = k, core.KeyText(k)
			res = a.km.Resolve(q)
			q.Input = res.Input
		}
		if res.Outcome == core.Matched && res.Command != nil && res.Command.ID == b.Command {
			seen[b.Command] = true
			out = append(out, strings.Join(b.Keys, " ")+" "+strings.ToLower(b.Hint))
		}
	}
	return strings.Join(out, " · ")
}

// --- running ------------------------------------------------------------

// isTerminal reports whether stdin and stdout are a terminal.
func (t *Tool) isTerminal() bool {
	if t.Terminal != nil {
		return t.Terminal()
	}
	// A character device is not enough: /dev/null is one.
	return term.IsTerminal(os.Stdin.Fd()) && term.IsTerminal(os.Stdout.Fd())
}

// opensTUI reports whether a bare o-qbt opens the TUI: no words, a
// terminal, and tui.open-at-terminal on.
func (t *Tool) opensTUI(cfg userConfig, args []string) bool {
	return len(args) == 0 && t.isTerminal() && cfg.Settings.Bool("tui.open-at-terminal", true)
}

// runTUI is a bare o-qbt: the TUI (opensTUI), else the command list and
// exit 1, as before the TUI existed.
func (t *Tool) runTUI(app *oden.App, args []string) error {
	cfg := loadConfig(t.ConfigDir())
	if !t.opensTUI(cfg, args) {
		if len(args) > 0 {
			return oden.ErrNotFound
		}
		app.Help(t.Stderr)
		return &oden.ExitError{Code: 1}
	}
	_, err := tea.NewProgram(newTUI(t, cfg).shell(), tea.WithInput(t.Stdin), tea.WithOutput(t.Stdout)).Run()
	return err
}
