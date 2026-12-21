// Package textscan finds runs of overlapping occurrences of a term in a
// text, in time close to linear in the text even when the term occurs at
// almost every byte ("aa…a" in a long run of "a").
package textscan

import "strings"

// OverlapRuns calls fn for every maximal run of overlapping occurrences of
// needle in haystack, in order: [start, end) runs from the first
// occurrence's start to the last one's end. Occurrences that only touch
// are separate runs. It stops early when fn returns false. An empty needle
// has no occurrences.
//
// After an occurrence at pos, the next one can start no earlier than pos+p,
// where p is the needle's smallest period, and the occurrences at pos+p,
// pos+2p, … follow from how far the text keeps repeating with period p
// (periodicRun), not from a new search each. A term that repeats in a run
// of its own period therefore costs about one pass over the run rather than
// a search per byte.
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
		// No occurrence starts in (last, last+p): two occurrences closer
		// than p would make their distance a period smaller than p.
		from = last + p
	}
	if runEnd >= 0 {
		fn(runStart, runEnd)
	}
}

// periodicRun returns how many bytes from j on repeat the byte p before
// them: the largest L with haystack[k] == haystack[k-p] for every k in
// [j, j+L). With an occurrence of a needle of period p ending at j, there
// are further occurrences at p, 2p, … bytes after it for as long as that
// holds, so L/p of them. It compares in blocks, so a long run costs a few
// memory comparisons rather than a loop step per byte.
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

// period returns the smallest p > 0 such that s[i] == s[i+p] for every i
// with i+p < len(s) (len(s) when s does not repeat), from the
// Knuth-Morris-Pratt failure function.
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
