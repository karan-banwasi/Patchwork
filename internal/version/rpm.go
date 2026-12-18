package version

import (
	"cmp"
	"strings"
)

func compareEVR(a, b string, arch bool) int {
	ea, a := extractEpoch(a, brewEpochRegex)
	eb, b := extractEpoch(b, brewEpochRegex)
	if ea != eb {
		return cmp.Compare(ea, eb)
	}
	va, ra := splitPkgRelease(a)
	vb, rb := splitPkgRelease(b)
	if n := compareSegments(va, vb, arch); n != 0 {
		return n
	}
	if arch && (ra == "" || rb == "") {
		return 0
	}
	return compareSegments(ra, rb, arch)
}
func letter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
func segment(s string, arch bool) (int, string, string) {
	i := 0
	for i < len(s) && !letter(s[i]) && !isASCIIDigit(s[i]) {
		if !arch {
			switch s[i] {
			case '~':
				return -1, "", s[i+1:]
			case '^':
				return 1, "", s[i+1:]
			}
		}
		i++
	}
	if i == len(s) {
		return 0, "", ""
	}
	j := i
	if letter(s[i]) {
		for j < len(s) && letter(s[j]) {
			j++
		}
		return 2, s[i:j], s[j:]
	}
	for j < len(s) && isASCIIDigit(s[j]) {
		j++
	}
	return 3, strings.TrimLeft(s[i:j], "0"), s[j:]
}

// RPM orders tilde before the base and caret after the base but before a new segment.
// Arch treats trailing alphabetic segments as pre-releases.
func compareSegments(a, b string, arch bool) int {
	for {
		ka, x, restA := segment(a, arch)
		kb, y, restB := segment(b, arch)
		if ka != kb {
			if arch && (ka == 0 && kb == 2 || ka == 2 && kb == 0) {
				return cmp.Compare(kb, ka)
			}
			return cmp.Compare(ka, kb)
		}
		if ka == 0 {
			return 0
		}
		if ka == 3 && len(x) != len(y) {
			return cmp.Compare(len(x), len(y))
		}
		if x != y {
			return strings.Compare(x, y)
		}
		a, b = restA, restB
	}
}
