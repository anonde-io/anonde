// Package textscan finds runs of overlapping term occurrences in near-linear
// time, even for periodic terms in repetitive text.
package textscan

import "strings"

// OverlapRuns calls fn with [start, end) for every maximal run of overlapping
// occurrences of needle in haystack. Touching occurrences are separate runs;
// it stops early when fn returns false.
//
// After an occurrence at pos the next starts no earlier than pos+p (p is the
// needle's smallest period); periodicRun finds the repeats at pos+kp without
// a new search each.
func OverlapRuns(haystack, needle string, fn func(start, end int) bool) {
	m := len(needle)
	if m == 0 || m > len(haystack) {
		return
	}
	p := 0 // the needle's period, computed at the first occurrence
	runStart, runEnd := -1, -1
	for from := 0; from+m <= len(haystack); {
		i := strings.Index(haystack[from:], needle)
		if i < 0 {
			break
		}
		if p == 0 {
			p = period(needle)
		}
		first := from + i
		last := first
		if p < m {
			last += p * (periodicRun(haystack, first+m, p) / p)
		}
		if runEnd > first {
			runEnd = last + m // overlaps the current run
		} else {
			if runEnd >= 0 && !fn(runStart, runEnd) {
				return
			}
			runStart, runEnd = first, last+m
		}
		// Closer occurrences would imply a period smaller than p.
		from = last + p
	}
	if runEnd >= 0 {
		fn(runStart, runEnd)
	}
}

// periodicRun returns the largest L with haystack[k] == haystack[k-p] for
// every k in [j, j+L), comparing in blocks.
func periodicRun(haystack string, j, p int) int {
	const block = 4096
	k := j
	for k < len(haystack) {
		n := min(block, len(haystack)-k)
		if haystack[k:k+n] == haystack[k-p:k-p+n] {
			k += n
			continue
		}
		for haystack[k] == haystack[k-p] {
			k++
		}
		break
	}
	return k - j
}

// period returns the smallest period of s (len(s) if none), via the KMP failure function.
func period(s string) int {
	fail := make([]int, len(s)+1)
	fail[0] = -1
	k := -1
	for i := 0; i < len(s); i++ {
		for k >= 0 && s[k] != s[i] {
			k = fail[k]
		}
		k++
		fail[i+1] = k
	}
	return len(s) - fail[len(s)]
}
