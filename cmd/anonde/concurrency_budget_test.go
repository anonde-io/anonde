package main

import "testing"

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
