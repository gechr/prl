// Command prl searches, filters, displays and acts on GitHub pull requests.
package main

import (
	"os"

	"github.com/gechr/prl/internal/command"
)

func main() {
	os.Exit(command.Run())
}
