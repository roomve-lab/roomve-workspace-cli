// Command wr is the command line of Roomve Workspace.
package main

import (
	"os"

	"github.com/roomve-lab/roomve-workspace-cli/internal/cmd"
)

func main() {
	os.Exit(cmd.Execute())
}
