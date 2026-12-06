// Command verifier checks raffle draws without trusting the server's code. It re-implements the specification in
// internal/draws (on purpose it does not import it).
//
// Give it a conducted draw's certificate (GET /v1/draws/{id}/certificate) and, optionally, its certificate_hash and
// full entry list; it checks the drand beacon against the pinned quicknet key, the seed against its commitment, the
// prize fund and each prize, and that every winning ticket is the algorithm's pick.
//
//	go run ./tools/verifier draw -certificate cert.json -hash HEX [-entries entries.jsonl]
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "verifier:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) > 0 && args[0] == "draw" {
		return runDraw(args[1:], out)
	}
	return errors.New("usage: verifier draw -certificate cert.json [-hash HEX] [-entries entries.jsonl]")
}
