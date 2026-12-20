// Command gta6save edits GTA VI story saves (Xbox Series build v1.0.2.1, as VIctory, larp and VODKA store them).
// A Go port of github.com/0x000NULL/gta6-save-editor by Ethan Aldrich (MIT).
package main

import (
	"os"

	"github.com/alexisbcz/gta6-save-editor-go/internal/cli"
)

func main() { os.Exit(cli.Run(cli.OS(), os.Args[1:])) }
