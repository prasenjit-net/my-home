# Backup and restore plan

Admins can download everything my-home stores as a zip file holding one JSON file, and load such a file back, replacing what is there. Both work from an admin page and from the command line. Backups are manual for now. Scheduled backups to cloud storage come later.

## What a backup holds

Everything my-home stores lives in one SQLite file (`tasks.database_path`). A backup holds every table in it except:

- `sessions`. A restore signs everyone out, so old sessions are never revived.
- The migration tables. The file records the schema versions instead.

`config.yaml` and `.env` are not in the database and not in a backup. `.env` holds the Home Assistant token and API keys, which do not belong in a file that gets downloaded and passed around.

A test lists every table as backed up or left out. When a migration adds a table, the test fails until someone decides which it is.

The user commands create only the user tables, so a server that was never started has no task tables. Its backup records task schema version 0, and restores.

## File format

A backup downloads as `my-home-backup-20261221-103000.zip`, compressed with deflate. It holds one file, `my-home-backup-20261221-103000.json`:

```json
{
  "format": "my-home-backup",
  "format_version": 1,
  "created_at": "2026-12-21T10:30:00Z",
  "created_by": "alice",
  "app_version": "v1.4.0",
  "schema": { "tasks": 7, "auth": 1 },
  "counts": { "users": 3, "tasks": 12, "runs": 4210 },
  "tables": {
    "users": [ { "id": "…", "username": "alice", "role": "admin" } ],
    "tasks": [ … ]
  }
}
```

- Each row is an object keyed by column name. Text is a string, integers are numbers, and NULL is `null`. Columns that already hold JSON, such as task definitions, stay strings, so they come back byte for byte.
- A restore takes the zip file, or the JSON file alone, telling them apart by their first bytes, since browsers label zip files differently. A zip file must hold exactly one file; folders and the `__MACOSX` and `.DS_Store` entries macOS adds when it zips a file are ignored. A zip file is read from disk, because its directory is at its end: the command line reads a file in place, and an upload is copied to the data folder first. A backup that would grow past 4 GB unzipped is refused, so a small file cannot fill the disk.
- The export reads every table in one read transaction, so the file is a snapshot of one moment while the app keeps running. It is written table by table and never held in memory whole.

## Restore

The UI and the CLI share these steps:

1. **Check the file.** `format` and `format_version` must match. The schema versions must not be newer than this build. Unknown tables and columns are refused. Column names in SQL come from our own schema, never from the file.
2. **Build a staging database** in the data folder. Migrate it to the backup's schema versions, insert the rows (CHECK constraints refuse bad values and invalid JSON), migrate it the rest of the way, and sync the built-in templates. Check foreign keys, and require at least one enabled admin. Notifications still pending in the backup are marked suppressed, so they are not sent twice.
3. **Keep a safety copy.** Export the current data to `data/backups/pre-restore-<time>.zip`, keeping the last three. This is the undo.
4. **Replace.** Pause the task runtime. In one transaction, attach the staging database and replace every table's rows, with deferred foreign keys checked before commit. Any failure rolls back and changes nothing. Clear all sessions, then start the runtime again with a fresh boot ID, so its recovery reconciles runs that were in progress in the backup.
5. **Clean up.** Delete the staging database. Log who restored which backup, with row counts.

Tasks that came due while the backup sat on a shelf are marked missed, through the runtime's normal late-start handling.

### Two cases

The server decides which case applies when the file is uploaded, and again when the restore is confirmed, so data added in between counts.

| | Empty server | Server with data |
| --- | --- | --- |
| Means | No tasks, and the only account is the admin restoring | Anything else |
| Getting there | Create an admin with `my-home user add <name> --admin`, sign in, open Backup | Sign in as an admin, open Backup |
| Confirm with | A confirmation dialog | A red warning, before-and-after counts, and the admin's current password |
| Afterwards | Sign in with an account from the backup | Sign in again |

There is still no web page for creating the first admin, so the first visitor to a new server cannot make themselves admin. On an empty server the admin just created is replaced by the backup's accounts, and the page says so. `my-home user reset-password` recovers a forgotten password from the backup.

