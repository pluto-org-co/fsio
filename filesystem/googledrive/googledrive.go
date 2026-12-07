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

package googledrive

import (
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"log"
	"net/http"
	"path"
	"slices"
	"time"

	"github.com/pluto-org-co/fsio/filesystem"
	"github.com/pluto-org-co/fsio/filter"
	"github.com/pluto-org-co/fsio/googleutils/directory"
	"github.com/pluto-org-co/fsio/googleutils/drives"
	"github.com/pluto-org-co/fsio/googleutils/shareddrives"
	"github.com/pluto-org-co/fsio/ioutils"
	"golang.org/x/oauth2/jwt"
	admin "google.golang.org/api/admin/directory/v1"
	"google.golang.org/api/drive/v3"
	"google.golang.org/api/option"
)

type GoogleDrive struct {
	jwtLoader      func() (config *jwt.Config)
	otherUsers     bool
	sharedDrives   bool
	currentAccount bool
	domains        *filter.Filter
	users          *filter.Filter
	drives         *filter.Filter
}

func New(conf Config) (g *GoogleDrive) {
	return &GoogleDrive{
		jwtLoader:      conf.JWTLoader,
		otherUsers:     conf.OtherUsers,
		sharedDrives:   conf.SharedDrive,
		currentAccount: conf.CurrentAccount,
		domains:        conf.Domains,
		users:          conf.Users,
		drives:         conf.Drives,
	}
}

var _ filesystem.Filesystem = (*GoogleDrive)(nil)

type Config struct {
	// Constructs the config loader used for preparing the service.
	// The mandatory permission for Service account is https://www.googleapis.com/auth/drive
	JWTLoader func() (config *jwt.Config)
	// Query from other users drive. Depends on AdminService for listing the users
	// This may require the following permissions
	// https://www.googleapis.com/auth/admin.directory.domain.readonly
	// https://www.googleapis.com/auth/admin.directory.user.readonly
	OtherUsers bool
	// Include shared drives with the current user.
	SharedDrive bool
	// Handle files of the current account
	CurrentAccount bool

	// Optional filters. A nil filter lets everything through.
	// Filtered out domains, users and drives are skipped before any Drive API call is made
	// for them, and Open/ChecksumTime/ChecksumSha256 refuse their files with filter.ErrExcluded.

	// Domains filters the domains listed by OtherUsers, by domain name.
	Domains *filter.Filter
	// Users filters the accounts listed by OtherUsers, by primary e-mail.
	// It doesn't apply to CurrentAccount, which is controlled by its own flag.
	Users *filter.Filter
	// Drives filters the shared drives listed by SharedDrive, by drive name.
	Drives *filter.Filter
}

// excluded reports, without calling any Google API, whether the location belongs to a
// shared drive, a domain or a user left out by the filters.
func (g *GoogleDrive) excluded(location []string) (err error) {
	if ok, driveName, _ := g.filenameIsCurrentSharedDrives(location); ok {
		if !g.drives.Allowed(driveName) {
			return fmt.Errorf("drive %s: %w", driveName, filter.ErrExcluded)
		}
		return nil
	}

	if ok, domain, username, _ := g.filenameIsUserAccountDrive(location); ok {
		if !g.domains.Allowed(domain) {
			return fmt.Errorf("domain %s: %w", domain, filter.ErrExcluded)
		}
		if !g.users.Allowed(username) {
			return fmt.Errorf("user %s: %w", username, filter.ErrExcluded)
		}
	}
	return nil
}

func (g *GoogleDrive) currentUserFilename(location []string) (finalLocation []string) {
	finalLocation = make([]string, 0, 2+len(location))
	finalLocation = append(finalLocation, "personal", "files")
	finalLocation = append(finalLocation, location...)
	return finalLocation
}

func (g *GoogleDrive) filenameIsCurrentUser(location []string) (ok bool, realLocation []string) {
	if len(location) >= 2 && location[0] == "personal" && location[1] == "files" {
		return true, slices.Clone(location[2:])
	}
	return false, nil
}

