package main

import (
	_ "embed"
	"errors"
	"io"
)

// Completion scripts are embedded so the belay binary can print them without
// needing the source tree: belay completion <shell>.
var (
	//go:embed _belay
	zshCompletion string
	//go:embed belay.bash
	bashCompletion string
	//go:embed belay.fish
	fishCompletion string
)

// cmdCompletion handles `belay completion [SHELL]`.
func cmdCompletion(args []string, stdout io.Writer) error {
	const help = "usage: belay completion (zsh|bash|fish)"
	if len(args) == 1 {
		var script string
		switch args[0] {
		case "zsh":
			script = zshCompletion
		case "bash":
			script = bashCompletion
		case "fish":
			script = fishCompletion
		case "-h", "--help":
			_, err := io.WriteString(stdout, help+"\n")
			return err
		}
		if script != "" {
			_, err := io.WriteString(stdout, script)
			return err
		}
	}
	return errors.New(help)
}
