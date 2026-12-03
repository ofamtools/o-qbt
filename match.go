package main

import (
	"errors"
	"regexp"
	"regexp/syntax"
	"strings"
	"unicode"
	"unicode/utf8"
)

// --tracker and --name's match modes, smart case: a pattern with an
// upper-case letter matches case, any other folds it. (Adapted from
// ochazuke v0.144.1's search_match.go, whose matcher v1 replaced with one
// of other rules: v1's substring is one string, not every word.)
//
//   - substring: the text holds every whitespace-separated word of the
//     pattern, in any order.
//   - fuzzy: the pattern's runes appear in the text in order (a space
//     matches a space, /, -, _ or .).
//   - regex: the pattern is a Go RE2 regular expression the text matches;
//     an upper-case letter after a backslash (\S, \W, \p{Lu}) is syntax,
//     not text, so it does not turn case on.
const (
	matchSubstring = "substring"
	matchFuzzy     = "fuzzy"
	matchRegex     = "regex"
)

// matchModeNames are the match modes, substring first.
var matchModeNames = []string{matchSubstring, matchFuzzy, matchRegex}

// newMatcher compiles pattern in mode: whether a text matches it.
func newMatcher(mode, pattern string) (func(string) bool, error) {
	if strings.TrimSpace(pattern) == "" {
		return func(string) bool { return true }, nil
	}
	fold := !strings.ContainsFunc(pattern, unicode.IsUpper)
	norm := func(s string) string {
		if fold {
			return strings.ToLower(s)
		}
		return s
	}
	switch mode {
	case matchRegex:
		flags := "(?m)"
		if !patternHasUpper(pattern) {
			flags = "(?mi)"
		}
		re, err := regexp.Compile(flags + pattern)
		if err != nil {
			var se *syntax.Error
			if errors.As(err, &se) {
				return nil, errors.New("regex: " + string(se.Code))
			}
			return nil, errors.New("regex: " + err.Error())
		}
		return re.MatchString, nil
	case matchFuzzy:
		needle := []rune(norm(pattern))
		return func(text string) bool {
			i := 0
			for _, r := range norm(text) {
				if i < len(needle) && (r == needle[i] || needle[i] == ' ' && strings.ContainsRune(" /-_.", r)) {
					i++
				}
			}
			return i == len(needle)
		}, nil
	}
	terms := strings.Fields(norm(pattern))
	return func(text string) bool {
		hay := norm(text)
		for _, term := range terms {
			if !strings.Contains(hay, term) {
				return false
			}
		}
		return true
	}, nil
}

// patternHasUpper reports whether pattern holds an upper-case letter
// outside an escape: the letter after a backslash and a class name
// (\p{Greek}, \PL) are syntax, not text.
func patternHasUpper(pattern string) bool {
	for i := 0; i < len(pattern); {
		r, size := utf8.DecodeRuneInString(pattern[i:])
		i += size
		if r != '\\' {
			if unicode.IsUpper(r) {
				return true
			}
			continue
		}
		if i >= len(pattern) {
			break
		}
		next, size := utf8.DecodeRuneInString(pattern[i:])
		i += size
		if (next == 'p' || next == 'P') && i < len(pattern) && pattern[i] == '{' {
			if end := strings.IndexByte(pattern[i:], '}'); end >= 0 {
				i += end + 1
			}
		} else if next == 'p' || next == 'P' {
			_, size := utf8.DecodeRuneInString(pattern[i:])
			i += size
		}
	}
	return false
}
