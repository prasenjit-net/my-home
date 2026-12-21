package app

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/prasenjit-net/my-home/internal/backup"
	"github.com/prasenjit-net/my-home/internal/config"
	"github.com/prasenjit-net/my-home/internal/version"
)

// cliActor is who the log and the backup say acted, for the command line.
const cliActor = "command line"

var (
	backupOut  string
	restoreYes bool
)

var backupCmd = &cobra.Command{
	Use:   "backup",
	Short: "Write everything my-home stores to a zip file",
	Long: `Write everything my-home stores to a zip file holding one JSON file: accounts,
tasks, templates, and run history. Sessions are left out, as are config.yaml
and .env.

The file holds password hashes. Keep it somewhere safe.

This works while the server runs.`,
	Example: `  my-home backup
  my-home backup --out /backups/home.json
  docker exec my-home my-home backup --out - > my-home-backup.zip`,
	Args: cobra.NoArgs,
	RunE: runBackup,
}

var restoreCmd = &cobra.Command{
	Use:   "restore <file>",
	Short: "Replace everything my-home stores with a backup",
	Long: `Replace everything my-home stores with a backup made by my-home backup or the
Backup page: the zip file, or the JSON file inside it. Everything there now is wiped: accounts, tasks, templates, and run
history. A copy of it is saved first, in the backups folder next to the
database. Everyone must sign in again afterwards.

Stop the server first: restore refuses to run while it does. Give - as the file
to read the backup from standard input, with --yes.`,
	Example: `  my-home restore my-home-backup-20261221-103000.zip

  docker compose stop my-home
  docker compose run --rm -v ./backup.zip:/backup.zip:ro my-home restore /backup.zip
  docker compose start my-home`,
	Args: cobra.ExactArgs(1),
	RunE: runRestore,
}

func init() {
	backupCmd.Flags().StringVarP(&backupOut, "out", "o", "", "File to write, or - for standard output (default: my-home-backup-<time>.zip)")
	restoreCmd.Flags().BoolVarP(&restoreYes, "yes", "y", false, "Restore without asking to confirm")
	rootCmd.AddCommand(backupCmd, restoreCmd)
}

func runBackup(cmd *cobra.Command, _ []string) error {
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	path := cfg.Tasks.DatabasePath
	if _, err := os.Stat(path); err != nil {
		return fmt.Errorf("no database at %s: %w", path, err)
	}
	ctx := cmd.Context()
	manager, err := backup.Open(ctx, backup.Options{Path: path, AppVersion: version.Current().Version})
	if err != nil {
		return err
	}
	defer manager.Close()

	now := time.Now()
	if backupOut == "-" {
		out := bufio.NewWriter(cmd.OutOrStdout())
		summary, err := manager.Export(ctx, out, cliActor, now)
		if err == nil {
			err = out.Flush()
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(cmd.ErrOrStderr(), "Backed up %s.\n", backup.Describe(summary.Counts))
		return nil
	}
	target := backupOut
	if target == "" {
		target = backup.FileName(now)
	}
	// Written beside the target and renamed into place, so a failure never
	// leaves a partial file under the backup's name.
	file, err := os.CreateTemp(filepath.Dir(target), ".my-home-backup-*.zip")
	if err != nil {
		return fmt.Errorf("create %s: %w", target, err)
	}
	defer os.Remove(file.Name())
	summary, err := manager.Export(ctx, file, cliActor, now)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(file.Name(), target); err != nil {
		return err
	}
	fmt.Fprintf(cmd.ErrOrStderr(), "Backed up %s to %s.\n", backup.Describe(summary.Counts), target)
	return nil
}

func runRestore(cmd *cobra.Command, args []string) error {
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	source := args[0]
	if source == "-" && !restoreYes {
		return errors.New("reading the backup from standard input needs --yes, since there is then no way to ask you to confirm")
	}
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	path := cfg.Tasks.DatabasePath
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	lock, err := backup.LockDatabase(path)
	if errors.Is(err, backup.ErrLocked) {
		return fmt.Errorf("my-home is running on %s. Stop it first, such as with docker compose stop my-home, then restore", path)
	}
	if err != nil {
		return err
	}
	defer lock.Release()

	var in io.Reader = cmd.InOrStdin()
	if source != "-" {
		file, err := os.Open(source)
		if err != nil {
			return err
		}
		defer file.Close()
		in = file
	}
	ctx := cmd.Context()
	manager, err := backup.Open(ctx, backup.Options{Path: path, Migrate: true, AppVersion: version.Current().Version})
	if err != nil {
		return err
	}
	defer manager.Close()
	staged, err := manager.Stage(ctx, in)
	if err != nil {
		return err
	}
	defer staged.Discard()
	state, err := manager.Current(ctx, "")
	if err != nil {
		return err
	}

	out := cmd.ErrOrStderr()
	summary := staged.Summary
	made := "Backup made " + summary.CreatedAt.Local().Format("2 Jan 2006 15:04 MST")
	if summary.CreatedBy != "" {
		made += " by " + summary.CreatedBy
	}
	if summary.AppVersion != "" {
		made += " with my-home " + summary.AppVersion
	}
	fmt.Fprintf(out, "%s.\nIt holds %s.\n", made, backup.Describe(summary.Counts))
	if hasData(state.Counts) {
		fmt.Fprintf(out, "This server holds %s, which will be wiped and replaced.\n", backup.Describe(state.Counts))
	}
	if staged.Admins == 0 {
		fmt.Fprintln(out, "The backup has no admin who can sign in. Afterwards, add one with: my-home user add <username> --admin")
	}
	if !restoreYes {
		fmt.Fprint(out, "Type RESTORE to go ahead: ")
		line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return err
		}
		if strings.TrimSpace(line) != "RESTORE" {
			return errors.New("restore cancelled; nothing was changed")
		}
	}
	result, err := manager.Apply(ctx, staged, cliActor)
	if err != nil {
		if result.Restored {
			return err
		}
		return fmt.Errorf("restore failed, and nothing was changed: %w", err)
	}
	fmt.Fprintf(out, "Restored %s. Everyone must sign in again.\nThe data it replaced is saved in %s.\n", backup.Describe(result.Counts), result.SafetyCopy)
	return nil
}

func hasData(counts map[string]int) bool {
	for _, n := range counts {
		if n > 0 {
			return true
		}
	}
	return false
}
