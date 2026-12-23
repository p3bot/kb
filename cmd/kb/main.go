// Command kb is the p3bot agent knowledge base.
package main

import (
	"os"

	"github.com/p3bot/x/clikit/fault"
	"github.com/p3bot/x/clikit/interrupt"
	"github.com/p3bot/x/clikit/mode"
	"github.com/p3bot/x/clikit/output"

	"github.com/p3bot/kb/internal/cli"
)

func main() {
	err := interrupt.Run(cli.Execute)
	err = output.New(os.Stdout, os.Stderr, mode.Modes{}).Err(err)
	os.Exit(fault.ExitCode(err))
}
