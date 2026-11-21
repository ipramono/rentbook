// Command rentbook turns quarterly bank/card exports into per-property books.
package main

import (
	"os"

	"github.com/ipramono/rentbook/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
