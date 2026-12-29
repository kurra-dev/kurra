package app

import (
	"fmt"
	"io"
)

const kurraUsage = `usage: kurra [command]

With no command, kurra starts the server. Settings come from environment
variables and the files named in KURRA_CONFIG_FILE.

  config   check, print or show an example of the configuration (kurra config help)
  version  print the version and exit
  help     show this help
`

// runCommand handles a command-line argument. It reports done when it
// handled one, so the server must not start, with the exit code to use.
func runCommand(args []string, version string, stdout, stderr io.Writer) (code int, done bool) {
	if len(args) == 0 {
		return 0, false
	}
	switch args[0] {
	case "config":
		return runConfigCommand(args[1:], stdout, stderr), true
	case "version", "-version", "--version":
		_, _ = fmt.Fprintf(stdout, "kurra %s\n", version)
		return 0, true
	case "help", "-h", "-help", "--help":
		_, _ = fmt.Fprint(stdout, kurraUsage)
		return 0, true
	}
	_, _ = fmt.Fprintf(stderr, "kurra: unknown command %q\n\n%s", args[0], kurraUsage)
	return 2, true
}
