package main

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// The things the nouns read, and the standard verbs each noun kept from
// ochazuke v0. A torrent is a torrents/info element (its props are its
// fields), a category {name, savePath}; config is one thing over the
// settings file (cfg_url, cfg_user, cfg_volume, cfg_ssh, pass_set,
// exists), the guard one thing whose prop is its status. get, list, show,
// yank and history answer what they did in v0; a verb a read-only thing
// cannot take (create, set, archive, ...) keeps its name and says why.

// api is the effective config's session: one login per process.
func (t *Tool) api() (*Client, error) {
	c, _, _, err := t.config()
	if err != nil {
		return nil, err
	}
	return t.client(c), nil
}

func (t *Tool) loc() *time.Location { return t.now().Location() }

// torrents is torrents/info for q.
func (t *Tool) torrents(ctx context.Context, q TorrentQuery) ([]Torrent, error) {
	c, err := t.api()
	if err != nil {
		return nil, err
	}
	return Torrents(ctx, c, q)
}

func torrentRowsOf(ts []Torrent) []Row {
	rows := make([]Row, len(ts))
	for i, x := range ts {
		rows[i] = torrentRow(x)
	}
	return rows
}

func (t *Tool) torrentRows(ctx context.Context) ([]Row, error) {
	ts, err := t.torrents(ctx, TorrentQuery{})
	return torrentRowsOf(ts), err
}

func (t *Tool) categories(ctx context.Context) ([]Category, error) {
	c, err := t.api()
	if err != nil {
		return nil, err
	}
	return Categories(ctx, c)
}

func categoryRowsOf(cs []Category) []Row {
	rows := make([]Row, len(cs))
	for i, x := range cs {
		rows[i] = Row{ID: "category/" + x.Name, Label: x.Name + "  " + x.SavePath, Data: x}
	}
	return rows
}

func (t *Tool) categoryRows(ctx context.Context) ([]Row, error) {
	cs, err := t.categories(ctx)
	return categoryRowsOf(cs), err
}

// rowsOf are a list noun's rows.
func (t *Tool) rowsOf(ctx context.Context, noun string) ([]Row, error) {
	if noun == "category" {
		return t.categoryRows(ctx)
	}
	return t.torrentRows(ctx)
}

// thing is the record a standard verb answers for c's noun and target.
func (t *Tool) thing(c *call) (map[string]any, error) {
	switch c.v.Noun {
	case "torrent":
		if c.target == "" {
			return nil, fmt.Errorf("%s needs --target HASH (o qbt torrent list)", c.v.key())
		}
		ts, err := t.torrents(c.ctx, TorrentQuery{})
		if err != nil {
			return nil, err
		}
		i := slices.IndexFunc(ts, func(x Torrent) bool { return x.Hash == c.target })
		if i < 0 {
			return nil, fmt.Errorf("no torrent with hash %s (o qbt torrent list)", c.target)
		}
		return asMap(ts[i])
	case "category":
		if c.target == "" {
			return nil, fmt.Errorf("%s needs --target category/NAME (o qbt category list)", c.v.key())
		}
		cs, err := t.categories(c.ctx)
		if err != nil {
			return nil, err
		}
		name := strings.TrimPrefix(c.target, "category/")
		i := slices.IndexFunc(cs, func(x Category) bool { return x.Name == name })
		if i < 0 {
			return nil, fmt.Errorf("no category %q (o qbt category list)", name)
		}
		return map[string]any{"name": cs[i].Name, "savePath": cs[i].SavePath}, nil
	case "config":
		v, err := t.ConfigShow()
		if err != nil {
			return nil, err
		}
		return map[string]any{cfgProp + "url": v.URL, cfgProp + "user": v.User, cfgProp + "volume": v.Volume, cfgProp + "ssh": v.SSH, "pass_set": v.PassSet, "exists": v.Exists}, nil
	case "guard":
		conf, _, _, err := t.config()
		if err != nil {
			return nil, err
		}
		gs, err := guardSettings(conf, nil)
		if err != nil {
			return nil, err
		}
		st, err := t.GuardStatusOf(c.ctx, gs)
		if err != nil {
			return nil, err
		}
		return map[string]any{"status": st}, nil
	}
	return nil, fmt.Errorf("%s is unavailable: %s", c.v.key(), readOnly[c.v.Noun])
}

// cfgProp prefixes a settings file key to make its prop.
const cfgProp = "cfg_"

func asMap(v any) (map[string]any, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	return m, json.Unmarshal(data, &m)
}

