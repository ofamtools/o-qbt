package main

import (
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"ofam.dev/oden"
)

// A verb's command line, read the way the ochazuke v0 shell read it, so
// every call a script or a host makes keeps working: --NAME VALUE and
// --NAME=VALUE, a boolean --NAME, bare words into the verb's positional
// parameters (a rest parameter takes the remaining words), --target ID,
// --json OBJECT (a host's arguments, merged in, and JSON output) and --yes
// or -y (answers a confirmation).

// param is one parameter of a verb: its wire type (string, integer,
// boolean, object), help text, allowed values, the verb whose answer lists
// its choices (Source), whether other values are accepted (Free), and
// whether it takes the remaining bare words (Rest).
type param struct {
	Name, Type, Description string
	Enum                    []string
	Source                  string
	Free, Rest              bool
}

// verbArgs are a verb's parsed arguments by parameter name.
type verbArgs map[string]any

func (a verbArgs) str(name string) string {
	switch v := a[name].(type) {
	case string:
		return v
	case nil:
		return ""
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	default:
		return fmt.Sprint(v)
	}
}

func (a verbArgs) on(name string) bool {
	switch v := a[name].(type) {
	case bool:
		return v
	case string:
		return v == "true"
	}
	return false
}

func (a verbArgs) has(name string) bool { _, ok := a[name]; return ok }

// num is an integer argument, def when absent.
func (a verbArgs) num(name string, def int) int {
	switch v := a[name].(type) {
	case int:
		return v
	case float64:
		return int(v)
	case string:
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

// request is one parsed command line: the arguments, the --target id,
// whether --yes was given and whether --json was (a host's call).
type request struct {
	args   verbArgs
	target string
	yes    bool
	json   bool
}

// parseRequest reads args for v.
func parseRequest(v *verb, args []string) (request, error) {
	r := request{args: verbArgs{}}
	byName := map[string]param{}
	for _, p := range v.Params {
		byName[p.Name] = p
	}
	var bare []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			bare = append(bare, args[i+1:]...)
			break
		}
		if arg == "-y" || arg == "--yes" {
			r.yes = true
			continue
		}
		if !strings.HasPrefix(arg, "--") {
			bare = append(bare, arg)
			continue
		}
		name, value, hasValue := strings.Cut(arg[2:], "=")
		takeValue := func() (string, error) {
			if hasValue {
				return value, nil
			}
			if i+1 >= len(args) {
				return "", fmt.Errorf("%s: --%s needs a value", v.key(), name)
			}
			i++
			return args[i], nil
		}
		switch name {
		case "json":
			r.json = true
			if !hasValue && (i+1 >= len(args) || strings.HasPrefix(args[i+1], "--")) {
				continue // a bare --json: no arguments, JSON output
			}
			s, err := takeValue()
			if err != nil {
				return r, err
			}
			var m map[string]any
			if err := json.Unmarshal([]byte(s), &m); err != nil {
				return r, fmt.Errorf("--json: %w", err)
			}
			for k, x := range m {
				if k == "target" {
					r.target = fmt.Sprint(x)
					continue
				}
				if k == "yes" {
					r.yes, _ = x.(bool)
					continue
				}
				if _, ok := byName[k]; !ok {
					return r, v.unknown(k)
				}
				r.args[k] = x
			}
			continue
		case "target":
			s, err := takeValue()
			if err != nil {
				return r, err
			}
			r.target = s
			continue
		}
		p, ok := byName[name]
		if !ok {
			return r, v.unknown(name)
		}
		if p.Type == "boolean" {
			if hasValue {
				r.args[name] = value == "true"
			} else {
				r.args[name] = true
			}
			continue
		}
		s, err := takeValue()
		if err != nil {
			return r, err
		}
		x, err := p.value(v, s)
		if err != nil {
			return r, err
		}
		r.args[name] = x
	}
	for i, word := range bare {
		if i >= len(v.Positional) {
			return r, fmt.Errorf("%s takes %d bare word(s) (%s); %q is one too many", v.key(), len(v.Positional), strings.Join(v.Positional, ", "), word)
		}
		p := byName[v.Positional[i]]
		if p.Rest {
			r.args[p.Name] = strings.Join(bare[i:], " ")
			break
		}
		x, err := p.value(v, word)
		if err != nil {
			return r, err
		}
		r.args[p.Name] = x
	}
	return r, nil
}

// value is s as p's type.
func (p param) value(v *verb, s string) (any, error) {
	if p.Type == "integer" {
		n, err := strconv.Atoi(s)
		if err != nil {
			return nil, fmt.Errorf("%s: --%s %q is not an integer", v.key(), p.Name, s)
		}
		return n, nil
	}
	return s, nil
}

// unknown is the error for a parameter v does not take: the positional
// ones first, then the rest by name, as the v0 shell listed them.
func (v *verb) unknown(name string) error {
	var names []string
	for _, p := range v.Params {
		if !slices.Contains(v.Positional, p.Name) {
			names = append(names, p.Name)
		}
	}
	slices.Sort(names)
	names = append(slices.Clone(v.Positional), names...)
	if len(names) == 0 {
		return fmt.Errorf("%s has no parameter %q; it takes no parameters", v.key(), name)
	}
	return fmt.Errorf("%s has no parameter %q; it takes %s", v.key(), name, strings.Join(names, ", "))
}

// helpParams are v's parameters as oden's help shows them: the
// positional ones first, then the rest by name, as the v0 shell listed
// them.
func (v *verb) helpParams() []oden.Parameter {
	ps := slices.Clone(v.Params)
	rank := func(p param) int {
		if i := slices.Index(v.Positional, p.Name); i >= 0 {
			return i
		}
		return len(v.Positional)
	}
	slices.SortStableFunc(ps, func(a, b param) int {
		if c := rank(a) - rank(b); c != 0 || rank(a) < len(v.Positional) {
			return c
		}
		return strings.Compare(a.Name, b.Name)
	})
	var out []oden.Parameter
	for _, p := range ps {
		out = append(out, oden.Parameter{Name: p.Name, Type: p.Type, Description: p.Description, Enum: p.Enum, Source: p.Source, Free: p.Free})
	}
	return out
}

// jsonLines is an answer printed as JSON Lines: one compact value per line.
type jsonLines []any

// writeJSONResult prints an answer as the v0 shell did: jsonLines one per
// line, a non-empty list one compact element per line, anything else
// indented.
func writeJSONResult(w io.Writer, value any) error {
	if lines, ok := value.(jsonLines); ok {
		for _, line := range lines {
			data, err := json.Marshal(line)
			if err != nil {
				return err
			}
			if _, err := w.Write(append(data, '\n')); err != nil {
				return err
			}
		}
		return nil
	}
	if v := reflect.ValueOf(value); v.Kind() == reflect.Slice && v.Len() > 0 {
		items := make([]string, v.Len())
		for i := range items {
			data, err := json.Marshal(v.Index(i).Interface())
			if err != nil {
				return err
			}
			items[i] = string(data)
		}
		_, err := fmt.Fprintf(w, "[\n  %s\n]\n", strings.Join(items, ",\n  "))
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "%s\n", data)
	return err
}
