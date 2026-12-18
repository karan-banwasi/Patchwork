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
	if arch {
		if n := compareArchSegments(va, vb); n != 0 {
			return n
		}
		if ra == "" || rb == "" {
			return 0
		}
		return compareArchSegments(ra, rb)
	}
	if n := compareSegments(va, vb, false); n != 0 {
		return n
	}
	return compareSegments(ra, rb, false)
}
func letter(c byte) bool  { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }
func isAlnum(c byte) bool { return letter(c) || isASCIIDigit(c) }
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
func compareSegments(a, b string, arch bool) int {
	for {
		ka, x, restA := segment(a, arch)
		kb, y, restB := segment(b, arch)
		if ka != kb {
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

// compareArchSegments mirrors libalpm's alpm_pkg_vercmp segment rules.
func compareArchSegments(a, b string) int {
	i, j := 0, 0
	for {
		sepStartA, sepStartB := i, j
		for i < len(a) && !isAlnum(a[i]) {
			i++
		}
		for j < len(b) && !isAlnum(b[j]) {
			j++
		}
		if i == len(a) || j == len(b) {
			if i == len(a) && j == len(b) {
				return 0
			}
			if i < len(a) {
				if i == sepStartA && !isASCIIDigit(a[i]) {
					return -1
				}
				return 1
			}
			if j == sepStartB && !isASCIIDigit(b[j]) {
				return 1
			}
			return -1
		}
		if sepA, sepB := i-sepStartA, j-sepStartB; sepA != sepB {
			return cmp.Compare(sepA, sepB)
		}
		numA, segA, nextA := readArchSegment(a, i)
		numB, segB, nextB := readArchSegment(b, j)
		if numA != numB {
			if numA {
				return 1
			}
			return -1
		}
		if numA {
			segA = strings.TrimLeft(segA, "0")
			segB = strings.TrimLeft(segB, "0")
			if len(segA) != len(segB) {
				return cmp.Compare(len(segA), len(segB))
			}
		}
		if segA != segB {
			return strings.Compare(segA, segB)
		}
		i, j = nextA, nextB
	}
}

func readArchSegment(s string, start int) (isNum bool, seg string, next int) {
	end := start
	if isASCIIDigit(s[start]) {
		for end < len(s) && isASCIIDigit(s[end]) {
			end++
		}
		return true, s[start:end], end
	}
	for end < len(s) && letter(s[end]) {
		end++
	}
	return false, s[start:end], end
}
