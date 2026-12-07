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

package run

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/pluto-org-co/fsio/filesystem"

	"github.com/pluto-org-co/fsio/cmd/drive2s3/config"
	"github.com/urfave/cli/v3"
)

var ConfigFlag = "config"

var RunCommand = &cli.Command{
	Name:        "run",
	Description: "sync the contents of a google drive with a s3 bucket",
	Flags: []cli.Flag{
		&cli.StringFlag{
			Name:  ConfigFlag,
			Value: "config.yaml",
		},
	},
	Action: func(ctx context.Context, c *cli.Command) (err error) {
		contents, err := os.ReadFile(c.String(ConfigFlag))
		if err != nil {
			return fmt.Errorf("failed to read file: %w", err)
		}

		cfg, err := config.Parse(contents)
		if err != nil {
			return fmt.Errorf("failed to unmarshal contents: %w", err)
		}

		// Compiled here only to fail fast, before connecting to S3 and Google.
		filters, err := cfg.Filters()
		if err != nil {
			return fmt.Errorf("invalid configuration: %w", err)
		}
		log.Println("Domains filter:", filters.Domains)
		log.Println("Users filter:", filters.Users)
		log.Println("Drives filter:", filters.Drives)

		log.Println("Preparing S3 FS")
		s3Fs, err := cfg.S3Fs(ctx)
		if err != nil {
			return fmt.Errorf("failed to prepare s3 fs: %w", err)
		}

		log.Println("Preparing Drive FS")
		driveFs, err := cfg.DriveFs(ctx)
		if err != nil {
			return fmt.Errorf("failed to prepare drive fs: %w", err)
		}

		ticker := time.NewTicker(cfg.Interval)
		defer ticker.Stop()

		for {
			log.Println("Syncing")
			err = filesystem.SyncWorkers(cfg.Workers, ctx, s3Fs, driveFs)
			if err != nil {
				return fmt.Errorf("failed to sync: %w", err)
			}

			log.Println("Waiting next sync")
			<-ticker.C
		}
	},
}
