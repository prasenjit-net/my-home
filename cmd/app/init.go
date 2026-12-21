package app

import (
	"fmt"
	"os"
	"os/signal"
	"path/filepath"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/prasenjit-net/my-home/internal/setup"
)

var (
	initForce bool
	initYes   bool
	initPath  string
)

var initCmd = &cobra.Command{
	Use:   "init",
	Short: "Set up config.yaml and .env, asking for each setting",
	Long: `Set up config.yaml and .env for my-home.

init asks for each setting, showing the default in [brackets]: the current
value when the files already exist, or my-home's default. Press Enter to keep
it. API keys and tokens are read without echo and saved to .env, readable only
by you. Settings init does not ask about, and other variables in .env, are
kept.

With --yes, init asks nothing and accepts every default. It then creates only
the files that are missing, unless --force is also given.`,
	Example: `  my-home init            # answer each question
  my-home init -y         # accept every default
  my-home init -y --force # rewrite existing files with their current values`,
	Args: cobra.NoArgs,
	RunE: runInit,
}

func init() {
	initCmd.Flags().BoolVarP(&initYes, "yes", "y", false, "Accept every default without asking")
	initCmd.Flags().BoolVarP(&initForce, "force", "f", false, "Rewrite existing files without asking for confirmation")
	initCmd.Flags().StringVarP(&initPath, "path", "p", ".", "Directory to set up")
}

func runInit(cmd *cobra.Command, _ []string) error {
	dir, err := filepath.Abs(initPath)
	if err != nil {
		return fmt.Errorf("resolve path: %w", err)
	}
	options := setup.Options{Dir: dir, Yes: initYes, Force: initForce, In: os.Stdin, Out: cmd.OutOrStdout()}
	if fd := int(os.Stdin.Fd()); term.IsTerminal(fd) {
		options.ReadSecret = func() (string, error) { return readSecret(fd) }
	}
	return setup.Run(options)
}

// readSecret reads a line without echo, and restores the terminal if the
// user presses Ctrl-C meanwhile.
func readSecret(fd int) (string, error) {
	state, err := term.GetState(fd)
	if err != nil {
		return "", err
	}
	interrupted := make(chan os.Signal, 1)
	signal.Notify(interrupted, os.Interrupt)
	done := make(chan struct{})
	defer func() {
		signal.Stop(interrupted)
		close(done)
	}()
	go func() {
		select {
		case <-interrupted:
			_ = term.Restore(fd, state)
			fmt.Fprintln(os.Stderr)
			os.Exit(130)
		case <-done:
		}
	}()
	secret, err := term.ReadPassword(fd)
	return string(secret), err
}
