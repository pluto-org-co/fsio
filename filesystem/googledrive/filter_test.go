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

package googledrive_test

import (
	"context"
	"errors"
	"path"
	"testing"

	"github.com/pluto-org-co/fsio/filesystem/googledrive"
	"github.com/pluto-org-co/fsio/filter"
	"golang.org/x/oauth2/jwt"
)

// Excluded locations must be refused before any credential is loaded or API call is made,
// so this test needs no Google account.
func Test_GoogleDrive_Filters(t *testing.T) {
	gd := googledrive.New(googledrive.Config{
		JWTLoader: func() (config *jwt.Config) {
			t.Error("the JWT loader must not be called for an excluded location")
			return &jwt.Config{}
		},
		CurrentAccount: true,
		SharedDrive:    true,
		OtherUsers:     true,
		Domains: filter.MustNew(
			filter.Rules{Exact: []string{"example.com", "other.com"}},
			filter.Rules{Exact: []string{"other.com"}},
			filter.WithFoldCase(),
		),
		Users: filter.MustNew(
			filter.Rules{Regexp: []string{`^(alice|bob)@`}},
			filter.Rules{Exact: []string{"bob@example.com"}},
			filter.WithFoldCase(),
		),
		Drives: filter.MustNew(
			filter.Rules{},
			filter.Rules{Exact: []string{"Archive"}, Regexp: []string{`^tmp-`}},
		),
	})

	excluded := [][]string{
		// Blacklisted drive by exact name and by regexp
		{"drives", "Archive", "files", "report.pdf"},
		{"drives", "tmp-scratch", "files", "dir", "notes.txt"},
		// Domain not whitelisted
		{"domains", "unknown.com", "users", "alice@unknown.com", "files", "a.txt"},
		// Domain whitelisted but also blacklisted
		{"domains", "other.com", "users", "alice@other.com", "files", "a.txt"},
		// User not whitelisted
		{"domains", "example.com", "users", "carol@example.com", "files", "a.txt"},
		// User whitelisted but also blacklisted
		{"domains", "example.com", "users", "bob@example.com", "files", "a.txt"},
	}

	ctx := context.TODO()
	for _, location := range excluded {
		t.Run(path.Join(location...), func(t *testing.T) {
			_, err := gd.ChecksumTime(ctx, location)
			if !errors.Is(err, filter.ErrExcluded) {
				t.Errorf("ChecksumTime: expected ErrExcluded, got %v", err)
			}

			_, err = gd.ChecksumSha256(ctx, location)
			if !errors.Is(err, filter.ErrExcluded) {
				t.Errorf("ChecksumSha256: expected ErrExcluded, got %v", err)
			}

			rc, err := gd.Open(ctx, location)
			if rc != nil {
				rc.Close()
			}
			if !errors.Is(err, filter.ErrExcluded) {
				t.Errorf("Open: expected ErrExcluded, got %v", err)
			}
		})
	}
}
