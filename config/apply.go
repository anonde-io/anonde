package config

import (
	"errors"
	"sort"
	"strings"

	"github.com/anonde-io/anonde/analyzer"
)

// Apply removes the disabled recognizers from reg and adds the custom ones.
// It is all or nothing: on error reg is unchanged.
//
// It fails on a disable entry that is NER-backed (use ANALYZER_BACKEND=patterns)
// or unknown, and on a custom name already in reg. Run it once, at boot.
func (c *RecognizerConfig) Apply(reg *analyzer.RecognizerRegistry) error {
	if reg == nil {
		return errors.New("recognizer config: nil registry")
	}
	registered := map[string]bool{}
	var names []string
	for _, r := range reg.All() {
		if !registered[r.Name()] {
			names = append(names, r.Name())
		}
		registered[r.Name()] = true
	}
	sort.Strings(names)

	var is issues
	unknown := false
	for _, d := range c.disable {
		switch {
		case analyzer.IsNERRecognizerName(d.name):
			is.add(d.node, d.path, "%q is an NER recognizer and cannot be disabled here; "+
				"set ANALYZER_BACKEND=patterns to run without NER", d.name)
		case !registered[d.name]:
			unknown = true
			if s := suggestName(d.name, names); s != "" {
				is.add(d.node, d.path, "no built-in recognizer is named %q; did you mean %q?", d.name, s)
			} else {
				is.add(d.node, d.path, "no built-in recognizer is named %q (names are case-sensitive)", d.name)
			}
		}
	}
	for _, e := range c.custom {
		if registered[e.rec.name] {
			is.add(e.name, e.path+".name", "%q is the name of a built-in recognizer; pick another name "+
				"(to replace the built-in, list it under disable and give yours a new name)", e.rec.name)
		}
	}
	if unknown {
		// Positionless, so it sorts last.
		is = append(is, Issue{Message: "the recognizers this server runs are: " + strings.Join(names, ", ")})
	}
	if err := is.err(c.source); err != nil {
		return err
	}

	for _, d := range c.disable {
		reg.Remove(d.name)
	}
	for _, e := range c.custom {
		reg.Add(e.rec)
	}
	return nil
}

// suggestName returns the registered name that matches name ignoring case,
// with or without the "Recognizer" suffix, or "".
func suggestName(name string, names []string) string {
	for _, n := range names {
		if strings.EqualFold(n, name) || strings.EqualFold(n, name+"Recognizer") {
			return n
		}
	}
	return ""
}