## API

Admin-only, behind `RequireAdmin` and cross-origin protection.

| Route | Does |
| --- | --- |
| `GET /api/admin/backup` | Streams the zip file as a download |
| `POST /api/admin/restore` | Uploads a backup (at most 100 MB, Cloudflare's request limit), runs steps 1 and 2, and returns a token valid for 10 minutes, a summary of the backup, the current counts, `mode` (`empty` or `replace`), and `requires_password` |
| `POST /api/admin/restore/{token}` | Confirms. With `mode: replace` it needs `{ "password": "…" }`. Wrong passwords count against the sign-in rate limiter |
| `DELETE /api/admin/restore/{token}` | Cancels, deleting the staging database |

These routes lift the server's 15-second read and write deadlines so large files are not cut off. One backup or restore runs at a time.

## Admin page

`/backup`, "Backup & restore", with an admin-only nav entry next to People.

- **Backup.** What is and is not included, a note that the file holds password hashes and should be kept safe, and a **Download backup** button. It fetches the file and hands it to the browser to save, so an error shows on the page instead of downloading as a file.
- **Restore.** Choose a file. It is uploaded and checked, and a summary shows the backup's date, version, and counts. Then:
  - On an empty server: "This loads the backup. Your account will be replaced; sign in with one from the backup." **Restore**.
  - On a server with data: a red warning, "Now: 3 people, 12 tasks → Backup: 2 people, 9 tasks", a password field, and **Wipe and restore**.
- After a restore the page goes to sign-in. Cancelling or leaving the page discards the upload.

## CLI

- `my-home backup [--out file]` writes `my-home-backup-<time>.zip`, or stdout with `--out -`. It is safe while the server runs: `docker exec my-home my-home backup --out - > backup.zip`.
- `my-home restore <file|->` shows the summary and asks you to type `RESTORE`, unless `--yes`. No password: shell access to the server already grants everything. The server must be stopped, because the CLI cannot pause a running server's tasks. The server holds a lock on `<database>.lock` while it runs, and the CLI refuses while it is held. The restore holds the same lock, so a server cannot start during one, and two servers cannot share a database:

  ```sh
  docker compose stop my-home
  docker compose run --rm -v ./backup.zip:/backup.zip:ro my-home restore /backup.zip
  docker compose start my-home
  ```

  A backup with no enabled admin is allowed here, with a reminder to run `my-home user add <name> --admin`.

## Code

- `internal/backup`: export, staging, and apply.
- `tasks` and `auth` export `MigrateTo` and `DatabaseVersion`. `tasks` adds `PrepareRestore`, which syncs the built-in templates and suppresses unsent notifications, and `HasData`. `auth` adds `CountActiveAdmins`, `HasOtherUsers`, and `Service.ConfirmPassword`.
- `server.App` pauses and resumes the runtime and holds the server lock.
- `internal/backup` HTTP handlers, mounted under `/api/admin`.
- `cmd/app/backup.go` for the CLI.
- `ui/src/pages/BackupPage.tsx` and `ui/src/services/backup.ts`.

## Tests

- A backup followed by a restore gives back the same data, without sessions.
- A backup made at an older schema restores and is migrated.
- Refused: a newer schema, an unknown table or column, a bad value, a broken reference, no enabled admin (UI only), a file that is not JSON, a damaged zip file, one holding no file or more than one, and one that unzips past the limit.
- The zip file and the JSON file inside it both restore, as does a zip file macOS made.
- A failure during apply leaves the live data untouched, and the safety copy exists first.
- The empty and replace cases are decided correctly, including data that appears between upload and confirmation.
- Refused: a wrong or missing password in the replace case, non-admins, other sites' pages, and expired tokens.
- The CLI refuses to restore while the server runs.
- The table classification test.
- The UI passes lint and builds.

## Later

- Scheduled backups to a cloud service. Export already writes to any `io.Writer`, so a destination is all that is missing.
- Encryption with a passphrase, which matters once backups leave the machine.