// standardNames are the standard verbs each noun had in ochazuke v0 that
// it does not define itself, with their history kinds.
var standardNames = map[string][]string{
	"torrent":  {"archive", "create", "duplicate", "edit", "get", "history", "restore", "set", "watch", "yank"},
	"tracker":  {"archive", "create", "delete", "edit", "get", "restore", "set", "watch"},
	"guard":    {"archive", "create", "delete", "edit", "get", "history", "list", "set", "watch", "yank"},
	"category": {"archive", "create", "delete", "duplicate", "edit", "get", "history", "restore", "set", "show", "watch", "yank"},
	"config":   {"archive", "create", "delete", "edit", "get", "history", "list", "watch", "yank"},
}

var standardHistory = map[string]string{
	"archive": historyChange, "create": historyChange, "delete": historyChange, "duplicate": historyChange,
	"restore": historyChange, "set": historyChange, "yank": historyChange,
	"edit": historyAction, "show": historyAction,
	"get": historyFetch, "history": historyFetch, "list": historyFetch, "watch": historyFetch,
}

// readOnly says why a noun's things take no standard change.
var readOnly = map[string]string{
	"torrent":  "a torrent changes through qBittorrent's verbs (pause, resume, recheck, delete)",
	"tracker":  "a tracker is read with its torrent: tracker list --target HASH",
	"guard":    "the guard changes through check, rebase and resume",
	"category": "categories are read from qBittorrent",
	"config":   "the settings file changes through config set (config set KEY VALUE, or --json '{\"props\": {...}}') and config init",
}

var standardSummary = map[string]string{
	"get":     "the thing's props as one object (--target ID for a list noun)",
	"list":    "the one thing as a page: {items, page, per_page, total}",
	"show":    "the thing's props (the TUI shows them in a window)",
	"yank":    "the thing's label, the text a host copies",
	"history": "the thing's changes: always empty, its history lives in qBittorrent",
}

// standardVerbs are the standard verbs of every noun that does not define
// them itself (named holds the nouns' own).
func (t *Tool) standardVerbs(named []*verb) []*verb {
	var out []*verb
	for _, noun := range nouns {
		for _, name := range standardNames[noun] {
			if slices.ContainsFunc(named, func(v *verb) bool { return v.Noun == noun && v.Name == name }) {
				continue
			}
			v := &verb{Noun: noun, Name: name, History: standardHistory[name], Run: t.standardRun(name)}
			if noun == "category" {
				v.Target = "category"
			}
			v.Summary = standardSummary[name]
			if v.Summary == "" {
				v.Summary = "unavailable: " + readOnly[noun]
			}
			if noun == "config" && name == "edit" {
				v.Summary = "write the settings given as --cfg_KEY VALUE (cfg_url, cfg_user, cfg_volume, cfg_ssh), as config set KEY VALUE does"
				for _, key := range []string{"url", "user", "volume", "ssh"} {
					v.Params = append(v.Params, param{Name: cfgProp + key, Type: "string", Description: "the settings file's " + key})
				}
			}
			out = append(out, v)
		}
	}
	return out
}

// standardRun is what standard verb name answers.
func (t *Tool) standardRun(name string) func(c *call) (any, error) {
	switch name {
	case "get", "show":
		return func(c *call) (any, error) { return t.thing(c) }
	case "list":
		return func(c *call) (any, error) {
			th, err := t.thing(c)
			if err != nil {
				return nil, err
			}
			return map[string]any{"items": []any{th}, "page": 1, "per_page": 0, "total": 1}, nil
		}
	case "yank":
		return func(c *call) (any, error) {
			if c.v.Noun != "torrent" && c.v.Noun != "category" {
				return "", nil
			}
			th, err := t.thing(c)
			if err != nil {
				return nil, err
			}
			return th["name"], nil
		}
	case "history":
		return func(c *call) (any, error) {
			if c.v.Noun == "torrent" || c.v.Noun == "category" {
				if _, err := t.thing(c); err != nil {
					return nil, err
				}
			}
			return []any{}, nil
		}
	case "watch":
		return func(c *call) (any, error) {
			return nil, fmt.Errorf("%s is unavailable on the command line: the TUI reads the rows again with R", c.v.key())
		}
	case "edit":
		return func(c *call) (any, error) {
			if c.v.Noun == "config" {
				if len(c.args) == 0 {
					return nil, fmt.Errorf("config.edit takes --cfg_KEY VALUE (its form needs the TUI): %s", readOnly["config"])
				}
				return t.answer(t.ConfigSetProps(c.args))
			}
			return nil, fmt.Errorf("%s is unavailable: %s", c.v.key(), readOnly[c.v.Noun])
		}
	}
	return func(c *call) (any, error) {
		return nil, fmt.Errorf("%s is unavailable: %s", c.v.key(), readOnly[c.v.Noun])
	}
}
