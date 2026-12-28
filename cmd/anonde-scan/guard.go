package main

import (
	"context"
	"fmt"
	"runtime"
	"sort"
	"strings"
	"sync"

	"github.com/anonde-io/anonde/analyzer"
)

// The engine logs and tolerates a pattern recognizer's panic or error and
// returns the other recognizers' results. For the gate that file was not fully
// scanned, so guardedRecognizer records the failure for the file instead.
type guardedRecognizer struct{ analyzer.EntityRecognizer }

type failuresKey struct{}

// recognizerFailures collects the failures of one file's analysis; recognizers
// run concurrently.
type recognizerFailures struct {
	mu   sync.Mutex
	msgs []string
}

func (f *recognizerFailures) add(msg string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.msgs = append(f.msgs, msg)
}

func (f *recognizerFailures) err() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.msgs) == 0 {
		return nil
	}
	sort.Strings(f.msgs)
	return fmt.Errorf("%s", strings.Join(f.msgs, "; "))
}

// guardEngine returns an engine over the same recognizers, each guarded.
func guardEngine(eng *analyzer.AnalyzerEngine) *analyzer.AnalyzerEngine {
	reg := analyzer.NewRecognizerRegistry()
	for _, r := range eng.Registry.All() {
		reg.Add(guardedRecognizer{r})
	}
	return analyzer.NewAnalyzerEngine(reg)
}

// ContextKeywords keeps the wrapped recognizer's keywords visible to the engine.
func (g guardedRecognizer) ContextKeywords() map[string][]string {
	if cp, ok := g.EntityRecognizer.(analyzer.ContextProvider); ok {
		return cp.ContextKeywords()
	}
	return nil
}

func (g guardedRecognizer) Analyze(ctx context.Context, text string, entities []string, language string) (res []analyzer.RecognizerResult, err error) {
	fails, _ := ctx.Value(failuresKey{}).(*recognizerFailures)
	if fails == nil {
		return g.EntityRecognizer.Analyze(ctx, text, entities, language)
	}
	defer func() {
		if p := recover(); p != nil {
			msg := "recognizer " + g.Name() + " panicked"
			// Only a runtime error's text: another panic value could quote the input.
			if re, ok := p.(runtime.Error); ok {
				msg += ": " + re.Error()
			}
			fails.add(msg)
			res, err = nil, nil
		}
	}()
	res, err = g.EntityRecognizer.Analyze(ctx, text, entities, language)
	if err != nil {
		fails.add(fmt.Sprintf("recognizer %s failed: %v", g.Name(), err))
		return nil, nil
	}
	return res, nil
}
