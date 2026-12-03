package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
)

// The nouns and their verbs. Lists are torrent (row id = the hash, what
// --target takes) and category (row id category/NAME); app rows answers
// both as JSON Lines. tracker rows are one torrent's (tracker list). A
// --target is revealed by reading its noun's rows, so a confirmation reads
// the row's label and an unknown id is an error. Each noun also has the
// standard verbs it had in ochazuke v0 (things.go).

// nouns are this tool's nouns, mounted as commands, in catalog order.
var nouns = []string{"app", "torrent", "tracker", "transfer", "guard", "category", "config"}

// listNouns are the nouns with rows.
var listNouns = []string{"torrent", "category"}

// Namespace is the namespace a host mounts o-qbt's catalog under: its
// schema kinds and command ids are qbt.NAME.
const Namespace = "qbt"

var (
	allParam   = param{Name: "all", Type: "boolean", Description: "every torrent instead of --target HASH"}
	limitParam = param{Name: "limit", Type: "string", Description: "allowance: how far free space may drop below the baseline: bytes, or a number with K, M, G or T (default 10G)"}
)

// verbs is every verb of every noun: the named ones, then the standard
// ones a noun kept from ochazuke v0.
func (t *Tool) verbs() []*verb {
	if t.table != nil {
		return t.table
	}
	var out []*verb
	add := func(noun string, vs ...verb) {
		for i := range vs {
			v := vs[i]
			v.Noun = noun
			out = append(out, &v)
		}
	}
	add("app", t.appVerbs()...)
	add("torrent", t.torrentVerbs()...)
	add("torrent", t.filterVerbs()...)
	add("tracker", t.trackerVerbs()...)
	add("tracker", t.trackerFilterVerbs()...)
	add("transfer", t.transferVerbs()...)
	add("guard", t.guardVerbs()...)
	add("guard", t.diskVerb())
	add("category", t.categoryVerbs()...)
	add("config", t.configVerbs()...)
	out = append(out, t.standardVerbs(out)...)
	slices.SortStableFunc(out, func(a, b *verb) int {
		if c := slices.Index(nouns, a.Noun) - slices.Index(nouns, b.Noun); c != 0 {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	t.table = out
	return out
}

// verbOf is noun's verb name, nil when there is none.
func (t *Tool) verbOf(noun, name string) *verb {
	for _, v := range t.verbs() {
		if v.Noun == noun && v.Name == name {
			return v
		}
	}
	return nil
}

// nounVerbs are noun's verbs.
func (t *Tool) nounVerbs(noun string) []*verb {
	var out []*verb
	for _, v := range t.verbs() {
		if v.Noun == noun {
			out = append(out, v)
		}
	}
	return out
}

func (t *Tool) appVerbs() []verb {
	return []verb{
		{Name: "info", History: historyFetch, Params: outputParams(),
			Summary: "the credentials test: log in once and read the version, Web API version, build, speeds and free disk; changes nothing",
			Run: func(c *call) (any, error) {
				cl, err := t.api()
				if err != nil {
					return nil, err
				}
				i, err := AppInfo(c.ctx, cl)
				return t.present(c, i, InfoTable(i), err)
			}},
		{Name: "prefs", History: historyFetch,
			Summary: "selected preferences: save and temp paths, max active downloads/uploads/torrents, dl/up limits (bytes/s)",
			Run: func(c *call) (any, error) {
				cl, err := t.api()
				if err != nil {
					return nil, err
				}
				return t.answer(Prefs(c.ctx, cl))
			}},
		{Name: "rows", History: historyFetch,
			Summary: "every list's rows in one call, JSON Lines {noun, id, label} for torrent and category (the catalog's state)",
			Run: func(c *call) (any, error) {
				var out jsonLines
				for _, noun := range listNouns {
					rows, err := t.rowsOf(c.ctx, noun)
					if err != nil {
						return nil, err
					}
					for _, row := range rows {
						out = append(out, stateRow{Noun: noun, ID: row.ID, Label: row.Label})
					}
				}
				return out, nil
			}},
		// quit closes the TUI; on the command line there is nothing to close.
		{Name: "quit", History: historyAction, Summary: "close the TUI (on the command line it answers true)",
			Run: func(*call) (any, error) { return true, nil }},
	}
}

// stateRow is one row of app rows.
type stateRow struct {
	Noun  string `json:"noun"`
	ID    string `json:"id"`
	Label string `json:"label"`
}

// hashes is what a torrent verb acts on: --target's hash, or all.
func (c *call) hashes(verb string) (string, error) {
	all := c.args.on("all")
	switch {
	case all && c.target != "":
		return "", fmt.Errorf("torrent %s: --target or --all, not both", verb)
	case all:
		return "all", nil
	case c.target == "":
		return "", fmt.Errorf("torrent %s needs --target HASH (o qbt torrent list) or --all", verb)
	}
	return c.target, nil
}

// listTorrents answers a torrent list-like verb: the rows (a host's
// --json), else the torrents in --format.
func (t *Tool) listTorrents(c *call) (any, error) {
	q, err := torrentQuery(c.args)
	if err != nil {
		return nil, err
	}
	ts, err := t.torrents(c.ctx, q)
	if err != nil {
		return nil, err
	}
	return t.present(c, torrentRowsOf(ts), TorrentTable(ts, t.loc()), nil)
}

func (t *Tool) torrentVerbs() []verb {
	list := append(queryParams(true), outputParams()...)
	vs := []verb{
		{Name: "list", History: historyFetch, Params: list,
			Summary: "the torrent rows: {id: hash, label: \"status  progress%  name\", data: {status, progress, size, dlspeed, eta, category, added_on, completed_on, save_path}}; --filter, --category, --tag, --sort, --reverse, --limit are torrents/info's query; --format, --columns, --out render them (a host's --json without --format gets the rows)",
			Run:     t.listTorrents},
		// export writes --out FILE: a change; list prints (its --out is optional).
		{Name: "export", History: historyChange, Params: list,
			Summary: "write the torrents to --out FILE in --format (default from the extension, else json); takes torrent list's query and --columns",
			Run: func(c *call) (any, error) {
				if c.args.str("out") == "" {
					return nil, errors.New("torrent export needs --out FILE (the format follows its extension, else --format, else json)")
				}
				return t.listTorrents(c)
			}},
		{Name: "summary", History: historyFetch, Params: append(queryParams(true)[:3], outputParams()...),
			Summary: "count and total size per state, the total last, one table: [{state, count, size}]; takes --filter, --category, --tag",
			Run: func(c *call) (any, error) {
				q, err := torrentQuery(c.args)
				if err != nil {
					return nil, err
				}
				ts, err := t.torrents(c.ctx, q)
				ss := Summarize(ts)
				return t.present(c, ss, SummaryTable(ss), err)
			}},
		{Name: "overview", History: historyFetch, Params: outputParams()[:2],
			Summary: "one screen: totals (torrents, active, seeding, downloading, paused, errored, size, speeds, free space, the guard), counts and size per state, top 5 by download and upload speed, the 5 oldest unfinished, categories; json is {totals, states, top_download, top_upload, oldest_unfinished, categories}",
			Run: func(c *call) (any, error) {
				cl, err := t.api()
				if err != nil {
					return nil, err
				}
				ts, err := Torrents(c.ctx, cl, TorrentQuery{})
				if err != nil {
					return nil, err
				}
				st, err := MainState(c.ctx, cl)
				if err != nil {
					return nil, err
				}
				g, err := t.guardState(st.Free)
				if err != nil {
					return nil, err
				}
				o := Overviews(ts, st, g)
				return t.present(c, o, OverviewView{O: o, Loc: t.loc()}, nil)
			}},
		{Name: "show", History: historyFetch, Summary: "one torrent's info and properties: --target HASH",
			Run: func(c *call) (any, error) {
				hash, err := c.hashes("show")
				if err != nil {
					return nil, err
				}
				cl, err := t.api()
				if err != nil {
					return nil, err
				}
				return t.answer(TorrentShow(c.ctx, cl, hash))
			}},
	}
	for _, x := range []struct{ verb, desc string }{
		{"pause", "stop --target HASH or --all (torrents/stop, else v4's torrents/pause)"},
		{"resume", "start --target HASH or --all (torrents/start, else v4's torrents/resume)"},
		{"recheck", "recheck --target HASH or --all"},
	} {
		vs = append(vs, verb{Name: x.verb, Summary: x.desc, History: historyChange, Params: []param{allParam},
			Run: func(c *call) (any, error) { return t.torrentAct(c, x.verb) }})
	}
	return append(vs, verb{Name: "delete", History: historyChange, Destructive: true, Confirm: "Delete torrent {{label}}?",
		Params: append([]param{
			{Name: "files", Type: "boolean", Description: "delete the downloaded data as well"},
			{Name: "hashes", Type: "string", Description: "comma-separated hashes to remove instead of --target"},
			{Name: "status", Type: "string", Description: "only torrents in exactly this status (missingFiles, error, ...)"},
		}, queryParams(true)[:3]...),
		Summary: "remove --target HASH, or a selection (--hashes H1,H2; --status STATUS, the exact qBittorrent state; --filter, --category, --tag), from qBittorrent in batches of 200; --files deletes their data too (asks first; --yes skips the question)",
		Run:     t.torrentDelete})
}

// torrentAct is pause, resume or recheck.
func (t *Tool) torrentAct(c *call, verb string) (any, error) {
	h, err := c.hashes(verb)
	if err != nil {
		return nil, err
	}
	cl, err := t.api()
	if err != nil {
		return nil, err
	}
	var path string
	switch verb {
	case "pause":
		path, err = cl.Pause(c.ctx, h)
	case "resume":
		path, err = cl.Resume(c.ctx, h)
	default:
		path = "/api/v2/torrents/recheck"
		err = cl.Post(c.ctx, path, url.Values{"hashes": {h}})
	}
	return t.answer(Message{Message: fmt.Sprintf("%s %s (%s)", verb, h, path)}, err)
}

// deleteSelects reports whether args select torrents for delete by
// --hashes or a query rather than --target.
func deleteSelects(a verbArgs) bool {
	for _, k := range []string{"hashes", "status", "filter", "category", "tag"} {
		if a.has(k) {
			return true
		}
	}
	return false
}

// deleteBatch is how many hashes one torrents/delete request carries.
var deleteBatch = 200

func (t *Tool) torrentDelete(c *call) (any, error) {
	files := c.args.on("files")
	what := "kept their files"
	if files {
		what = "deleted their files"
	}
	var hs []string
	if deleteSelects(c.args) {
		if c.target != "" {
			return nil, errors.New("torrent delete: --target or a selection (--hashes, --status, --filter, --category, --tag), not both")
		}
		if v := c.args.str("hashes"); v != "" {
			hs = strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == '|' })
		} else {
			q, err := torrentQuery(c.args)
			if err != nil {
				return nil, err
			}
			ts, err := t.torrents(c.ctx, q)
			if err != nil {
				return nil, err
			}
			state := c.args.str("status")
			for _, x := range ts {
				if state == "" || x.Status == state {
					hs = append(hs, x.Hash)
				}
			}
		}
	} else {
		h, err := c.hashes("delete")
		if err == nil && h == "all" {
			err = errors.New("torrent delete takes --target HASH or a selection, never --all")
		}
		if err != nil {
			return nil, err
		}
		hs = []string{h}
	}
	cl, err := t.api()
	if err != nil {
		return nil, err
	}
	done := 0
	for chunk := range slices.Chunk(hs, deleteBatch) {
		if err := cl.Post(c.ctx, "/api/v2/torrents/delete", url.Values{"hashes": {strings.Join(chunk, "|")}, "deleteFiles": {strconv.FormatBool(files)}}); err != nil {
			return nil, fmt.Errorf("torrent delete: %d of %d removed: %w", done, len(hs), err)
		}
		done += len(chunk)
		if len(hs) > deleteBatch && t.Stderr != nil {
			fmt.Fprintf(t.Stderr, "deleted %d/%d\n", done, len(hs))
		}
	}
	if len(hs) == 1 {
		return t.answer(Message{Message: "deleted torrent " + hs[0] + ", " + strings.Replace(what, "their", "its", 1)}, nil)
	}
	return t.answer(Message{Message: fmt.Sprintf("deleted %d torrents, %s", len(hs), what)}, nil)
}

// trackersOf is every tracker of the torrents c's query selects, one
// request per torrent through the pool, with a progress line on stderr.
func (t *Tool) trackersOf(c *call) ([][]Tracker, error) {
	q, err := torrentQuery(c.args)
	if err != nil {
		return nil, err
	}
	cl, err := t.api()
	if err != nil {
		return nil, err
	}
	ts, err := Torrents(c.ctx, cl, q)
	if err != nil {
		return nil, err
	}
	trs, err := TrackersOf(c.ctx, cl, ts, func(done, total int) {
		fmt.Fprintf(t.Stderr, "\rtrackers: %d/%d torrents", done, total)
	})
	if len(ts) > 0 {
		fmt.Fprintln(t.Stderr)
	}
	return trs, err
}

func (t *Tool) trackerVerbs() []verb {
	query := append(queryParams(true)[:3], outputParams()...)
	return []verb{
		{Name: "list", History: historyFetch,
			Params:  append([]param{{Name: "full-url", Type: "boolean", Description: "data.url and the url column carry the whole announce URL, passkey included (for the owner only)"}}, outputParams()...),
			Summary: "one torrent's trackers, without DHT/PeX/LSD: --target HASH; rows {id: host, label: \"host  status\", data: {url, status, tier, peers, seeds, leeches, msg}}; url is the scheme and host only (passkeys live in the path) unless --full-url; columns host status tier peers seeds leeches msg (default), url",
			Run: func(c *call) (any, error) {
				if c.target == "" {
					return nil, errors.New("tracker list needs --target HASH (o qbt torrent list)")
				}
				cl, err := t.api()
				if err != nil {
					return nil, err
				}
				trs, err := Trackers(c.ctx, cl, c.target)
				if err != nil {
					return nil, err
				}
				full := c.args.on("full-url")
				rows := trackerRows(trs, full)
				return t.present(c, rows, TrackerTable(rows, full), nil)
			}},
		{Name: "summary", History: historyFetch,
			Params:  append(slices.Clone(query), param{Name: "by", Type: "string", Enum: SummaryKeys, Description: "group by host (default) or name: the tracker table's names (o qbt tracker table), a host no entry owns as itself"}),
			Summary: "one row per tracker host (--by name: per tracker table name) across the torrents --filter, --category, --tag select: [{host, torrents, working, not_working, msg}]; working counts torrents with an entry there in status 2, not_working those with one in status 4 and none working; msg is the host's most common message (60 chars); one request per torrent, 8 at a time, progress on stderr",
			Run: func(c *call) (any, error) {
				trs, err := t.trackersOf(c)
				hs, err := t.summarizeTrackers(c.args, trs, err)
				return t.present(c, hs, TrackerSummaryTable(hs), err)
			}},
		{Name: "hosts", History: historyFetch, Params: query,
			Summary: "the distinct tracker hosts (scheme://host) of the torrents --filter, --category, --tag select, one per line for piping (--format renders a host table)",
			Run: func(c *call) (any, error) {
				trs, err := t.trackersOf(c)
				if err != nil {
					return nil, err
				}
				hosts := TrackerHosts(trs)
				if t.human && c.args.str("format") == "" && c.args.str("out") == "" {
					s := ""
					if len(hosts) > 0 {
						s = strings.Join(hosts, "\n") + "\n"
					}
					t.text = &s
					return hosts, nil
				}
				return t.present(c, hosts, HostsTable(hosts), nil)
			}},
	}
}

func (t *Tool) transferVerbs() []verb {
	return []verb{
		{Name: "info", History: historyFetch, Params: outputParams(),
			Summary: "global speeds, session totals, limits, connection status, alternative limits on or off",
			Run: func(c *call) (any, error) {
				cl, err := t.api()
				if err != nil {
					return nil, err
				}
				x, err := TransferInfo(c.ctx, cl)
				return t.present(c, x, TransferTable(x), err)
			}},
		{Name: "limit", History: historyChange,
			Params: []param{
				{Name: "dl", Type: "integer", Description: "download limit, bytes/s (0 = unlimited)"},
				{Name: "up", Type: "integer", Description: "upload limit, bytes/s (0 = unlimited)"}},
			Summary: "set the global download and/or upload limit in bytes/s (0 = unlimited); prints transfer info",
			Run: func(c *call) (any, error) {
				if !c.args.has("dl") && !c.args.has("up") {
					return nil, errors.New("transfer limit needs --dl N and/or --up N (bytes/s; 0 = unlimited)")
				}
				cl, err := t.api()
				if err != nil {
					return nil, err
				}
				for _, x := range []struct{ name, path string }{{"dl", "/api/v2/transfer/setDownloadLimit"}, {"up", "/api/v2/transfer/setUploadLimit"}} {
					if !c.args.has(x.name) {
						continue
					}
					n := c.args.num(x.name, 0)
					if n < 0 {
						return nil, fmt.Errorf("--%s %d: a limit is 0 (unlimited) or more", x.name, n)
					}
					if err := cl.Post(c.ctx, x.path, url.Values{"limit": {strconv.Itoa(n)}}); err != nil {
						return nil, err
					}
				}
				return t.answer(TransferInfo(c.ctx, cl))
			}},
		{Name: "speed-limits-toggle", History: historyChange,
			Summary: "switch the alternative speed limits on or off; prints transfer info",
			Run: func(c *call) (any, error) {
				cl, err := t.api()
				if err != nil {
					return nil, err
				}
				if err := cl.Post(c.ctx, "/api/v2/transfer/toggleSpeedLimitsMode", nil); err != nil {
					return nil, err
				}
				return t.answer(TransferInfo(c.ctx, cl))
			}},
	}
}

// guardParams are the guard's rule flags.
func guardParams() []param {
	return []param{limitParam,
		{Name: "mode", Type: "string", Enum: GuardModes, Description: "the rule: floor (pause below --min-free, resume above --resume-above) or allowance (pause --limit below the baseline); default config guard.mode, else floor"},
		{Name: "min-free", Type: "string", Description: "floor: pause when free space is below this size (default config guard.minFree, else 5GiB)"},
		{Name: "resume-above", Type: "string", Description: "floor: resume, when the guard paused, once free space is above this size (default config guard.resumeAbove, else 20GiB)"}}
}

// guardVerb is a verb run under the effective guard settings.
func (t *Tool) guardVerb(name, history, summary string, params []param, run func(c *call, gs GuardSettings) (any, error)) verb {
	return verb{Name: name, History: history, Summary: summary, Params: params, Run: func(c *call) (any, error) {
		conf, _, _, err := t.config()
		if err != nil {
			return nil, err
		}
		gs, err := guardSettings(conf, c.args)
		if err != nil {
			return nil, err
		}
		return t.answer(run(c, gs))
	}}
}

func (t *Tool) guardVerbs() []verb {
	// check is the monitor step: it may stop or start downloads and appends
	// to guard.log, so it is a change, as rebase, resume, install and
	// uninstall are.
	return []verb{
		t.guardVerb("check", historyChange, "the monitor step: df the volume over ssh; floor mode (default) stops the downloads (forced downloads too) when free space is below --min-free (5GiB) and starts the ones it stopped above --resume-above (20GiB); allowance mode stops them once free space is more than --limit below the baseline; seeds and torrents stopped by hand are never touched; the marker lists what it stopped; one line to guard.log", guardParams(),
			func(c *call, gs GuardSettings) (any, error) { return t.GuardCheck(c.ctx, gs) }),
		t.guardVerb("show", historyFetch, "the guard's record: the launchd agent, the last guard.log line, the mode and its thresholds (the flags override the settings file's), free space (against the baseline in allowance mode), whether the guard paused; the same value as the status prop, printed for a person", guardParams(),
			func(c *call, gs GuardSettings) (any, error) { return t.GuardStatusOf(c.ctx, gs) }),
		t.guardVerb("rebase", historyChange, "store the current free space as the baseline (or --bytes N) and clear the marker without starting what it lists (guard resume starts it); only allowance mode reads the baseline",
			append(guardParams(), param{Name: "bytes", Type: "integer", Description: "the baseline in bytes instead of the current free space"}),
			func(c *call, gs GuardSettings) (any, error) {
				n := c.args.num("bytes", 0)
				if n < 0 {
					return nil, errors.New("--bytes is a positive byte count")
				}
				return t.GuardRebase(c.ctx, int64(n), gs)
			}),
		t.guardVerb("resume", historyChange, "start the downloads the guard stopped (the marker's list; force start restored) and clear the marker; seeds and torrents stopped by hand are not touched", guardParams(),
			func(c *call, gs GuardSettings) (any, error) { return t.GuardResume(c.ctx, gs) }),
		// status is v0's read of the guard's status prop: guard show's value
		// from the settings file's numbers, always as JSON.
		{Name: "status", History: historyFetch, Summary: "the guard's status prop: guard show's value from the settings file's numbers, as JSON",
			Run: func(c *call) (any, error) {
				th, err := t.thing(c)
				if err != nil {
					return nil, err
				}
				return th["status"], nil
			}},
		{Name: "install", History: historyChange,
			Summary: "write ~/Library/LaunchAgents/" + GuardLabel + ".plist (o-qbt guard check every 300 s and at load), lint it, bootstrap it in gui/UID; idempotent",
			Run:     func(c *call) (any, error) { return t.answer(t.GuardInstall(c.ctx)) }},
		{Name: "uninstall", History: historyChange, Summary: "bootout the agent and remove its plist; the baseline, marker and log stay",
			Run: func(c *call) (any, error) { return t.answer(t.GuardUninstall(c.ctx)) }},
		{Name: "log", History: historyFetch, Summary: "the last --tail N lines of guard.log (default 20)", Positional: []string{"tail"},
			Params: []param{{Name: "tail", Type: "integer", Description: "how many lines (default 20)"}},
			Run:    func(c *call) (any, error) { return t.answer(t.GuardLogTail(c.args.num("tail", 20)), nil) }},
	}
}

func (t *Tool) categoryVerbs() []verb {
	return []verb{{Name: "list", History: historyFetch, Params: outputParams(),
		Summary: "the category rows: {id: category/NAME, label: \"NAME  SAVE_PATH\", data: {name, savePath}}; --format, --columns (name, save_path), --out",
		Run: func(c *call) (any, error) {
			cs, err := t.categories(c.ctx)
			return t.present(c, categoryRowsOf(cs), CategoryTable(cs), err)
		}}}
}

// configVerbs are o-qbt's own config noun (its settings file); the shell's
// config export is the library's (main.go joins the two groups).
func (t *Tool) configVerbs() []verb {
	return []verb{
		{Name: "init", History: historyChange,
			Summary: "write the settings file (url, user admin, empty pass, volume, ssh), mode 600, unless it exists; prints its path",
			Run:     func(*call) (any, error) { return t.answer(t.ConfigInit()) }},
		{Name: "show", History: historyFetch,
			Summary: "the effective settings and the environment overrides; never the password, only whether one is set",
			Run:     func(*call) (any, error) { return t.answer(t.ConfigShow()) }},
		{Name: "set", History: historyChange, Positional: []string{"key", "value"},
			Params: []param{
				{Name: "key", Type: "string", Enum: configKeys, Description: "the setting (required unless props is given)"},
				{Name: "value", Type: "string", Description: "the new value (not for pass)"},
				{Name: "props", Type: "object", Description: "the standard set's form: an object of cfg_KEY to value (what config edit writes)"},
				{Name: "stdin", Type: "boolean", Description: "read the value from one line of stdin"}},
			Summary: "set KEY to VALUE; pass is never taken from the command line: it prompts with echo off, or reads one line with --stdin",
			Run:     func(c *call) (any, error) { return t.answer(t.configSetVerb(c.args)) }},
	}
}

// queryParams are torrents/info's query as parameters (filter first, when
// the verb takes it).
func queryParams(filter bool) []param {
	ps := []param{
		{Name: "filter", Type: "string", Enum: TorrentFilters, Description: "torrents/info's filter (default all)"},
		{Name: "category", Type: "string", Description: "only this category (\"\" = uncategorised)"},
		{Name: "tag", Type: "string", Description: "only this tag (\"\" = untagged)"},
		{Name: "sort", Type: "string", Enum: sortFields(), Description: "sort by this field on the server (default name, here)"},
		{Name: "reverse", Type: "boolean", Description: "reverse the order"},
		{Name: "limit", Type: "integer", Description: "at most N torrents"},
	}
	if !filter {
		return ps[1:]
	}
	return ps
}

func sortFields() []string {
	out := make([]string, 0, len(TorrentSorts))
	for k := range TorrentSorts {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// outputParams are the output engine's parameters: format, out, columns.
func outputParams() []param {
	return []param{
		{Name: "format", Type: "string", Enum: Formats, Description: "table (the default on a terminal), json (otherwise), jsonl, tsv, csv, md or toon"},
		{Name: "out", Type: "string", Description: "write to FILE instead of printing; its extension picks the format when --format is absent"},
		{Name: "columns", Type: "string", Description: "comma-separated columns, in order, for table, tsv, csv, md and toon"},
	}
}

// torrentQuery is a's torrents/info query.
func torrentQuery(a verbArgs) (TorrentQuery, error) {
	q := TorrentQuery{Filter: a.str("filter"), Sort: a.str("sort"), Reverse: a.on("reverse")}
	for name, dst := range map[string]**string{"category": &q.Category, "tag": &q.Tag} {
		if v, ok := a[name].(string); ok {
			*dst = &v
		}
	}
	if q.Limit = a.num("limit", 0); q.Limit < 0 {
		return q, fmt.Errorf("--limit %d: a count of 1 or more", q.Limit)
	}
	return q, nil
}

// View is an answer the output engine renders.
type View interface {
	Render(format string, columns []string) (string, error)
}

// present answers a list-like verb. A host's --json without --format gets
// native as JSON (rows, for a list). Otherwise v is rendered in --format,
// by default table on a terminal and json elsewhere (with --out, the
// file's extension, else json), and printed or written to --out.
func (t *Tool) present(c *call, native any, v View, err error) (any, error) {
	if err != nil {
		return nil, err
	}
	format, out := c.args.str("format"), c.args.str("out")
	if format == "" && out != "" {
		if format = formatOf(out); format == "" {
			format = "json"
		}
	}
	if format == "" {
		if !t.human {
			return native, nil
		}
		format = "json"
		if t.TTY {
			format = "table"
		}
	}
	var columns []string
	for _, name := range strings.Split(c.args.str("columns"), ",") {
		if name = strings.TrimSpace(name); name != "" {
			columns = append(columns, name)
		}
	}
	s, err := v.Render(format, columns)
	if err != nil {
		return nil, err
	}
	if out != "" {
		if err := os.WriteFile(out, []byte(s), 0o644); err != nil {
			return nil, err
		}
		what := ""
		if tb, ok := v.(Table); ok {
			what = fmt.Sprintf(" %d %s rows", tb.Len(), tb.Name)
		}
		m := Message{Message: fmt.Sprintf("wrote%s to %s (%s)", what, out, format), Path: out}
		if t.human {
			text := m.Text()
			t.text = &text
		}
		return m, nil
	}
	t.text = &s
	return native, nil
}

// guardState is the guard as the overview shows it, against free bytes.
func (t *Tool) guardState(free int64) (GuardState, error) {
	c, _, _, err := t.config()
	if err != nil {
		return GuardState{}, err
	}
	gs, err := guardSettings(c, nil)
	if err != nil {
		return GuardState{}, err
	}
	g := GuardState{Mode: gs.Mode, MinFree: gs.MinFree, ResumeAbove: gs.ResumeAbove, Paused: t.marker(), Limit: gs.Limit}
	base, ok, err := t.readBaseline()
	if ok {
		g.Baseline, g.Used = base, base-free
	}
	return g, err
}
