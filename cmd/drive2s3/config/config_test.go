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

package config_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/pluto-org-co/fsio/cmd/drive2s3/config"
	"github.com/pluto-org-co/fsio/filter"
)

func Test_Parse_Example(t *testing.T) {
	contents, err := os.ReadFile("config.example.yaml")
	if err != nil {
		t.Fatalf("failed to read example: %v", err)
	}

	cfg, err := config.Parse(contents)
	if err != nil {
		t.Fatalf("failed to parse example: %v", err)
	}
	if cfg.Workers != 100 || cfg.Interval != 24*time.Hour || cfg.S3.CacheExpiry != time.Minute {
		t.Errorf("unexpected values: workers=%d interval=%s cache-expiry=%s", cfg.Workers, cfg.Interval, cfg.S3.CacheExpiry)
	}

	filters, err := cfg.Filters()
	if err != nil {
		t.Fatalf("failed to compile filters: %v", err)
	}
	if !filters.Empty() {
		t.Error("the example configuration must not filter anything")
	}
}

func Test_Parse_Empty(t *testing.T) {
	cfg, err := config.Parse(nil)
	if err != nil {
		t.Fatalf("failed to parse empty contents: %v", err)
	}
	filters, err := cfg.Filters()
	if err != nil || !filters.Empty() {
		t.Errorf("empty configuration: filters=%v err=%v", filters, err)
	}
}

func Test_Parse_UnknownKey(t *testing.T) {
	tests := map[string]string{
		"Misspelled section": "whitelists:\n  users:\n    exact: [alice@example.com]\n",
		"Misspelled list":    "whitelist:\n  user:\n    exact: [alice@example.com]\n",
		"Misspelled rule":    "whitelist:\n  users:\n    regex: ['^alice@']\n",
	}
	for name, contents := range tests {
		t.Run(name, func(t *testing.T) {
			_, err := config.Parse([]byte(contents))
			if err == nil {
				t.Error("expected an error for an unknown key")
			}
		})
	}
}

const filtersYAML = `
whitelist:
  domains:
    exact:
      - example.com
  users:
    exact:
      - alice@example.com
      - bob@example.com
    regexp:
      - '^backup-.+@example\.com$'
  drives:
    regexp:
      - '^(Finance|Legal)( |$)'
blacklist:
  users:
    regexp:
      - '^(test|tmp)-'
  drives:
    exact:
      - Archive
`

func Test_Filters(t *testing.T) {
	cfg, err := config.Parse([]byte(filtersYAML))
	if err != nil {
		t.Fatalf("failed to parse: %v", err)
	}
	filters, err := cfg.Filters()
	if err != nil {
		t.Fatalf("failed to compile filters: %v", err)
	}

	type Case struct {
		Filter  *filter.Filter
		Value   string
		Allowed bool
	}
	cases := []Case{
		{filters.Domains, "example.com", true},
		{filters.Domains, "Example.COM", true},
		{filters.Domains, "other.com", false},

		{filters.Users, "alice@example.com", true},
		{filters.Users, "Alice@Example.com", true},
		{filters.Users, "backup-01@example.com", true},
		{filters.Users, "carol@example.com", false},

		{filters.Drives, "Finance", true},
		{filters.Drives, "Legal Team", true},
		{filters.Drives, "Financed", false},
		{filters.Drives, "finance", false},
		{filters.Drives, "Archive", false},
		{filters.Drives, "Marketing", false},
	}
	for _, c := range cases {
		if got := c.Filter.Allowed(c.Value); got != c.Allowed {
			t.Errorf("Allowed(%q) = %v, want %v", c.Value, got, c.Allowed)
		}
	}

	// The blacklist wins over the whitelist.
	cfg.Whitelist.Users.Regexp = append(cfg.Whitelist.Users.Regexp, `^test-`)
	filters, err = cfg.Filters()
	if err != nil {
		t.Fatalf("failed to compile filters: %v", err)
	}
	if filters.Users.Allowed("test-user@example.com") {
		t.Error("a blacklisted user must not be allowed even when whitelisted")
	}
}

func Test_Filters_Invalid(t *testing.T) {
	var cfg config.Config
	cfg.Whitelist.Users.Regexp = []string{`^ok@`, `[`}
	_, err := cfg.Filters()
	if err == nil {
		t.Fatal("expected an error for an invalid regexp")
	}
	want := `invalid users filter: whitelist: regexp[1] "["`
	if !strings.Contains(err.Error(), want) {
		t.Errorf("error %q doesn't contain %q", err, want)
	}

	cfg = config.Config{}
	cfg.Blacklist.Drives.Exact = []string{""}
	_, err = cfg.Filters()
	if err == nil || !strings.Contains(err.Error(), "invalid drives filter: blacklist: exact[0]: empty entry") {
		t.Errorf("unexpected error for an empty entry: %v", err)
	}
}
