// Copyright (C) 2025 ZedCloud Org.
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

package config

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/pluto-org-co/fsio/filesystem/googledrive"
	"github.com/pluto-org-co/fsio/filesystem/s3"
	"github.com/pluto-org-co/fsio/filter"
	"github.com/pluto-org-co/fsio/googleutils"
	"golang.org/x/oauth2/google"
	"golang.org/x/oauth2/jwt"
	"gopkg.in/yaml.v3"
)

type (
	Drive struct {
		AccountFile    string `yaml:"account-file"`
		Subject        string `yaml:"subject"`
		CurrentAccount bool   `yaml:"current-account"`
		SharedDrive    bool   `yaml:"shared-drive"`
		OtherUsers     bool   `yaml:"other-users"`
	}
	S3 struct {
		Endpoint     string        `yaml:"endpoint"`
		ClientId     string        `yaml:"client-id"`
		ClientSecret string        `yaml:"client-secret"`
		Bucket       string        `yaml:"bucket"`
		CacheExpiry  time.Duration `yaml:"cache-expiry"`
	}
	// Rules of one list for one kind of name.
	// Exact entries are compared 1 to 1, Regexp entries are Go regular expressions
	// (unanchored: use ^ and $ to match the whole name).
	Rules struct {
		Exact  []string `yaml:"exact"`
		Regexp []string `yaml:"regexp"`
	}
	// Content of the whitelist or blacklist section.
	FilterList struct {
		// Matched against the domain names listed for other-users. Case-insensitive.
		Domains Rules `yaml:"domains"`
		// Matched against the primary e-mail of the accounts listed for other-users. Case-insensitive.
		Users Rules `yaml:"users"`
		// Matched against the names of the shared drives listed for shared-drive. Case-sensitive.
		Drives Rules `yaml:"drives"`
	}
	Config struct {
		Workers  int           `yaml:"workers"`
		Interval time.Duration `yaml:"interval"`
		Drive    Drive         `yaml:"drive"`
		S3       S3            `yaml:"s3"`
		// When a kind of name has whitelist entries, only the matching names are backed up.
		Whitelist FilterList `yaml:"whitelist"`
		// Matching names are never backed up, even when whitelisted.
		Blacklist FilterList `yaml:"blacklist"`
	}

	// Compiled whitelist and blacklist, one filter per kind of name.
	Filters struct {
		Domains *filter.Filter
		Users   *filter.Filter
		Drives  *filter.Filter
	}
)

// Parse decodes a YAML configuration. Unknown keys are rejected: a misspelled
// whitelist/blacklist section would otherwise be ignored silently and the whole
// Google Workspace backed up.
func Parse(contents []byte) (cfg *Config, err error) {
	cfg = new(Config)
	decoder := yaml.NewDecoder(bytes.NewReader(contents))
	decoder.KnownFields(true)
	err = decoder.Decode(cfg)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return cfg, nil
}

func (r Rules) rules() (rules filter.Rules) {
	return filter.Rules{Exact: r.Exact, Regexp: r.Regexp}
}

// Filters compiles the whitelist and blacklist sections.
// It fails on an empty entry or a regular expression that doesn't compile.
func (c *Config) Filters() (filters Filters, err error) {
	filters.Domains, err = filter.New(c.Whitelist.Domains.rules(), c.Blacklist.Domains.rules(), filter.WithFoldCase())
	if err != nil {
		return filters, fmt.Errorf("invalid domains filter: %w", err)
	}

	filters.Users, err = filter.New(c.Whitelist.Users.rules(), c.Blacklist.Users.rules(), filter.WithFoldCase())
	if err != nil {
		return filters, fmt.Errorf("invalid users filter: %w", err)
	}

	filters.Drives, err = filter.New(c.Whitelist.Drives.rules(), c.Blacklist.Drives.rules())
	if err != nil {
		return filters, fmt.Errorf("invalid drives filter: %w", err)
	}
	return filters, nil
}

// Empty reports whether no filter is configured.
func (f Filters) Empty() (empty bool) {
	return f.Domains.Empty() && f.Users.Empty() && f.Drives.Empty()
}

func (c *Config) S3Fs(ctx context.Context) (fs *s3.S3, err error) {
	client, err := minio.New(
		c.S3.Endpoint,
		&minio.Options{
			Creds:           credentials.NewStaticV4(c.S3.ClientId, c.S3.ClientSecret, ""),
			TrailingHeaders: true,
		},
	)
	if err != nil {
		return nil, fmt.Errorf("failed to prepare client: %w", err)
	}

	_, err = client.ListBuckets(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list buckets: %w", err)
	}

	fs = s3.New(client, c.S3.Bucket, c.S3.CacheExpiry)
	return fs, nil
}

func (c *Config) DriveFs(ctx context.Context) (fs *googledrive.GoogleDrive, err error) {
	accountFile, err := os.ReadFile(c.Drive.AccountFile)
	if err != nil {
		return nil, fmt.Errorf("failed to get account file: %w", err)
	}

	_, err = google.JWTConfigFromJSON(accountFile, googleutils.Scopes...)
	if err != nil {
		return nil, fmt.Errorf("failed to prepare jwt configuration: %w", err)
	}

	filters, err := c.Filters()
	if err != nil {
		return nil, fmt.Errorf("failed to prepare filters: %w", err)
	}

	gd := googledrive.New(googledrive.Config{
		JWTLoader: func() (config *jwt.Config) {
			config, _ = google.JWTConfigFromJSON(accountFile, googleutils.Scopes...)
			config.Subject = c.Drive.Subject
			return config
		},
		CurrentAccount: c.Drive.CurrentAccount,
		SharedDrive:    c.Drive.SharedDrive,
		OtherUsers:     c.Drive.OtherUsers,
		Domains:        filters.Domains,
		Users:          filters.Users,
		Drives:         filters.Drives,
	})

	var found bool
	for range gd.Files(ctx) {
		found = true
		break
	}

	if !found {
		if !filters.Empty() {
			return nil, errors.New("failed to test google drive fs: no file found, check that the whitelist/blacklist sections leave something to back up")
		}
		return nil, errors.New("failed to test google drive fs")
	}
	return gd, nil
}

var Example = Config{
	Workers:  100,
	Interval: 24 * time.Hour,
	Drive: Drive{
		AccountFile:    "/path/to/redacted/svc-account.json",
		Subject:        "[REDACTED_ADMIN_EMAIL]",
		CurrentAccount: true,
		SharedDrive:    true,
		OtherUsers:     true,
	},
	S3: S3{
		Bucket:       "bucket-name",
		ClientId:     "[REDACTED_CLIENT_ID]",
		ClientSecret: "[REDACTED_CLIENT_SECRET]",
		Endpoint:     "[REDACTED_PRIVATE_ENDPOINT]",
		CacheExpiry:  time.Minute,
	},
}
