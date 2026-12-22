package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/prasenjit-net/my-home/internal/addon"
	"github.com/prasenjit-net/my-home/internal/config"
	"github.com/prasenjit-net/my-home/internal/logging"
	"github.com/prasenjit-net/my-home/internal/server"
	"github.com/prasenjit-net/my-home/internal/setup"
	"github.com/prasenjit-net/my-home/internal/version"
)

var (
	devMode  bool
	portFlag int
)

var serveCmd = &cobra.Command{
	Use:   "serve",
	Short: "Start the HTTP server",
	RunE:  runServe,
}

func init() {
	serveCmd.Flags().BoolVar(&devMode, "dev", false, "Enable development mode and proxy UI requests to Vite")
	serveCmd.Flags().IntVarP(&portFlag, "port", "p", 0, "Override server port")
	_ = viper.BindPFlag("server.port", serveCmd.Flags().Lookup("port"))
}

func runServe(cmd *cobra.Command, args []string) error {
	cfg, err := config.Load(viper.GetViper())
	if err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if setup.Needed(configFilePath(), absPath(cfg.Tasks.DatabasePath)) {
		// A first run: collect the settings on a web page, then carry on
		// as a restart would, with the files it wrote.
		if err := runWebSetup(cmd.Context(), cfg); err != nil {
			return err
		}
		if err := reloadConfig(); err != nil {
			return err
		}
		if cfg, err = config.Load(viper.GetViper()); err != nil {
			return fmt.Errorf("load config: %w", err)
		}
	}
	if portFlag > 0 {
		cfg.Server.Port = portFlag
	}

	logger := logging.New(cfg.Logging)
	buildInfo := version.Current()

	appServer, err := server.New(cfg, logger, buildInfo, server.Options{
		DevMode: devMode,
		UIFS:    uiFS,
	})
	if err != nil {
		return err
	}
	if err := appServer.Start(cmd.Context()); err != nil {
		return err
	}

	httpServer := &http.Server{
		Addr:         cfg.Server.Address(),
		Handler:      appServer.Handler(),
		ReadTimeout:  cfg.Server.ReadTimeout,
		WriteTimeout: cfg.Server.WriteTimeout,
		IdleTimeout:  cfg.Server.IdleTimeout,
	}
	httpServer.RegisterOnShutdown(appServer.BeginShutdown)

	errCh := make(chan error, 1)
	go func() {
		logger.Info("starting server",
			"addr", httpServer.Addr,
			"env", cfg.App.Env,
			"dev_mode", devMode,
			"ui_proxy", cfg.UI.DevProxyURL,
		)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var serveErr error
	select {
	case serveErr = <-errCh:
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	}

	// Stop serving requests first, then let the task runtime drain.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.Server.ShutdownTimeout)
	defer cancel()
	shutdownErr := httpServer.Shutdown(shutdownCtx)
	drainCtx, cancelDrain := context.WithTimeout(context.Background(), cfg.Tasks.ShutdownDrain+5*time.Second)
	defer cancelDrain()
	return errors.Join(serveErr, shutdownErr, appServer.Stop(drainCtx))
}

// runWebSetup serves the setup page until it is submitted, or until the
// process is told to stop.
func runWebSetup(parent context.Context, cfg config.Config) error {
	if portFlag > 0 {
		cfg.Server.Port = portFlag
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	logger := logging.New(cfg.Logging)
	inAddOn := addon.Active(os.Getenv)
	codeValue := os.Getenv(setup.CodeEnv)
	if inAddOn && strings.TrimSpace(codeValue) == "" {
		options, err := addon.LoadOptions()
		if err != nil {
			return fmt.Errorf("read the add-on options: %w", err)
		}
		codeValue = options.SetupCode
	}
	code, generated, err := setup.ResolveCode(codeValue)
	if err != nil {
		return err
	}
	shown := "the value of " + setup.CodeEnv
	if inAddOn {
		shown = "the add-on's setup_code option"
	}
	if generated {
		shown = code
	}
	opening := fmt.Sprintf("http://localhost:%d", cfg.Server.Port)
	if inAddOn {
		opening = "http://<your Home Assistant address>:<the add-on's Network port>"
	}
	fmt.Fprintf(os.Stderr, "\nmy-home has no config file or database yet, so it is starting in setup mode.\n"+
		"  Open:        %s\n  Setup code:  %s\n\n", opening, shown)

	ctx, stop := signal.NotifyContext(parent, syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	url, err := setup.Web(ctx, setup.WebOptions{
		Addr:     cfg.Server.Address(),
		Target:   setup.Target{Dir: cwd, ConfigPath: configFilePath()},
		Defaults: cfg,
		Logger:   logger,
		Code:     code,
		AddOn:    inAddOn,
	})
	if errors.Is(err, context.Canceled) {
		return errors.New("setup was interrupted: nothing was written")
	}
	if err != nil {
		return fmt.Errorf("setup: %w", err)
	}
	logger.Info("setup finished, starting my-home", "url", url)
	return nil
}

func absPath(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}
