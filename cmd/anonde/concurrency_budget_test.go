package main

import (
	"strings"
	"testing"
)

// TestConcurrencyPeakMiB pins the boot log's estimate to the formula the
// Helm chart sizes pods with (deploy/helm/anonde/templates/_helpers.tpl:
// body rounded up to whole MiB, 64 + body × (40 + 20 × (cap − 1))) and to
// the figures docs/DEPLOYMENT.md derives from it.
func TestConcurrencyPeakMiB(t *testing.T) {
	const mib = 1 << 20
	cases := []struct {
		maxBytes int64
		cap      int
		want     int64
	}{
		{10 * mib, 16, 3464}, // DEPLOYMENT.md: cap 16 at the 10 MiB default
		{1 * mib, 16, 404},   // the chart's patterns default
		{1 * mib, 1, 104},
		{mib + 1, 1, 144}, // a partial MiB counts as a whole one, as in the chart
		{1 * mib, 0, 104}, // no cap: the estimate for one request
	}
	for _, c := range cases {
		if got := concurrencyPeakMiB(c.maxBytes, c.cap); got != c.want {
			t.Errorf("concurrencyPeakMiB(%d, %d) = %d, want %d", c.maxBytes, c.cap, got, c.want)
		}
	}
}

// TestConcurrencyBudgetLine checks the boot log's memory figures: none
// without a body cap, ×1.5 with the bbolt store as in the Helm chart, and
// the first request apart from each further one when nothing caps
// concurrency.
func TestConcurrencyBudgetLine(t *testing.T) {
	const mib = 1 << 20
	cases := []struct {
		maxBytes int64
		cap      int
		bbolt    bool
		want     []string
		not      []string
	}{
		{0, 4, false, []string{"NO BODY CAP", "without bound"}, []string{"MiB"}},
		{0, 0, true, []string{"NO BODY CAP"}, []string{"MiB"}},
		{10 * mib, 16, false, []string{"max 16 in-flight", "≈ 3464 MiB at a 10 MiB body cap"}, []string{"bbolt"}},
		{10 * mib, 16, true, []string{"≈ 5196 MiB at a 10 MiB body cap", "×1.5 for the bbolt store"}, nil},
		{10 * mib, 0, false, []string{"UNLIMITED", "one request can take about 464 MiB", "about 200 MiB more"}, nil},
		{10 * mib, -3, true, []string{"UNLIMITED", "about 696 MiB", "about 300 MiB more"}, nil},
	}
	for _, c := range cases {
		line := concurrencyBudgetLine(c.maxBytes, c.cap, c.bbolt)
		for _, w := range c.want {
			if !strings.Contains(line, w) {
				t.Errorf("concurrencyBudgetLine(%d, %d, %v) = %q, want it to say %q", c.maxBytes, c.cap, c.bbolt, line, w)
			}
		}
		for _, n := range c.not {
			if strings.Contains(line, n) {
				t.Errorf("concurrencyBudgetLine(%d, %d, %v) = %q, must not say %q", c.maxBytes, c.cap, c.bbolt, line, n)
			}
		}
	}
}

// TestStoreIsBbolt checks the boot log's bbolt test against the labels
// selectStoreBackend really returns.
func TestStoreIsBbolt(t *testing.T) {
	for _, backend := range []string{"memory", "bbolt"} {
		t.Run(backend, func(t *testing.T) {
			t.Setenv("STORE_BACKEND", backend)
			t.Setenv("ANONDE_DATA_DIR", t.TempDir())
			t.Setenv("ANONDE_VAULT_KEY", "")
			_, _, label, closeStore := selectStoreBackend(0, 0)
			defer closeStore()
			if got, want := storeIsBbolt(label), backend == "bbolt"; got != want {
				t.Fatalf("storeIsBbolt(%q) = %v, want %v", label, got, want)
			}
		})
	}
}