func (g *GoogleDrive) currentSharedDriveFilename(driveName string, location []string) (finalLocation []string) {
	finalLocation = make([]string, 0, 3+len(location))
	finalLocation = append(finalLocation, "drives", driveName, "files")
	finalLocation = append(finalLocation, location...)
	return finalLocation
}

func (g *GoogleDrive) filenameIsCurrentSharedDrives(location []string) (ok bool, drivename string, realLocation []string) {
	if len(location) >= 3 && location[0] == "drives" && location[2] == "files" {
		return true, location[1], slices.Clone(location[3:])
	}
	return false, "", nil
}

func (g *GoogleDrive) userAccountDriveFilename(domain, username string, location []string) (finalLocation []string) {
	finalLocation = make([]string, 0, 5+len(location))
	finalLocation = append(finalLocation, "domains", domain, "users", username, "files")
	finalLocation = append(finalLocation, location...)
	return finalLocation
}

func (g *GoogleDrive) filenameIsUserAccountDrive(location []string) (ok bool, domain, username string, realLocation []string) {
	if len(location) >= 5 && location[0] == "domains" && location[2] == "users" && location[4] == "files" {
		return true, location[1], location[3], slices.Clone(location[5:])
	}
	return false, "", "", nil
}

const (
	MaxAttempts = 10
	MinSleep    = time.Minute
)

func (g *GoogleDrive) ClientFromConf(ctx context.Context, conf *jwt.Config) (client *http.Client) {
	client = conf.Client(ctx)
	client.Transport = ioutils.NewRetryTransport(client.Transport, MaxAttempts, MinSleep)
	return client
}

func (g *GoogleDrive) ChecksumTime(ctx context.Context, location []string) (checksum string, err error) {
	if err := g.excluded(location); err != nil {
		return "", err
	}

	baseConf := g.jwtLoader()
	baseClient := g.ClientFromConf(ctx, baseConf)

	driveSvc, err := drive.NewService(ctx, option.WithHTTPClient(baseClient))
	if err != nil {
		return "", fmt.Errorf("failed to prepare drive service: %w", err)
	}

	if g.currentAccount {
		ok, filename := g.filenameIsCurrentUser(location)
		if ok {
			checksum, err := drives.ChecksumTime(ctx, driveSvc, filename)
			if err != nil {
				return "", fmt.Errorf("failed to compute current user checksum: %w", err)
			}
			return checksum, nil
		}
	}

	if g.sharedDrives {
		ok, driveName, filename := g.filenameIsCurrentSharedDrives(location)
		if ok {
			var driveId string
			for drive := range shareddrives.SeqDrives(ctx, driveSvc) {
				if drive.Name == driveName {
					driveId = drive.Id
					break
				}
			}

			if driveId == "" {
				return "", fmt.Errorf("drive not found by name: %s", driveName)
			}

			checksum, err := shareddrives.ChecksumTime(ctx, driveSvc, driveId, filename)
			if err != nil {
				return "", fmt.Errorf("failed to compute shared drive checksum: %w", err)
			}
			return checksum, nil
		}
	}

	if g.otherUsers {
		ok, _, username, filename := g.filenameIsUserAccountDrive(location)
		if ok {
			userConf := g.jwtLoader()
			userConf.Subject = username

			userSvc, err := drive.NewService(ctx, option.WithHTTPClient(g.ClientFromConf(ctx, userConf)))
			if err != nil {
				return "", fmt.Errorf("failed to prepare client for user: %w", err)
			}

			checksum, err := drives.ChecksumTime(ctx, userSvc, filename)
			if err != nil {
				return "", fmt.Errorf("failed to compute checksum for user file: %w", err)
			}
			return checksum, nil
		}
	}

	return "", fmt.Errorf("file not found: %v", location)
}

