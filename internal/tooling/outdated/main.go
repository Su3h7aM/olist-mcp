// Command outdated reports every pin of this repository that is behind the
// latest stable release (D0048).
//
// Every pin is read from the file that holds it: the mise configuration,
// go.mod, the Containerfile, the Compose files, the vendored Datastar bundle and
// the reference table. No version is repeated here, so the report cannot drift
// from the files it checks.
//
// The command needs the network and is not part of the gate. A request that
// fails is an error, never "all current".
package main

import (
	"os"
)

func main() {
	os.Exit(run(os.Stdout, os.Stderr))
}
