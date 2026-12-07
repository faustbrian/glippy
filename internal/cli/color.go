package cli

import (
	"io"
	"os"
	"strings"
)

// colorMode is the --color setting of the lint and check commands.
type colorMode string

const (
	colorAuto colorMode = "auto"
	colorAlways colorMode = "always"
	colorNever colorMode = "never"
)

func parseColorMode(value string) (colorMode, bool) {
	switch mode := colorMode(value); mode {
	case colorAuto, colorAlways, colorNever:
		return mode, true
	default:
		return "", false
	}
}

// parseColorFlag reads a --color=<mode> or --color <mode> argument at index.
// It reports how many extra arguments it consumed, whether the argument is a
// colour flag, and whether its mode is valid.
func parseColorFlag(arguments []string, index int) (colorMode, int, bool, bool) {
	argument := arguments[index]
	switch {
	case strings.HasPrefix(argument, "--color="):
		mode, valid := parseColorMode(strings.TrimPrefix(argument, "--color="))
		return mode, 0, true, valid
	case argument == "--color" && index + 1 < len(arguments):
		mode, valid := parseColorMode(arguments[index + 1])
		return mode, 1, true, valid
	default:
		return "", 0, false, false
	}
}

// colorEnabled decides whether human output to output is coloured. An
// explicit always or never wins. In auto mode a non-empty NO_COLOR turns
// colour off, a non-empty CLICOLOR_FORCE or FORCE_COLOR other than 0 turns it
// on, and otherwise output is coloured only when it is a terminal.
func colorEnabled(mode colorMode, lookup func(string) (string, bool), output io.Writer) bool {
	switch mode {
	case colorAlways:
		return true
	case colorNever:
		return false
	}
	if value, found := lookup("NO_COLOR"); found && value != "" {
		return false
	}
	for _, name := range []string{"CLICOLOR_FORCE", "FORCE_COLOR"} {
		if value, found := lookup(name); found && value != "" && value != "0" {
			return true
		}
	}
	return isTerminal(output)
}

// stdoutColor decides whether human output written to stdout is coloured.
func stdoutColor(mode colorMode, stdout io.Writer) bool {
	return colorEnabled(mode, os.LookupEnv, stdout)
}
