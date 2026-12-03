package main

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"ofam.dev/oden"
)

// The extension protocol (oden.AddExtension through ochazuke/cli): catalog
// prints the manifest, query the records, capabilities what it answers.
// torrent, category and tracker are schemas, kind qbt.NOUN, their fields
// the things' props; every verb is a command, qbt.NOUN.VERB, with its
// parameters, its history kind in Meta and Tags (destructive too, with its
// confirmation) and the words that run it in Meta argv.

// schemaKind is a noun's schema kind.
func schemaKind(noun string) string { return Namespace + "." + noun }

// schemas are the row nouns' fields, in the order a host shows them.
var schemas = []struct {
	noun, plural, summary string
	fields                []oden.ExtField
	columns               []string
}{
	{"torrent", "torrents", "name", []oden.ExtField{
		{Name: "hash", Type: "string", Required: true, Description: "The torrent's info hash"},
		{Name: "name", Type: "string", Description: "The torrent's name"},
		{Name: "status", Type: "string", Description: "qBittorrent's state (downloading, stalledUP, pausedDL, error, missingFiles ...)"},
		{Name: "progress", Type: "number", Description: "Fraction done, 0 to 1"},
		{Name: "size", Type: "integer", Description: "Bytes"},
		{Name: "dlspeed", Type: "integer", Description: "Download speed, bytes/s"},
		{Name: "upspeed", Type: "integer", Description: "Upload speed, bytes/s"},
		{Name: "eta", Type: "integer", Description: "Seconds left"},
		{Name: "ratio", Type: "number", Description: "Share ratio"},
		{Name: "category", Type: "string", Description: "The category"},
		{Name: "tags", Type: "string", Description: "Comma-separated tags"},
		{Name: "added_on", Type: "integer", Description: "When it was added (Unix seconds)"},
		{Name: "completion_on", Type: "integer", Description: "When it completed (Unix seconds)"},
		{Name: "save_path", Type: "string", Description: "Where its data is saved"},
	}, []string{"name", "status", "progress", "size", "dlspeed", "eta"}},
	{"category", "categories", "name", []oden.ExtField{
		{Name: "name", Type: "string", Required: true, Description: "The category's name (category/NAME names it too)"},
		{Name: "savePath", Type: "string", Description: "The category's save path"},
	}, []string{"name", "savePath"}},
	{"tracker", "trackers", "host", []oden.ExtField{
		{Name: "host", Type: "string", Required: true, Description: "The tracker's scheme and host (#2 ... for another entry of the same host)"},
		{Name: "url", Type: "string", Description: "The scheme and host (the whole announce URL, passkey included, only with full-url)"},
		{Name: "status", Type: "string", Description: "The tracker's status"},
		{Name: "tier", Type: "integer", Description: "The tier"},
		{Name: "peers", Type: "integer", Description: "Peers"},
		{Name: "seeds", Type: "integer", Description: "Seeds"},
		{Name: "leeches", Type: "integer", Description: "Leeches"},
		{Name: "msg", Type: "string", Description: "The tracker's message"},
	}, []string{"host", "status", "tier", "peers", "seeds", "leeches", "msg"}},
}

func (t *Tool) manifest() *oden.ExtManifest {
	m := &oden.ExtManifest{Name: "o-qbt", Version: Version, Views: map[string]any{schemaKind("torrent"): map[string]any{"filters": savedFilters()}}}
	rowNoun := map[string]bool{}
	for _, s := range schemas {
		rowNoun[s.noun] = true
		m.Schemas = append(m.Schemas, oden.ExtSchema{Kind: schemaKind(s.noun), Title: s.noun, Plural: s.plural, Fields: s.fields,
			DefaultColumns: s.columns, SummaryField: s.summary, UniqueFields: []string{s.fields[0].Name}})
	}
	for _, v := range t.verbs() {
		c := oden.ExtCommand{ID: schemaKind(v.key()), Description: v.Summary, Tags: []string{v.History},
			Meta: map[string]any{"history": v.History, "argv": []string{v.Noun, v.Name}}}
		if rowNoun[v.Noun] {
			c.Kinds = []string{schemaKind(v.Noun)}
		}
		if len(v.Positional) > 0 {
			c.Meta["positional"] = v.Positional
		}
		for _, p := range v.helpParams() {
			c.Params = append(c.Params, oden.ExtField{Name: p.Name, Type: p.Type, Description: p.Description, Enum: p.Enum})
		}
		if v.Destructive {
			c.Tags = append(c.Tags, "destructive")
			c.Meta["destructive"] = true
		}
		if v.Confirm != "" {
			c.Confirm = &oden.ExtCommandConfirm{Message: v.Confirm, Tone: "danger"}
		}
		m.Commands = append(m.Commands, c)
	}
	return m
}

// query answers the torrent and category rows of a kind (qbt.NOUN or
// NOUN; both when empty) whose label holds the words.
func (t *Tool) query(ctx context.Context, kind string, words []string) (oden.ExtQueryResult, error) {
	ns := listNouns
	if kind != "" {
		noun := strings.TrimPrefix(kind, Namespace+".")
		if !slices.Contains(listNouns, noun) {
			return oden.ExtQueryResult{}, fmt.Errorf("no kind %q (kinds: %s.NOUN, NOUN one of %s)", kind, Namespace, strings.Join(listNouns, ", "))
		}
		ns = []string{noun}
	}
	text := strings.ToLower(strings.Join(words, " "))
	var res oden.ExtQueryResult
	for _, noun := range ns {
		recs, err := t.records(ctx, noun)
		if err != nil {
			return oden.ExtQueryResult{}, err
		}
		for _, r := range recs {
			if text == "" || strings.Contains(strings.ToLower(fmt.Sprint(r.Fields["label"])), text) {
				res.Items = append(res.Items, r)
			}
		}
	}
	if res.Items == nil {
		res.Items = []oden.ExtRecord{}
	}
	res.Total = len(res.Items)
	return res, nil
}

// records are noun's rows as extension records: the thing's props, id and
// label, all read-only.
func (t *Tool) records(ctx context.Context, noun string) ([]oden.ExtRecord, error) {
	var out []oden.ExtRecord
	add := func(id, label string, v any) error {
		fields, err := asMap(v)
		if err != nil {
			return err
		}
		fields["id"], fields["label"] = id, label
		ro := map[string]bool{}
		for k := range fields {
			ro[k] = true
		}
		out = append(out, oden.ExtRecord{Kind: schemaKind(noun), ID: id, Fields: fields, ReadOnly: ro})
		return nil
	}
	if noun == "category" {
		cs, err := t.categories(ctx)
		if err != nil {
			return nil, err
		}
		for _, r := range categoryRowsOf(cs) {
			if err := add(r.ID, r.Label, r.Data); err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	ts, err := t.torrents(ctx, TorrentQuery{})
	if err != nil {
		return nil, err
	}
	for _, x := range ts {
		if err := add(x.Hash, torrentRow(x).Label, x); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// savedFilter is one of the torrent noun's saved filters as the manifest
// offers it: the filter words that select it (torrent find TERMS, the
// TUI's g rows) and the states they select.
type savedFilter struct {
	Name     string   `json:"name"`
	Terms    string   `json:"terms"`
	Statuses []string `json:"statuses"`
}

// savedFilters are torrentFilters as the manifest's torrent view offers
// them.
func savedFilters() []savedFilter {
	var out []savedFilter
	for _, f := range torrentFilters {
		out = append(out, savedFilter{Name: f.Name, Terms: f.Terms, Statuses: f.Statuses})
	}
	return out
}
