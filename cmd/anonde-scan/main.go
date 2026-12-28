// Command anonde-scan scans files for PII with the patterns-only engine and
// exits non-zero on findings, so it can gate a CI build.
//
// Matched values are never printed without --show-values: CI logs are often
// public. Usage and exit codes: usageText (options.go) and docs/CLI.md.
package main

import "os"

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
