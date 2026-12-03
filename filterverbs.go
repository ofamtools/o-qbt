package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// The filter words' verbs: torrent find (what o qbt WORDS runs), torrent
// vocabulary (o qbt words), tracker registry and counts, and guard disk
// (o qbt space).

// filterParams are the filter's parameters: the words (bare, terms), then
// --tracker, --name and --match.
func filterParams() []param {
	return []param{
		{Name: "terms", Type: "string", Rest: true, Source: "torrent.vocabulary", Free: true, Description: "filter words (o qbt words): same category OR, categories AND; not-WORD drops what WORD selects"},
		{Name: "tracker", Type: "string", Source: "tracker.registry", Free: true, Description: "a pattern any tracker name or host must match, in --match mode (quote a glob: '*.to')"},
		{Name: "name", Type: "string", Description: "a pattern the torrent name must match, in --match mode"},
		{Name: "match", Type: "string", Enum: MatchModes, Description: "how --tracker and --name match: substring (default; substr), fuzzy, regex or glob"},
	}
}

// filterOf compiles a's filter against the configured tracker table.
func (t *Tool) filterOf(a verbArgs) (Filter, []TrackerEntry, error) {
	conf, _, _, err := t.config()
	if err != nil {
		return Filter{}, nil, err
	}
	table := trackerTable(conf)
	f, err := CompileFilter(FilterSpec{
		Words:   strings.Fields(a.str("terms")),
		Tracker: a.str("tracker"),
		Name:    a.str("name"),
		Match:   a.str("match"),
	}, table)
	return f, table, err
}

// filtered is the torrents a's query and filter select: the query asks the
// server for everything but --limit, the filter keeps, then --limit cuts.
func (t *Tool) filtered(ctx context.Context, a verbArgs) ([]Torrent, []TrackerEntry, error) {
	f, table, err := t.filterOf(a)
	if err != nil {
		return nil, nil, err
	}
	q, err := torrentQuery(a)
	if err != nil {
		return nil, nil, err
	}
	limit := q.Limit
	q.Limit = 0
	ts, err := t.torrents(ctx, q)
	if err != nil {
		return nil, nil, err
	}
	ts = f.Apply(ts)
	if limit > 0 && limit < len(ts) {
		ts = ts[:limit]
	}
	return ts, table, nil
}

// filterVerbs are the torrent noun's filter verbs: find (what o qbt WORDS
// runs) and vocabulary (o qbt words).
func (t *Tool) filterVerbs() []verb {
	query := append(filterParams(), append(queryParams(true), outputParams()...)...)
	return []verb{
		{Name: "find", History: historyFetch, Params: query, Positional: []string{"terms"},
			Summary: "the torrents filter words select (o qbt WORDS runs this): words of one category OR, categories AND, not-WORD drops; --tracker and --name match a pattern in --match mode; takes torrent list's query and output flags, --limit after the filter",
			Run: func(c *call) (any, error) {
				ts, _, err := t.filtered(c.ctx, c.args)
				if err != nil {
					return nil, err
				}
				return t.present(c, torrentRowsOf(ts), TorrentTable(ts, t.loc()), nil)
			}},
		{Name: "vocabulary", History: historyFetch, Params: outputParams(),
			Summary: "the filter words (o qbt words): category, name, aliases, the values it selects; the categories are tracker, privacy, completion, activity and state",
			Run: func(c *call) (any, error) {
				conf, _, _, err := t.config()
				if err != nil {
					return nil, err
				}
				ws := byCategory(Vocabulary(trackerTable(conf)))
				return t.present(c, ws, WordTable(ws), nil)
			}},
	}
}

// trackerFilterVerbs are the tracker noun's: registry and counts.
func (t *Tool) trackerFilterVerbs() []verb {
	return []verb{
		{Name: "registry", History: historyFetch, Params: outputParams(),
			Summary: "the tracker table the filter words use: name, aliases, hosts, private; config.json's trackers list replaces an entry of the same name and adds others",
			Run: func(c *call) (any, error) {
				conf, _, _, err := t.config()
				if err != nil {
					return nil, err
				}
				es := trackerTable(conf)
				return t.present(c, es, TrackerTableTable(es), nil)
			}},
		{Name: "counts", History: historyFetch, Positional: []string{"terms"},
			Params:  append(filterParams(), append(queryParams(true), outputParams()...)...),
			Summary: "torrents per tracker table name (a torrent no entry owns counts under its hosts): torrents, size, completed, active; takes filter words and torrent list's query; one request",
			Run: func(c *call) (any, error) {
				ts, table, err := t.filtered(c.ctx, c.args)
				if err != nil {
					return nil, err
				}
				cs := CountByTracker(ts, table)
				return t.present(c, cs, TrackerCountTable(cs), nil)
			}},
	}
}

// diskVerb is guard disk (o qbt space).
func (t *Tool) diskVerb() verb {
	return verb{Name: "disk", History: historyFetch, Positional: []string{"field"},
		Params: append([]param{
			{Name: "field", Type: "string", Enum: SpaceFieldNames(), Description: "print only this number"},
			{Name: "bytes", Type: "boolean", Description: "bytes instead of sizes"},
		}, guardParams()...),
		Summary: fmt.Sprintf("free space and the guard's numbers (o qbt space): %s; FIELD prints one alone (o qbt space free), a size or with --bytes the bytes; df errors are reported", strings.Join(SpaceFieldNames(), ", ")),
		Run: func(c *call) (any, error) {
			conf, _, _, err := t.config()
			if err != nil {
				return nil, err
			}
			gs, err := guardSettings(conf, c.args)
			if err != nil {
				return nil, err
			}
			return t.answer(t.spaceAnswer(c.ctx, gs, c.args.str("field"), c.args.on("bytes"), t.api))
		}}
}

// SummaryKeys are tracker summary's --by values: host (the default) or
// name, the tracker table's.
var SummaryKeys = []string{"host", "name"}

// summaryKey is how tracker summary groups for --by by.
func (t *Tool) summaryKey(by string) (func(string) string, error) {
	if by == "" || by == SummaryKeys[0] {
		return TrackerHost, nil
	}
	if by != SummaryKeys[1] {
		return nil, fmt.Errorf("--by %q: host or name", by)
	}
	conf, _, _, err := t.config()
	return tableName(trackerTable(conf)), err
}

// summarizeTrackers is tracker summary's rows for c's --by, unless err.
func (t *Tool) summarizeTrackers(a verbArgs, trs [][]Tracker, err error) ([]HostSummary, error) {
	if err != nil {
		return nil, err
	}
	key, err := t.summaryKey(a.str("by"))
	if err != nil {
		return nil, err
	}
	return SummarizeTrackersBy(trs, key), nil
}

// filterWord reports whether word (a first word: a flag, or not-WORD) can
// start a filter: a flag, or a word that resolves or is ambiguous.
func (t *Tool) filterWord(word string) bool {
	if strings.HasPrefix(word, "-") {
		return true
	}
	conf, _, _, _ := t.config()
	table := trackerTable(conf)
	if w, ok := strings.CutPrefix(strings.ToLower(word), NegatePrefix); ok && w != "" {
		word = w
	}
	_, err := resolveWord(word, Vocabulary(table))
	return !errors.Is(err, ErrUnknownWord)
}
