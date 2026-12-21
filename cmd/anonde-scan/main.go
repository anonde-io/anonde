// Command anonde-scan scans files for PII with the anonde patterns-only
// engine and exits non-zero when it finds any, so it can gate a CI build.
// It is the anonde counterpart to presidio-cli.
//
// The engine is anonde.DefaultAnalyzerEngine: pure Go, no NER model, no
// CGO. Findings are reported with file, line and column; the matched value
// is never printed unless --show-values is given, because CI logs are often
// public.
//
// Usage and exit codes are in usageText (options.go) and docs/CLI.md.
package main

import "os"

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
