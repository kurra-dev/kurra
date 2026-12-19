package app

import (
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/kurra-dev/kurra/internal/config"
	"github.com/kurra-dev/kurra/internal/db"
	"github.com/kurra-dev/kurra/internal/githubauth"
)

const configUsage = `usage: kurra config <command> [file ...]

  check    validate the configuration (environment variables and config files)
           without starting kurra or connecting to anything
  print    show every setting's value and where it comes from: env, file or
           default; secrets are hidden
  example  print a reference config file that names every setting

Files given on the command line are used in place of KURRA_CONFIG_FILE.
`

// runConfigCommand runs `kurra config ...` and returns the exit code.
func runConfigCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprint(stderr, configUsage)
		return 2
	}
	cmd, files := args[0], args[1:]
	if len(files) > 0 {
		if err := os.Setenv(config.FileEnv, strings.Join(files, ",")); err != nil {
			_, _ = fmt.Fprintln(stderr, err)
			return 1
		}
	}
	switch cmd {
	case "check":
		return configCheck(stdout, stderr)
	case "print":
		return configPrint(stdout, stderr)
	case "example":
		config.Load()
		_, _ = fmt.Fprint(stdout, config.Reference(config.Settings()))
		return 0
	case "help", "-h", "--help":
		_, _ = fmt.Fprint(stdout, configUsage)
		return 0
	}
	_, _ = fmt.Fprintf(stderr, "kurra config: unknown command %q\n\n%s", cmd, configUsage)
	return 2
}

// validateConfig is the startup check kurra runs before serving.
func validateConfig(cfg config.Config) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	if err := db.CheckDSN(cfg.DatabaseURL); err != nil {
		return fmt.Errorf("KURRA_DATABASE_URL: %w", err)
	}
	_, err := githubauth.ParseJoinPolicy(cfg.GitHubJoinAny, cfg.GitHubJoinOrgs, cfg.GitHubJoinEmailDomains, cfg.GitHubJoinUsers)
	return err
}

func configCheck(stdout, stderr io.Writer) int {
	cfg := config.Load()
	for _, w := range cfg.Warnings() {
		_, _ = fmt.Fprintln(stderr, "warning: "+w)
	}
	if err := validateConfig(cfg); err != nil {
		_, _ = fmt.Fprintln(stderr, "invalid configuration:")
		for line := range strings.SplitSeq(err.Error(), "\n") {
			_, _ = fmt.Fprintln(stderr, "  "+line)
		}
		return 1
	}
	files := os.Getenv(config.FileEnv)
	if files == "" {
		files = "no config file"
	}
	_, _ = fmt.Fprintf(stdout, "ok: %s\n", files)
	return 0
}

func configPrint(stdout, stderr io.Writer) int {
	cfg := config.Load()
	tw := tabwriter.NewWriter(stdout, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "SETTING\tVARIABLE\tSOURCE\tVALUE")
	for _, s := range config.Settings() {
		value, source := settingValue(s)
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", s.Path, s.Env, source, value)
	}
	if err := tw.Flush(); err != nil {
		_, _ = fmt.Fprintln(stderr, err)
		return 1
	}
	for _, w := range cfg.Warnings() {
		_, _ = fmt.Fprintln(stderr, "warning: "+w)
	}
	if err := validateConfig(cfg); err != nil {
		_, _ = fmt.Fprintln(stderr, "invalid configuration: "+err.Error())
		return 1
	}
	return 0
}

func settingValue(s config.Setting) (string, config.Source) {
	v, ok := config.Lookup(s.Env)
	source := config.SourceDefault
	if ok {
		source = config.SourceFile
		if e, set := os.LookupEnv(s.Env); set && e != "" {
			source = config.SourceEnv
		}
	}
	switch {
	case ok && s.Secret:
		return "(set, hidden)", source
	case ok:
		return v, source
	}
	def, known := config.Default(s.Env)
	switch {
	case !known || def == "":
		return "(none)", source
	case s.Secret && s.DefaultDoc == "":
		return "(hidden)", source
	}
	return def, source
}
