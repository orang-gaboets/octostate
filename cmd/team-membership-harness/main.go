// Command team-membership-harness runs the versioned offline membership
// removal safety fixture. It has no live GitHub client or credential inputs.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/orang-gaboets/octostate/internal/membershipharness"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("team-membership-harness", flag.ContinueOnError)
	flags.SetOutput(stderr)
	manifestPath := flags.String("manifest", "", "path to a local versioned offline fixture manifest")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() != 0 {
		writeDiagnostic(stderr, "unexpected positional arguments\n")
		return 2
	}
	if *manifestPath == "" {
		writeDiagnostic(stderr, "--manifest is required\n")
		return 2
	}

	manifest, err := membershipharness.LoadManifest(*manifestPath)
	if err != nil {
		writeDiagnostic(stderr, "offline manifest: %v\n", err)
		return 2
	}
	report, err := membershipharness.RunOffline(context.Background(), manifest)
	if err != nil {
		writeDiagnostic(stderr, "offline harness: %v\n", err)
		return 2
	}
	if err := json.NewEncoder(stdout).Encode(report); err != nil {
		writeDiagnostic(stderr, "write offline report: %v\n", err)
		return 2
	}
	for _, result := range report.Cases {
		if result.Status != membershipharness.StatusSimulatedPass && result.Status != membershipharness.StatusSatisfiedAbsent {
			return 1
		}
	}
	return 0
}

func writeDiagnostic(stderr io.Writer, format string, args ...any) {
	if _, err := fmt.Fprintf(stderr, format, args...); err != nil {
		return
	}
}
