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

package filter_test

import (
	"strings"
	"testing"

	"github.com/pluto-org-co/fsio/filter"
)

func Test_Filter(t *testing.T) {
	type Case struct {
		Value   string
		Allowed bool
	}
	type Test struct {
		Name      string
		Whitelist filter.Rules
		Blacklist filter.Rules
		Options   []filter.Option
		Cases     []Case
	}

	tests := []Test{
		{
			Name: "Empty allows everything",
			Cases: []Case{
				{"alice@example.com", true},
				{"", true},
			},
		},
		{
			Name:      "Whitelist exact is 1 to 1",
			Whitelist: filter.Rules{Exact: []string{"alice@example.com"}},
			Cases: []Case{
				{"alice@example.com", true},
				{"alice@example.com.evil", false},
				{"malice@example.com", false},
				{"Alice@example.com", false},
			},
		},
		{
			Name:      "Whitelist regexp",
			Whitelist: filter.Rules{Regexp: []string{`^backup-.+@example\.com$`}},
			Cases: []Case{
				{"backup-01@example.com", true},
				{"backup-@example.com", false},
				{"alice@example.com", false},
			},
		},
		{
			Name:      "Unanchored regexp matches a substring",
			Whitelist: filter.Rules{Regexp: []string{`Finance`}},
			Cases: []Case{
				{"Finance", true},
				{"Old Finance 2019", true},
				{"Marketing", false},
			},
		},
		{
			Name:      "Whitelist exact and regexp are combined",
			Whitelist: filter.Rules{Exact: []string{"alice@example.com"}, Regexp: []string{`^svc-`}},
			Cases: []Case{
				{"alice@example.com", true},
				{"svc-backup@example.com", true},
				{"bob@example.com", false},
			},
		},
		{
			Name:      "Blacklist only",
			Blacklist: filter.Rules{Exact: []string{"Archive"}, Regexp: []string{`^tmp-`}},
			Cases: []Case{
				{"Archive", false},
				{"tmp-drive", false},
				{"Archive 2", true},
				{"Finance", true},
			},
		},
		{
			Name:      "Blacklist wins over whitelist",
			Whitelist: filter.Rules{Regexp: []string{`@example\.com$`}},
			Blacklist: filter.Rules{Exact: []string{"bob@example.com"}},
			Cases: []Case{
				{"alice@example.com", true},
				{"bob@example.com", false},
				{"carol@other.com", false},
			},
		},
		{
			Name:      "Fold case",
			Whitelist: filter.Rules{Exact: []string{"Alice@Example.com"}, Regexp: []string{`^svc-`}},
			Blacklist: filter.Rules{Exact: []string{"SVC-OLD@example.com"}},
			Options:   []filter.Option{filter.WithFoldCase()},
			Cases: []Case{
				{"alice@example.com", true},
				{"ALICE@EXAMPLE.COM", true},
				{"Svc-Backup@example.com", true},
				{"svc-old@example.com", false},
			},
		},
	}

	for _, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			f, err := filter.New(test.Whitelist, test.Blacklist, test.Options...)
			if err != nil {
				t.Fatalf("failed to build filter: %v", err)
			}
			for _, c := range test.Cases {
				if got := f.Allowed(c.Value); got != c.Allowed {
					t.Errorf("Allowed(%q) = %v, want %v", c.Value, got, c.Allowed)
				}
			}
		})
	}
}

func Test_Filter_Nil(t *testing.T) {
	var f *filter.Filter
	if !f.Allowed("anything") {
		t.Error("nil filter must allow everything")
	}
	if !f.Empty() {
		t.Error("nil filter must be empty")
	}
	if f.String() != "allow all" {
		t.Errorf("unexpected String(): %q", f.String())
	}
}

func Test_Filter_Errors(t *testing.T) {
	type Test struct {
		Name      string
		Whitelist filter.Rules
		Blacklist filter.Rules
		Contains  string
	}
	tests := []Test{
		{Name: "Invalid whitelist regexp", Whitelist: filter.Rules{Regexp: []string{`^ok$`, `[`}}, Contains: `whitelist: regexp[1] "["`},
		{Name: "Invalid blacklist regexp", Blacklist: filter.Rules{Regexp: []string{`(`}}, Contains: `blacklist: regexp[0] "("`},
		{Name: "Empty exact entry", Whitelist: filter.Rules{Exact: []string{"a", ""}}, Contains: "whitelist: exact[1]: empty entry"},
		{Name: "Empty regexp entry", Blacklist: filter.Rules{Regexp: []string{""}}, Contains: "blacklist: regexp[0]: empty pattern"},
	}
	for _, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			_, err := filter.New(test.Whitelist, test.Blacklist)
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), test.Contains) {
				t.Errorf("error %q doesn't contain %q", err, test.Contains)
			}
		})
	}
}

func Test_Filter_String(t *testing.T) {
	f := filter.MustNew(
		filter.Rules{Exact: []string{"a", "b"}, Regexp: []string{"c"}},
		filter.Rules{},
	)
	want := "whitelist: 2 exact, 1 regexp; blacklist: none"
	if f.String() != want {
		t.Errorf("String() = %q, want %q", f.String(), want)
	}

	empty := filter.MustNew(filter.Rules{}, filter.Rules{})
	if !empty.Empty() || empty.String() != "allow all" {
		t.Errorf("empty filter: Empty()=%v String()=%q", empty.Empty(), empty.String())
	}
}
