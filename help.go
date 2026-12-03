package main

import (
	"slices"
	"strconv"

	"ofam.dev/ochazuke/core"
	"ofam.dev/ochazuke/ui"
	otable "ofam.dev/ochazuke/widgets/table"
)

// The ? window lists the bindings that resolve where it was opened (the
// library's bindings.HelpView). A table.Model owns its cursor, window and
// filter, so its motions, paging and / filter are the library's own: the
// window only routes commands to the model and draws it. (Copied from
// o-inventory's help.go, itself adapted from o-json's.)

// helpCmdIDs are the commands the help window answers; its footer lists
// the keys bound to them.
var helpCmdIDs = []string{"motion.down", "motion.up", "motion.top", "motion.bottom", "motion.page.down", "motion.page.up",
	"motion.half.down", "motion.half.up", "motion.scroll.down", "motion.scroll.up", "help.close",
	"filter.start", "filter.clear", "help.filter.insert", "help.filter.backspace", "help.filter.accept", "help.filter.cancel"}

func (a *tuiApp) helpOpen(s core.State, _ core.Command) (core.State, []core.Effect) {
	f := s.ActiveFrame()
	mode := f.Mode
	if mode == "" {
		mode = modeNormal
	}
	q := core.KeyQuery{Chain: ui.ContextChain(a.view(s), f.FocusID, nil), Mode: mode}
	a.helpT = helpTable(a.help.HelpView(modalHelp, q))
	a.helpT.MatchMode, a.helpT.PageSize = a.match, a.windowRows()
	return openModal(s, modalHelp, modeHelp, nil), nil
}

// helpTable rebuilds the rows bindings.HelpView drew as a stateful table.
// Workaround: the library returns only the drawn node; a stateful help
// model there would remove this (the same workaround as o-json's).
func helpTable(n ui.ViewNode) *otable.Model {
	var cols []otable.Column
	colsIn, _ := n.Props["columns"].([]any)
	for _, c := range colsIn {
		m, _ := c.(map[string]any)
		col := otable.Column{}
		col.Key, _ = m["key"].(string)
		col.Title, _ = m["title"].(string)
		col.Width, _ = m["width"].(int)
		col.Align, _ = m["align"].(string)
		cols = append(cols, col)
	}
	var rows []otable.Row
	rowsIn, _ := n.Props["rows"].([]any)
	for i, r := range rowsIn {
		cells, _ := r.([]any)
		row := otable.Row{ID: strconv.Itoa(i), Cells: map[string]any{}}
		for j, c := range cols {
			if j < len(cells) {
				row.Cells[c.Key] = cells[j]
			}
		}
		rows = append(rows, row)
	}
	return otable.New(cols, rows)
}

func (a *tuiApp) helpCmd(s core.State, c core.Command) (core.State, []core.Effect) {
	m := a.helpT
	if m == nil {
		return s, nil
	}
	switch c.ID {
	case "help.close":
		a.helpT = nil
		return closeModal(s, modalHelp), nil
	case "filter.start":
		return setModalMode(s, modalHelp, modeHelpFilter), nil
	case "filter.clear":
		m.Filter("", "")
	case "help.filter.insert":
		m.Filter(m.Query+c.Arg("text"), "")
	case "help.filter.backspace":
		m.Filter(dropLast(m.Query), "")
	case "help.filter.accept":
		return setModalMode(s, modalHelp, modeHelp), nil
	case "help.filter.cancel":
		m.Filter("", "")
		return setModalMode(s, modalHelp, modeHelp), nil
	default:
		m.PageSize = a.windowRows()
		m.HandleCommand(c)
	}
	return s, nil
}

func setModalMode(s core.State, id, mode string) core.State {
	if i := slices.IndexFunc(s.Modals, func(f core.Frame) bool { return f.ID == id }); i >= 0 {
		s.Modals = slices.Clone(s.Modals)
		s.Modals[i].Mode = mode
	}
	return s
}

func (a *tuiApp) helpView(f core.Frame) ui.ViewNode {
	m := a.helpT
	tv := m.View(modalHelp)
	kids := []ui.ViewNode{}
	if f.Mode == modeHelpFilter || m.Query != "" {
		line := "/" + m.Query
		if f.Mode == modeHelpFilter {
			line += "▏"
		}
		kids = append(kids, textLine(line, "accent"))
	}
	kids = append(kids, tv)
	if a.set.Bool("help.hints", true) {
		hints := a.modeHints(f.Mode, append(tv.ContextFrames(), core.ContextFrame{Scope: modeHelp}), helpCmdIDs)
		kids = append(kids, textLine(clipText(hints, max(a.w*85/100-4, 1)), "muted"))
	}
	return ui.ViewNode{ID: "help.overlay", Kind: ui.KindOverlay, Scope: modeHelp, Title: "Help · keys active where you were",
		Props: map[string]any{"widthPct": 85, "heightPct": 85}, Children: kids}
}
