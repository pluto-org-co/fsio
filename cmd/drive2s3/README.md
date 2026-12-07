# drive2s3

Copy the contents of the Google Drive into an S3 server. It operates with a service account created from the Cloud Console.

```bash
go build ./cmd/drive2s3
```

## Required permissions

This are the required permissions in order to allow access to the service account.

```
https://www.googleapis.com/auth/admin.directory.user.readonly
https://www.googleapis.com/auth/admin.directory.domain.readonly
https://www.googleapis.com/auth/drive
https://www.googleapis.com/auth/gmail.readonly
```

This permissions should be in hand with enabling the following APIs from the Cloud Console.

- Admin SDK API
- Drive API
- Gmail API

## Configuration example

```yaml
workers: 100
interval: 24h
drive:
  account-file: /path/to/redacted/svc-account.json
  subject: "[REDACTED_ADMIN_EMAIL]"
  current-account: true
  shared-drive: true
  other-users: true
s3:
  bucket: bucket-name
  client-id: "[REDACTED_CLIENT_ID]"
  client-secret: "[REDACTED_CLIENT_SECRET]"
  endpoint: "[REDACTED_PRIVATE_ENDPOINT]"
  cache-expiry: 1m
```

## Whitelist and blacklist

A full Google Workspace usually holds too many files to back up before the Drive API quota runs out. The optional `whitelist` and `blacklist` sections restrict the backup to some domains, user accounts and shared drives. Filtered out items are skipped before any Drive API call is made for them, so they cost no Drive quota.

```yaml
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
```

Each section has three lists, each with `exact` and `regexp` entries:

| List      | Matched against                                         | Applies to           | Case        |
|-----------|---------------------------------------------------------|----------------------|-------------|
| `domains` | Domain name                                             | `other-users`        | Ignored     |
| `users`   | Primary e-mail of the account (`alice@example.com`)    | `other-users`        | Ignored     |
| `drives`  | Shared drive name                                       | `shared-drive`       | Sensitive   |

- `exact` entries are compared 1 to 1 with the name.
- `regexp` entries are [Go regular expressions](https://pkg.go.dev/regexp/syntax). They are not anchored: `test` also matches `contest@example.com`, so use `^` and `$` to match the whole name.
- A name matched by the blacklist is never backed up, even when it's whitelisted.
- When a whitelist list is empty, every name not blacklisted is backed up. When it has entries, only the names it matches are.
- A user is backed up only when both its domain and its e-mail pass the filters.
- `current-account` is not affected by the filters: it's controlled by its own flag.
- Every section and list is optional. Leaving them out, or empty, backs up everything as before.

The configuration is checked at startup: an invalid regular expression, an empty entry or an unknown key (a misspelled `whitelist`, for instance) stops the program with an error instead of silently backing up everything. The filters in use are logged at startup, and each sync logs the skipped domains and drives and, per domain, how many users were listed and skipped.

Files already copied to the bucket are kept when their domain, user or drive is later filtered out.
