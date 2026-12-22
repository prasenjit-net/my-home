package app

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/joho/godotenv"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"

	"github.com/prasenjit-net/my-home/internal/config"
)

var (
	cfgFile string
	uiFS    fs.FS
	rootCmd = &cobra.Command{
		Use:   "my-home",
		Short: "Home automation, AI assistant, and voice conversations",
		Long:  "A personal project for home automation, an AI assistant, and voice conversations.",
	}
)

func Execute(files fs.FS) {
	uiFS = files
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func init() {
	cobra.OnInitialize(initConfig)

	rootCmd.PersistentFlags().StringVarP(&cfgFile, "config", "c", "", "config file (default: ./config.yaml)")
	rootCmd.AddCommand(serveCmd)
	rootCmd.AddCommand(initCmd)
	rootCmd.AddCommand(versionCmd)
}

func initConfig() {
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "."
	}

	loadDotenv(cwd)

	v := viper.GetViper()
	config.SetDefaults(v)
	v.SetEnvPrefix("APP")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()

	if cfgFile != "" {
		v.SetConfigFile(cfgFile)
	} else {
		v.SetConfigName("config")
		v.SetConfigType("yaml")
		v.AddConfigPath(cwd)
	}

	if err := v.ReadInConfig(); err == nil {
		fmt.Fprintf(os.Stderr, "Using config file: %s\n", v.ConfigFileUsed())
	}
}

// configFilePath is the config file my-home reads, or would create: -c, or
// config.yaml in the current directory.
func configFilePath() string {
	if cfgFile != "" {
		return cfgFile
	}
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "."
	}
	return filepath.Join(cwd, "config.yaml")
}

// reloadConfig reads the files setup just wrote, as a restart would: .env
// into the environment, then config.yaml into viper.
func reloadConfig() error {
	cwd, err := os.Getwd()
	if err != nil {
		cwd = "."
	}
	loadDotenv(cwd)
	v := viper.GetViper()
	v.SetConfigFile(configFilePath())
	if err := v.ReadInConfig(); err != nil {
		return fmt.Errorf("read the new config: %w", err)
	}
	fmt.Fprintf(os.Stderr, "Using config file: %s\n", v.ConfigFileUsed())
	return nil
}

// dotenvOwned holds the variables set from .env files, as opposed to ones
// the real environment already had. A restart may replace the former with
// what the files say now, but never the latter: those were set on purpose,
// such as by `docker run -e`.
var dotenvOwned = map[string]bool{}

// loadDotenv reads .env and .env.local in dir. The first file to set a
// variable wins, and neither overrides the real environment.
func loadDotenv(dir string) {
	wanted := map[string]string{}
	for _, name := range []string{".env", ".env.local"} {
		values, err := godotenv.Read(filepath.Join(dir, name))
		if err != nil {
			continue
		}
		for key, value := range values {
			if _, seen := wanted[key]; !seen {
				wanted[key] = value
			}
		}
	}
	for key := range dotenvOwned {
		if _, still := wanted[key]; !still {
			os.Unsetenv(key)
			delete(dotenvOwned, key)
		}
	}
	for key, value := range wanted {
		if _, set := os.LookupEnv(key); set && !dotenvOwned[key] {
			continue
		}
		_ = os.Setenv(key, value)
		dotenvOwned[key] = true
	}
}
