// Copyright (C) 2026 ZedCloud Org.
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published
// by the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program. If not, see <https://www.gnu.org/licenses/>.

// Package filter decides whether a name (a domain, an account e-mail, a drive name...)
// is allowed, based on a whitelist and a blacklist.
//
// Each list holds exact entries, compared 1 to 1 with the name, and regular expressions
// (Go RE2 syntax, see https://pkg.go.dev/regexp/syntax). Regular expressions are not
// anchored: use ^ and $ to match the whole name.
//
// The rules are:
//   - A name matched by the blacklist is never allowed.
//   - When the whitelist is empty, every other name is allowed.
//   - When the whitelist has entries, only the names it matches are allowed.
//
// A nil *Filter allows everything.
package filter

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Rules is the uncompiled content of one list.
type Rules struct {
	// Names compared 1 to 1 with the value.
	Exact []string
	// Regular expressions matched against the value.
	Regexp []string
}

// Empty reports whether the rules hold no entry at all.
func (r Rules) Empty() (empty bool) {
	return len(r.Exact) == 0 && len(r.Regexp) == 0
}

// List is a compiled set of Rules.
type List struct {
	exact    map[string]struct{}
	regexps  []*regexp.Regexp
	foldCase bool
}

func compileList(rules Rules, foldCase bool) (list *List, err error) {
	list = &List{
		exact:    make(map[string]struct{}, len(rules.Exact)),
		regexps:  make([]*regexp.Regexp, 0, len(rules.Regexp)),
		foldCase: foldCase,
	}

	for index, value := range rules.Exact {
		if value == "" {
			return nil, fmt.Errorf("exact[%d]: empty entry", index)
		}
		if foldCase {
			value = strings.ToLower(value)
		}
		list.exact[value] = struct{}{}
	}

	for index, pattern := range rules.Regexp {
		if pattern == "" {
			return nil, fmt.Errorf("regexp[%d]: empty pattern, use .* to match everything", index)
		}
		source := pattern
		if foldCase {
			source = "(?i)" + pattern
		}
		re, err := regexp.Compile(source)
		if err != nil {
			return nil, fmt.Errorf("regexp[%d] %q: %w", index, pattern, err)
		}
		list.regexps = append(list.regexps, re)
	}
	return list, nil
}

// Empty reports whether the list has no entry. A nil list is empty.
func (l *List) Empty() (empty bool) {
	return l == nil || (len(l.exact) == 0 && len(l.regexps) == 0)
}

// Match reports whether the value equals one of the exact entries or matches one of the
// regular expressions. A nil list matches nothing.
func (l *List) Match(value string) (ok bool) {
	if l == nil {
		return false
	}

	key := value
	if l.foldCase {
		key = strings.ToLower(value)
	}
	if _, ok := l.exact[key]; ok {
		return true
	}

	for _, re := range l.regexps {
		if re.MatchString(value) {
			return true
		}
	}
	return false
}

func (l *List) String() (s string) {
	if l.Empty() {
		return "none"
	}
	return fmt.Sprintf("%d exact, %d regexp", len(l.exact), len(l.regexps))
}

// Filter combines a whitelist and a blacklist.
type Filter struct {
	whitelist *List
	blacklist *List
}

type options struct {
	foldCase bool
}

// Option changes how a Filter compares values.
type Option func(o *options)

// WithFoldCase makes every comparison case-insensitive: exact entries are compared with
// the case folded and regular expressions are compiled with the (?i) flag.
// Use it for names that are case-insensitive by nature, such as e-mails and domains.
func WithFoldCase() (option Option) {
	return func(o *options) { o.foldCase = true }
}

// New compiles the whitelist and the blacklist into a Filter. It fails on an empty entry
// or on a regular expression that doesn't compile.
func New(whitelist, blacklist Rules, opts ...Option) (f *Filter, err error) {
	var o options
	for _, opt := range opts {
		opt(&o)
	}

	white, err := compileList(whitelist, o.foldCase)
	if err != nil {
		return nil, fmt.Errorf("whitelist: %w", err)
	}

	black, err := compileList(blacklist, o.foldCase)
	if err != nil {
		return nil, fmt.Errorf("blacklist: %w", err)
	}

	return &Filter{whitelist: white, blacklist: black}, nil
}

// MustNew is like New but panics on error. Meant for tests and static configurations.
func MustNew(whitelist, blacklist Rules, opts ...Option) (f *Filter) {
	f, err := New(whitelist, blacklist, opts...)
	if err != nil {
		panic(err)
	}
	return f
}

// ErrExcluded is returned, wrapped, by callers that refuse a name the filter leaves out.
var ErrExcluded = errors.New("excluded by filters")

// Allowed reports whether the value passes the filter. A nil filter allows everything.
func (f *Filter) Allowed(value string) (ok bool) {
	if f == nil {
		return true
	}
	if f.blacklist.Match(value) {
		return false
	}
	if f.whitelist.Empty() {
		return true
	}
	return f.whitelist.Match(value)
}

// Empty reports whether the filter lets everything through because both lists are empty.
func (f *Filter) Empty() (empty bool) {
	return f == nil || (f.whitelist.Empty() && f.blacklist.Empty())
}

func (f *Filter) String() (s string) {
	if f.Empty() {
		return "allow all"
	}
	return fmt.Sprintf("whitelist: %s; blacklist: %s", f.whitelist, f.blacklist)
}
