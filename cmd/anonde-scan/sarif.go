package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
)

// SARIF 2.1.0 output, hand-rolled with encoding/json (no SARIF dependency).
// Spec: OASIS SARIF v2.1.0 (errata01). GitHub code scanning reads the
// subset described in "SARIF support for code scanning"; the fields below
// cover what that page lists as required (tool.driver.name, rules with
// id / shortDescription / fullDescription / help, result message and one
// physical location with a region).

const (
	sarifSchema  = "https://json.schemastore.org/sarif-2.1.0.json"
	sarifVersion = "2.1.0"
	toolInfoURI  = "https://github.com/anonde-io/anonde"
)

type sarifLog struct {
	Schema  string     `json:"$schema"`
	Version string     `json:"version"`
	Runs    []sarifRun `json:"runs"`
}

type sarifRun struct {
	Tool        sarifTool         `json:"tool"`
	Invocations []sarifInvocation `json:"invocations"`
	ColumnKind  string            `json:"columnKind"`
	Results     []sarifResult     `json:"results"`
}

type sarifTool struct {
	Driver sarifDriver `json:"driver"`
}

type sarifDriver struct {
	Name           string      `json:"name"`
	InformationURI string      `json:"informationUri"`
	Version        string      `json:"version"`
	Rules          []sarifRule `json:"rules"`
}

type sarifRule struct {
	ID                   string             `json:"id"`
	Name                 string             `json:"name"`
	ShortDescription     sarifText          `json:"shortDescription"`
	FullDescription      sarifText          `json:"fullDescription"`
	Help                 sarifText          `json:"help"`
	DefaultConfiguration sarifConfiguration `json:"defaultConfiguration"`
	Properties           sarifRuleProps     `json:"properties"`
}

type sarifRuleProps struct {
	Tags []string `json:"tags"`
}

type sarifConfiguration struct {
	Level string `json:"level"`
}

type sarifText struct {
	Text string `json:"text"`
}

type sarifInvocation struct {
	ExecutionSuccessful        bool                `json:"executionSuccessful"`
	ExitCode                   int                 `json:"exitCode"`
	ToolExecutionNotifications []sarifNotification `json:"toolExecutionNotifications"`
}

type sarifNotification struct {
	Level     string          `json:"level"`
	Message   sarifText       `json:"message"`
	Locations []sarifLocation `json:"locations,omitempty"`
}

type sarifResult struct {
	RuleID     string           `json:"ruleId"`
	RuleIndex  int              `json:"ruleIndex"`
	Level      string           `json:"level"`
	Message    sarifText        `json:"message"`
	Locations  []sarifLocation  `json:"locations"`
	Properties sarifResultProps `json:"properties"`
}

type sarifResultProps struct {
	Score      float64 `json:"score"`
	Recognizer string  `json:"recognizer"`
}

type sarifLocation struct {
	PhysicalLocation sarifPhysicalLocation `json:"physicalLocation"`
}

type sarifPhysicalLocation struct {
	ArtifactLocation sarifArtifactLocation `json:"artifactLocation"`
	Region           *sarifRegion          `json:"region,omitempty"`
}

type sarifArtifactLocation struct {
	URI string `json:"uri"`
}

type sarifRegion struct {
	StartLine   int        `json:"startLine"`
	StartColumn int        `json:"startColumn"`
	EndLine     int        `json:"endLine"`
	EndColumn   int        `json:"endColumn"`
	Snippet     *sarifText `json:"snippet,omitempty"`
}