func (g *GoogleDrive) ChecksumSha256(ctx context.Context, location []string) (checksum string, err error) {
	if err := g.excluded(location); err != nil {
		return "", err
	}

	baseConf := g.jwtLoader()
	baseClient := g.ClientFromConf(ctx, baseConf)

	driveSvc, err := drive.NewService(ctx, option.WithHTTPClient(baseClient))
	if err != nil {
		return "", fmt.Errorf("failed to prepare drive service: %w", err)
	}

	if g.currentAccount {
		ok, filename := g.filenameIsCurrentUser(location)
		if ok {
			checksum, err := drives.ChecksumSha256(ctx, driveSvc, filename)
			if err != nil {
				return "", fmt.Errorf("failed to compute current user checksum: %w", err)
			}
			return checksum, nil
		}
	}

	if g.sharedDrives {
		ok, driveName, filename := g.filenameIsCurrentSharedDrives(location)
		if ok {
			var driveId string
			for drive := range shareddrives.SeqDrives(ctx, driveSvc) {
				if drive.Name == driveName {
					driveId = drive.Id
					break
				}
			}

			if driveId == "" {
				return "", fmt.Errorf("drive not found by name: %s", driveName)
			}

			checksum, err := shareddrives.ChecksumSha256(ctx, driveSvc, driveId, filename)
			if err != nil {
				return "", fmt.Errorf("failed to compute shared drive checksum: %w", err)
			}
			return checksum, nil
		}
	}

	if g.otherUsers {
		ok, _, username, filename := g.filenameIsUserAccountDrive(location)
		if ok {
			userConf := g.jwtLoader()
			userConf.Subject = username

			userSvc, err := drive.NewService(ctx, option.WithHTTPClient(g.ClientFromConf(ctx, userConf)))
			if err != nil {
				return "", fmt.Errorf("failed to prepare client for user: %w", err)
			}

			checksum, err := drives.ChecksumSha256(ctx, userSvc, filename)
			if err != nil {
				return "", fmt.Errorf("failed to compute checksum for user file: %w", err)
			}
			return checksum, nil
		}
	}

	return "", fmt.Errorf("file not found: %v", location)
}

func (g *GoogleDrive) Files(ctx context.Context) (seq iter.Seq[filesystem.FileEntry]) {
	baseConf := g.jwtLoader()
	baseClient := g.ClientFromConf(ctx, baseConf)

	driveSvc, err := drive.NewService(ctx, option.WithHTTPClient(baseClient))
	if err != nil {
		log.Printf("failed to get drive service: %v", err)
		return func(yield func(filesystem.FileEntry) bool) {}
	}

	adminSvc, _ := admin.NewService(ctx, option.WithHTTPClient(baseClient))

	return func(yield func(filesystem.FileEntry) bool) {
		// Start with the files owned by this account.
		if g.currentAccount {
			for location, file := range drives.SeqFiles(ctx, driveSvc) {
				modTime, _ := time.Parse(time.RFC3339, file.ModifiedTime)
				entry := &filesystem.SimpleFileEntry{
					LocationValue: g.currentUserFilename(location),
					ModTimeValue:  modTime,
				}
				if !yield(entry) {
					return
				}
			}
		}

		if g.sharedDrives {
			for drive := range shareddrives.SeqDrives(ctx, driveSvc) {
				if !g.drives.Allowed(drive.Name) {
					log.Printf("SKIP drive (filtered): %s", drive.Name)
					continue
				}

				for location, file := range shareddrives.SeqFiles(ctx, driveSvc, drive.Id) {
					modTime, _ := time.Parse(time.RFC3339, file.ModifiedTime)
					entry := &filesystem.SimpleFileEntry{
						LocationValue: g.currentSharedDriveFilename(drive.Name, location),
						ModTimeValue:  modTime,
					}
					if !yield(entry) {
						return
					}
				}
			}
		}

		if g.otherUsers && adminSvc != nil {
			for domain := range directory.SeqDomains(ctx, adminSvc) {
				if !g.domains.Allowed(domain.DomainName) {
					log.Printf("SKIP domain (filtered): %s", domain.DomainName)
					continue
				}

				var listedUsers, skippedUsers int
				for user := range directory.SeqUsers(ctx, adminSvc, domain.DomainName) {
					// Checked before creating the user's Drive service, so a filtered
					// account costs no Drive API quota.
					if !g.users.Allowed(user.PrimaryEmail) {
						skippedUsers++
						continue
					}
					listedUsers++

					userConf := g.jwtLoader()
					userConf.Subject = user.PrimaryEmail

					userSvc, err := drive.NewService(ctx, option.WithHTTPClient(g.ClientFromConf(ctx, userConf)))
					if err != nil {
						log.Printf("failed to load user configuration: %v", err)
						return
					}
					for location, file := range drives.SeqFiles(ctx, userSvc) {
						modTime, _ := time.Parse(time.RFC3339, file.ModifiedTime)
						entry := &filesystem.SimpleFileEntry{
							LocationValue: g.userAccountDriveFilename(domain.DomainName, user.PrimaryEmail, location),
							ModTimeValue:  modTime,
						}
						if !yield(entry) {
							return
						}
					}
				}

				if !g.users.Empty() {
					log.Printf("Domain %s: %d users listed, %d skipped by filters", domain.DomainName, listedUsers, skippedUsers)
				}
			}
		}
	}
}

