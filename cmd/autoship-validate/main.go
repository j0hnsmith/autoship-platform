// Command autoship-validate checks an app's config files and the namespaces
// registry.
//
//	go run ./cmd/autoship-validate app <dir>
//	go run ./cmd/autoship-validate registry [--strict] [<file>]
package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/j0hnsmith/autoship-platform/internal/validate"
)

const usage = `usage:
  autoship-validate app <dir>
      Check <dir>/autoship.yaml, and that <dir>/fly.toml agrees with it.
      When both are valid, print name=<app name>.
  autoship-validate registry [--strict] [<file>]
      Check the namespaces registry (default: namespaces.yaml) and list the
      values still to be filled in. With --strict, those are errors too.
`

const (
	exitOK      = 0
	exitInvalid = 1
	exitUsage   = 2
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	switch args[0] {
	case "app":
		return runApp(args[1:], stdout, stderr)
	case "registry":
		return runRegistry(args[1:], stdout, stderr)
	}
	fmt.Fprint(stderr, usage)
	return exitUsage
}

func runApp(args []string, stdout, stderr io.Writer) int {
	if len(args) != 1 || args[0] == "" || args[0][0] == '-' {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	name, r := validate.App(args[0])
	printReport(stderr, r)
	if len(r.Errors) > 0 {
		return exitInvalid
	}
	// Only this line goes to standard output: a workflow appends it to
	// $GITHUB_OUTPUT.
	fmt.Fprintf(stdout, "name=%s\n", name)
	return exitOK
}

func runRegistry(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("registry", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() { fmt.Fprint(stderr, usage) }
	strict := flags.Bool("strict", false, "values still to be filled in are errors")
	if flags.Parse(args) != nil || flags.NArg() > 1 {
		if flags.NArg() > 1 {
			fmt.Fprint(stderr, usage) // also for --strict after the file
		}
		return exitUsage
	}
	file := "namespaces.yaml"
	if flags.NArg() == 1 {
		file = flags.Arg(0)
	}

	_, r := validate.Registry(file)
	for _, b := range r.Blanks {
		fmt.Fprintln(stdout, "blank: "+b)
	}
	printReport(stderr, r)
	if len(r.Errors) > 0 {
		return exitInvalid
	}
	if *strict && len(r.Blanks) > 0 {
		fmt.Fprintf(stderr, "error: %s: %d values are still blank (TODO), and --strict allows none\n", file, len(r.Blanks))
		return exitInvalid
	}
	return exitOK
}

func printReport(w io.Writer, r *validate.Report) {
	for _, n := range r.Notices {
		fmt.Fprintln(w, "notice: "+n)
	}
	for _, e := range r.Errors {
		fmt.Fprintln(w, "error: "+e)
	}
}