func writeSARIF(w io.Writer, rep *report, code int) error {
	level := "warning"
	if rep.failed() {
		level = "error"
	}

	types := sortedEntityTypes(rep.findings)
	ruleIndex := make(map[string]int, len(types))
	rules := make([]sarifRule, 0, len(types))
	for i, t := range types {
		ruleIndex[t] = i
		rules = append(rules, sarifRule{
			ID:               t,
			Name:             ruleName(t),
			ShortDescription: sarifText{Text: "Possible " + t + " in text"},
			FullDescription: sarifText{Text: "The anonde patterns engine matched text that looks like " + t +
				". The matched value is not included unless anonde-scan ran with --show-values."},
			Help: sarifText{Text: "Remove the value or replace it with synthetic data. If it is a known false positive, " +
				"pass it to anonde-scan with --allow, or exclude the file with --exclude."},
			DefaultConfiguration: sarifConfiguration{Level: level},
			Properties:           sarifRuleProps{Tags: []string{"pii", "privacy"}},
		})
	}

	results := make([]sarifResult, 0, len(rep.findings))
	for _, f := range rep.findings {
		msg := fmt.Sprintf("%s detected by %s (score %.2f)", f.EntityType, f.Recognizer, f.Score)
		region := &sarifRegion{StartLine: f.Line, StartColumn: f.Column, EndLine: f.EndLine, EndColumn: f.EndColumn}
		if rep.showValues {
			msg += ": " + strconv.Quote(f.Value)
			region.Snippet = &sarifText{Text: f.Value}
		}
		results = append(results, sarifResult{
			RuleID:    f.EntityType,
			RuleIndex: ruleIndex[f.EntityType],
			Level:     level,
			Message:   sarifText{Text: msg},
			Locations: []sarifLocation{{PhysicalLocation: sarifPhysicalLocation{
				ArtifactLocation: sarifArtifactLocation{URI: sarifURI(f.Path)},
				Region:           region,
			}}},
			Properties: sarifResultProps{Score: f.Score, Recognizer: f.Recognizer},
		})
	}

	notes := make([]sarifNotification, 0)
	for _, s := range rep.skipped {
		if s.Reason != skipTooLarge {
			continue
		}
		notes = append(notes, sarifNotification{
			Level:     "warning",
			Message:   sarifText{Text: s.Path + ": " + skipMessage(s)},
			Locations: []sarifLocation{{PhysicalLocation: sarifPhysicalLocation{ArtifactLocation: sarifArtifactLocation{URI: sarifURI(s.Path)}}}},
		})
	}
	for _, e := range rep.errs {
		notes = append(notes, sarifNotification{
			Level:     "error",
			Message:   sarifText{Text: e.Path + ": " + errText(e.Err)},
			Locations: []sarifLocation{{PhysicalLocation: sarifPhysicalLocation{ArtifactLocation: sarifArtifactLocation{URI: sarifURI(e.Path)}}}},
		})
	}

	doc := sarifLog{
		Schema:  sarifSchema,
		Version: sarifVersion,
		Runs: []sarifRun{{
			Tool: sarifTool{Driver: sarifDriver{
				Name:           "anonde-scan",
				InformationURI: toolInfoURI,
				Version:        toolVersion(),
				Rules:          rules,
			}},
			Invocations: []sarifInvocation{{
				ExecutionSuccessful:        len(rep.errs) == 0,
				ExitCode:                   code,
				ToolExecutionNotifications: notes,
			}},
			ColumnKind: "unicodeCodePoints",
			Results:    results,
		}},
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(doc)
}

// sarifURI turns a display path into a SARIF artifact URI. Relative paths
// stay relative with forward slashes (GitHub resolves them from the
// repository root); absolute paths become file:// URIs. Both are
// percent-encoded, and net/url prefixes "./" when a relative path's first
// segment holds a colon, so it cannot be misread as a URI scheme.
func sarifURI(p string) string {
	slash := filepath.ToSlash(p)
	if filepath.IsAbs(p) {
		if !strings.HasPrefix(slash, "/") {
			slash = "/" + slash // Windows drive path: C:/x -> /C:/x
		}
		return (&url.URL{Scheme: "file", Path: slash}).String()
	}
	return (&url.URL{Path: slash}).String()
}

// ruleName turns EMAIL_ADDRESS into EmailAddress (SARIF rule names are
// conventionally PascalCase identifiers).
func ruleName(entity string) string {
	var b strings.Builder
	for _, part := range strings.Split(entity, "_") {
		if part == "" {
			continue
		}
		b.WriteString(part[:1])
		b.WriteString(strings.ToLower(part[1:]))
	}
	return b.String()
}