func (g *GoogleDrive) Open(ctx context.Context, location []string) (rc io.ReadCloser, err error) {
	if err := g.excluded(location); err != nil {
		return nil, err
	}

	driveSvc, err := drive.NewService(ctx, option.WithHTTPClient(g.ClientFromConf(ctx, g.jwtLoader())))
	if err != nil {
		return nil, fmt.Errorf("failed to create drive service: %w", err)
	}

	if g.currentAccount {
		ok, filename := g.filenameIsCurrentUser(location)
		if ok {
			rc, err := drives.Open(ctx, driveSvc, filename)
			if err != nil {
				return nil, fmt.Errorf("failed to open current user file: %w", err)
			}
			return rc, nil
		}
	}

	if g.sharedDrives {
		ok, drivename, filename := g.filenameIsCurrentSharedDrives(location)
		if ok {
			var driveId string
			for driveEntry := range shareddrives.SeqDrives(ctx, driveSvc) {
				if driveEntry.Name == drivename {
					driveId = driveEntry.Id
					break
				}
			}
			if driveId == "" {
				return nil, fmt.Errorf("failed to find drive by its name: %s", drivename)
			}

			rc, err := shareddrives.Open(ctx, driveSvc, driveId, filename)
			if err != nil {
				return nil, fmt.Errorf("failed to open drive file: %w", err)
			}
			return rc, nil
		}
	}

	if g.otherUsers {
		ok, _, username, filename := g.filenameIsUserAccountDrive(location)
		if ok {
			baseConf := g.jwtLoader()
			baseConf.Subject = username

			driveSvc, err := drive.NewService(ctx, option.WithHTTPClient(g.ClientFromConf(ctx, baseConf)))
			if err != nil {
				return nil, fmt.Errorf("failed to create drive service: %w", err)
			}

			rc, err := drives.Open(ctx, driveSvc, filename)
			if err != nil {
				return nil, fmt.Errorf("failed to open user file: %s: %w", username, err)
			}
			return rc, nil
		}
	}
	return nil, fmt.Errorf("file not found: %s", path.Join(location...))
}

func (g *GoogleDrive) WriteFile(ctx context.Context, location []string, src io.Reader, modTime time.Time) (finalLocation []string, err error) {
	return nil, errors.New("operation not supported")
}

func (g *GoogleDrive) RemoveAll(ctx context.Context, location []string) (err error) {
	return errors.New("operation not supported")
}

func (g *GoogleDrive) Move(ctx context.Context, oldLocation, newLocation []string) (finalLocation []string, err error) {
	return nil, errors.New("operation not supported")
}
