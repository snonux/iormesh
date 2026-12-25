// Command iormesheval runs the LLM introspection eval (docs/milestones.md M5):
// a question set over a scenario's collected trace, put to the model
// command the operator names. `mage eval` runs it; it is never part of
// `mage test`. All logic lives in internal/eval.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"

	"git.buetow.org/iormesh/internal/eval"
	"git.buetow.org/iormesh/internal/shellcomp"
	"git.buetow.org/iormesh/internal/version"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "-version" {
		fmt.Println(version.Version)
		return
	}
	if code, ok := shellcomp.Tool(eval.Completion(), os.Args[1:], os.Stdout, os.Stderr); ok {
		os.Exit(code)
	}
	o, err := eval.ParseFlags(os.Args[1:], os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		os.Exit(2)
	}
	if err == nil {
		err = eval.Main(context.Background(), o, os.Stdout)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "iormesheval: %v\n", err)
		os.Exit(1)
	}
}
