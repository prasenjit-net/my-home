package app

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"golang.org/x/term"

	"github.com/prasenjit-net/my-home/internal/auth"
	"github.com/prasenjit-net/my-home/internal/config"
)

var (
	userAdmin bool
	userName  string
)

var userCmd = &cobra.Command{
	Use:   "user",
	Short: "Manage the accounts that can sign in",
	Long: `Manage the accounts that can sign in to my-home.

Create the first admin here: my-home has no page for it, so the first visitor
to a new server cannot make themselves admin. Admins manage other accounts in
the app. These commands work while the server runs.`,
}

var userAddCmd = &cobra.Command{
	Use:   "add <username>",
	Short: "Create an account, asking for its password",
	Example: `  my-home user add alice --admin --name "Alice"
  docker exec -it my-home my-home user add alice --admin`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return withUsers(cmd, func(ctx context.Context, users *auth.Service) error {
			password, err := askPassword(cmd)
			if err != nil {
				return err
			}
			role := auth.RoleUser
			if userAdmin {
				role = auth.RoleAdmin
			}
			user, err := users.AddUser(ctx, args[0], userName, role, password, false)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Created %s (%s), who can sign in now.\n", user.Username, user.Role)
			if needs, _ := users.NeedsAdmin(ctx); needs {
				fmt.Fprintln(cmd.OutOrStdout(), "No one is an admin yet. Add one with --admin to manage accounts in the app.")
			}
			return nil
		})
	},
}

var userResetCmd = &cobra.Command{
	Use:   "reset-password <username>",
	Short: "Set an account's password and sign it out everywhere",
	Args:  cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		return withUsers(cmd, func(ctx context.Context, users *auth.Service) error {
			password, err := askPassword(cmd)
			if err != nil {
				return err
			}
			user, err := users.ResetPassword(ctx, args[0], password, false)
			if errors.Is(err, auth.ErrNotFound) {
				return fmt.Errorf("no account is named %q", args[0])
			}
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Changed the password of %s and signed them out everywhere.\n", user.Username)
			return nil
		})
	},
}

var userListCmd = &cobra.Command{
	Use:   "list",
	Short: "List accounts",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, _ []string) error {
		return withUsers(cmd, func(ctx context.Context, users *auth.Service) error {
			list, err := users.Store().ListUsers(ctx)
			if err != nil {
				return err
			}
			if len(list) == 0 {
				fmt.Fprintln(cmd.OutOrStdout(), "No accounts yet. Create an admin with: my-home user add <username> --admin")
				return nil
			}
			out := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 4, 2, ' ', 0)
			fmt.Fprintln(out, "USERNAME\tNAME\tROLE\tSTATUS")
			for _, user := range list {
				status := "active"
				if user.Disabled {
					status = "disabled"
				}
				fmt.Fprintf(out, "%s\t%s\t%s\t%s\n", user.Username, user.DisplayName, user.Role, status)
			}
			return out.Flush()
		})
	},
}

func init() {
	userAddCmd.Flags().BoolVar(&userAdmin, "admin", false, "Make the account an admin, who can manage accounts")
	userAddCmd.Flags().StringVar(&userName, "name", "", "Name to show in the app (default: the username)")
	userCmd.AddCommand(userAddCmd, userResetCmd, userListCmd)
	rootCmd.AddCommand(userCmd)
}

// withUsers opens the database named by tasks.database_path, which holds
// accounts as well as tasks.
func withUsers(cmd *cobra.Command, run func(context.Context, *auth.Service) error) error {
	// A mistake such as a short password needs its message, not the usage,
	// and main prints the message.
	cmd.SilenceUsage, cmd.SilenceErrors = true, true
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	ctx := cmd.Context()
	store, err := auth.OpenStore(ctx, cfg.Tasks.DatabasePath)
	if err != nil {
		return fmt.Errorf("open %s: %w", cfg.Tasks.DatabasePath, err)
	}
	defer store.Close()
	users, err := auth.NewService(auth.Options{Store: store})
	if err != nil {
		return err
	}
	return run(ctx, users)
}

// askPassword reads a password twice without echo from a terminal, or one
// line from piped input.
func askPassword(cmd *cobra.Command) (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		line, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		password := strings.TrimRight(line, "\r\n")
		return password, auth.ValidatePassword(password)
	}
	for {
		fmt.Fprint(cmd.ErrOrStderr(), "Password (at least 12 characters): ")
		password, err := readSecret(fd)
		fmt.Fprintln(cmd.ErrOrStderr())
		if err != nil {
			return "", err
		}
		if err := auth.ValidatePassword(password); err != nil {
			fmt.Fprintf(cmd.ErrOrStderr(), "%s. Try again.\n", capitalize(err.Error()))
			continue
		}
		fmt.Fprint(cmd.ErrOrStderr(), "Same password again: ")
		again, err := readSecret(fd)
		fmt.Fprintln(cmd.ErrOrStderr())
		if err != nil {
			return "", err
		}
		if again != password {
			fmt.Fprintln(cmd.ErrOrStderr(), "The passwords differ. Try again.")
			continue
		}
		return password, nil
	}
}

func capitalize(text string) string {
	if text == "" {
		return text
	}
	return strings.ToUpper(text[:1]) + text[1:]
}
