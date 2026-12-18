package version

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Pre-release phase weights (lower means earlier/older)
const (
	phaseLessThan = -3.0
	phaseDev      = -2.0
	phasePreOther = -1.4
	phaseAlpha    = -1.3
	phaseBeta     = -1.2
	phasePreview  = -1.15
	phaseRC       = -1.1
	phaseFinal    = 0.0
	phasePost     = 1.0
)

var (
	// PEP 440 epoch: e.g. "1!2.0.0"
	pep440EpochRegex = regexp.MustCompile(`^(\d+)!`)
	// Debian/Brew epoch: e.g. "1:2.0.0"
	brewEpochRegex = regexp.MustCompile(`^(\d+):`)
	// Brew revision: e.g. "1.16.0_1"
	brewRevisionRegex = regexp.MustCompile(`_(\d+)$`)
	// SemVer build metadata: e.g. "+build.123"
	buildMetadataRegex = regexp.MustCompile(`\+[0-9A-Za-z.\-_]+`)
	// Pre-release tag regex: matches optional separator followed by tag and optional integer
	phaseTagRegex = regexp.MustCompile(`(?i)([._-]?(?:dev|nightly|alpha|preview|beta|candidate|post|rev)|(?:[._-]|\d)(?:rc|[abcr]))([0-9]*)`)
)

// Compare returns -1 if v1 < v2 (v2 is newer), 0 if v1 == v2, and 1 if v1 > v2 (v1 is newer).
func Compare(ecosystem, v1, v2 string) int {
	v1 = strings.TrimSpace(v1)
	v2 = strings.TrimSpace(v2)

	if v1 == v2 {
		return 0
	}
	if v1 == "" {
		return -1
	}
	if v2 == "" {
		return 1
	}

	// Handle special sentinel values
	if strings.EqualFold(v1, "unknown") || strings.EqualFold(v1, "dev") {
		if strings.EqualFold(v2, "unknown") || strings.EqualFold(v2, "dev") {
			return 0
		}
		return -1
	}
	if strings.EqualFold(v2, "unknown") || strings.EqualFold(v2, "dev") {
		return 1
	}

	eco := strings.ToLower(ecosystem)

	switch eco {
	case "rpm", "dnf", "zypper":
		return compareEVR(v1, v2, false)
	case "arch", "pacman":
		return compareEVR(v1, v2, true)
	}
	if isLinuxEcosystem(eco) {
		return compareLinuxPkg(v1, v2)
	}

	// Strip build metadata (+...) before comparing non-Linux ecosystems
	v1Clean := buildMetadataRegex.ReplaceAllString(v1, "")
	v2Clean := buildMetadataRegex.ReplaceAllString(v2, "")

	switch eco {
	case "uv", "python", "pypi", "pipx":
		return comparePEP440(v1Clean, v2Clean)
	case "brew", "homebrew":
		return compareBrew(v1Clean, v2Clean)
	default:
		return compareGeneric(v1Clean, v2Clean)
	}
}

func isLinuxEcosystem(eco string) bool {
	switch eco {
	case "apt", "deb", "debian", "dnf", "zypper", "rpm", "pacman", "arch":
		return true
	default:
		return false
	}
}

// IsUpgrade reports whether available is strictly newer than current (current < available).
func IsUpgrade(ecosystem, current, available string) bool {
	return Compare(ecosystem, current, available) < 0
}

func compareLinuxPkg(v1, v2 string) int {
	// Parse epochs
	e1, v1Rest := extractEpoch(v1, brewEpochRegex)
	e2, v2Rest := extractEpoch(v2, brewEpochRegex)
	if e1 != e2 {
		if e1 < e2 {
			return -1
		}
		return 1
	}

	u1, r1 := splitPkgRelease(v1Rest)
	u2, r2 := splitPkgRelease(v2Rest)

	if cmp := compareLinuxSegment(u1, u2); cmp != 0 {
		return cmp
	}
	if r1 != "" || r2 != "" {
		return compareLinuxSegment(r1, r2)
	}
	return 0
}

func linuxCharOrder(b byte) int {
	switch {
	case b == '~':
		return -1
	case b == 0:
		return 0
	case (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z'):
		return int(b)
	default:
		return int(b) + 256
	}
}

// compareLinuxSegment compares Debian/RPM version strings following dpkg
// rules: '~' sorts before end-of-string, letters sort before non-letters, and digit
// runs are compared numerically without leading zeros.
func compareLinuxSegment(a, b string) int {
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		// Compare non-digit runs
		for (i < len(a) && !isASCIIDigit(a[i])) || (j < len(b) && !isASCIIDigit(b[j])) {
			var ca, cb byte
			if i < len(a) && !isASCIIDigit(a[i]) {
				ca = a[i]
			}
			if j < len(b) && !isASCIIDigit(b[j]) {
				cb = b[j]
			}
			oa, ob := linuxCharOrder(ca), linuxCharOrder(cb)
			if oa < ob {
				return -1
			}
			if oa > ob {
				return 1
			}
			if ca == 0 && cb == 0 {
				break
			}
			i++
			j++
		}

		// Skip leading zeros in digit runs
		for i < len(a) && a[i] == '0' {
			i++
		}
		for j < len(b) && b[j] == '0' {
			j++
		}

		startA, startB := i, j
		for i < len(a) && isASCIIDigit(a[i]) {
			i++
		}
		for j < len(b) && isASCIIDigit(b[j]) {
			j++
		}
		da, db := a[startA:i], b[startB:j]
		if len(da) != len(db) {
			if len(da) < len(db) {
				return -1
			}
			return 1
		}
		if da != db {
			if da < db {
				return -1
			}
			return 1
		}
	}
	return 0
}

func isASCIIDigit(b byte) bool {
	return b >= '0' && b <= '9'
}

func splitPkgRelease(s string) (upstream, release string) {
	if idx := strings.LastIndex(s, "-"); idx != -1 {
		return s[:idx], s[idx+1:]
	}
	return s, ""
}

func compareBrew(v1, v2 string) int {
	// Parse epochs
	e1, v1Rest := extractEpoch(v1, brewEpochRegex)
	e2, v2Rest := extractEpoch(v2, brewEpochRegex)
	if e1 != e2 {
		if e1 < e2 {
			return -1
		}
		return 1
	}

	// Parse revisions
	r1, v1Core := extractRevision(v1Rest)
	r2, v2Core := extractRevision(v2Rest)

	cmp := compareGeneric(v1Core, v2Core)
	if cmp != 0 {
		return cmp
	}
	if r1 < r2 {
		return -1
	}
	if r1 > r2 {
		return 1
	}
	return 0
}

func comparePEP440(v1, v2 string) int {
	e1, v1Rest := extractEpoch(v1, pep440EpochRegex)
	e2, v2Rest := extractEpoch(v2, pep440EpochRegex)
	if e1 != e2 {
		if e1 < e2 {
			return -1
		}
		return 1
	}
	return compareGeneric(v1Rest, v2Rest)
}

func extractEpoch(v string, re *regexp.Regexp) (int, string) {
	if m := re.FindStringSubmatch(v); len(m) == 2 {
		epoch, _ := strconv.Atoi(m[1])
		return epoch, v[len(m[0]):]
	}
	return 0, v
}

func extractRevision(v string) (int, string) {
	if m := brewRevisionRegex.FindStringSubmatch(v); len(m) == 2 {
		rev, _ := strconv.Atoi(m[1])
		return rev, v[:len(v)-len(m[0])]
	}
	return 0, v
}

type parsedVersion struct {
	segments []int
	phase    float64
	phaseNum int
	preParts []string
}

func isFinalReleaseTag(tag string) bool {
	switch strings.ToLower(strings.TrimSpace(tag)) {
	case "stable", "final", "release", "ga", "rtm":
		return true
	default:
		return false
	}
}

func applyUnlistedSuffix(pv *parsedVersion, core string, idx int) string {
	if core[idx] == '-' {
		suffix := core[idx+1:]
		if plus := strings.IndexByte(suffix, '+'); plus != -1 {
			suffix = suffix[:plus]
		}
		suffix = strings.ToLower(strings.TrimSpace(suffix))
		if suffix != "" && !isFinalReleaseTag(suffix) {
			pv.phase = phasePreOther
			pv.preParts = strings.Split(suffix, ".")
		}
	}
	return core[:idx]
}

func parseVersion(v string) parsedVersion {
	isLessThan := false
	trimmed := strings.TrimSpace(v)
	if strings.HasPrefix(trimmed, "<") && !strings.HasPrefix(trimmed, "<=") {
		isLessThan = true
		v = strings.TrimSpace(strings.TrimPrefix(trimmed, "<"))
	}

	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")

	pv := parsedVersion{phase: phaseFinal}

	core := v
	loc := phaseTagRegex.FindStringSubmatchIndex(v)
	if len(loc) >= 4 {
		start := loc[0]
		tagWithSep := strings.ToLower(v[loc[2]:loc[3]])
		if len(tagWithSep) > 0 && tagWithSep[0] >= '0' && tagWithSep[0] <= '9' {
			start++
			tagWithSep = tagWithSep[1:]
		}
		tag := strings.TrimLeft(tagWithSep, "._-")
		afterTagIdx := loc[3]

		// Single letter tags (a, b, c, r) must not be followed by letters (e.g. -release, -candidate)
		if len(tag) == 1 && afterTagIdx < len(v) && ((v[afterTagIdx] >= 'a' && v[afterTagIdx] <= 'z') || (v[afterTagIdx] >= 'A' && v[afterTagIdx] <= 'Z')) {
			if idx := strings.IndexAny(core, "-+"); idx != -1 {
				core = applyUnlistedSuffix(&pv, core, idx)
			}
		} else {
			core = v[:start]
			numStr := v[loc[4]:loc[5]]

			switch tag {
			case "post", "rev", "r":
				pv.phase = phasePost
			case "dev", "nightly":
				pv.phase = phaseDev
			case "rc", "c", "candidate":
				pv.phase = phaseRC
			case "preview":
				pv.phase = phasePreview
			case "alpha", "a":
				pv.phase = phaseAlpha
			case "beta", "b":
				pv.phase = phaseBeta
			}

			if numStr != "" {
				if n, err := strconv.Atoi(numStr); err == nil {
					pv.phaseNum = n
				}
			} else {
				// Extract following number if any, e.g. -rc.1
				rest := v[loc[1]:]
				pv.phaseNum = extractTagInt(rest, "")
			}
		}
	} else if idx := strings.IndexAny(core, "-+"); idx != -1 {
		core = applyUnlistedSuffix(&pv, core, idx)
	}

	if isLessThan && pv.phase == phaseFinal {
		pv.phase = phaseLessThan
	}

	parts := strings.Split(core, ".")
	for _, p := range parts {
		clean := strings.TrimSpace(p)
		if n, err := strconv.Atoi(clean); err == nil {
			pv.segments = append(pv.segments, n)
		} else {
			// Extract leading digits if any
			var digits string
			for _, r := range clean {
				if unicode.IsDigit(r) {
					digits += string(r)
				} else {
					break
				}
			}
			if digits != "" {
				if n, err := strconv.Atoi(digits); err == nil {
					pv.segments = append(pv.segments, n)
				}
			}
		}
	}

	return pv
}

func extractTagInt(s, tag string) int {
	idx := strings.Index(s, tag)
	if idx == -1 {
		return 0
	}
	rest := strings.TrimLeft(s[idx+len(tag):], ".-_")
	var numStr string
	for _, r := range rest {
		if unicode.IsDigit(r) {
			numStr += string(r)
		} else {
			break
		}
	}
	if numStr != "" {
		if n, err := strconv.Atoi(numStr); err == nil {
			return n
		}
	}
	return 0
}

func compareGeneric(v1, v2 string) int {
	p1 := parseVersion(v1)
	p2 := parseVersion(v2)

	// Compare core numeric segments
	maxLen := len(p1.segments)
	if len(p2.segments) > maxLen {
		maxLen = len(p2.segments)
	}

	for i := 0; i < maxLen; i++ {
		s1 := 0
		if i < len(p1.segments) {
			s1 = p1.segments[i]
		}
		s2 := 0
		if i < len(p2.segments) {
			s2 = p2.segments[i]
		}
		if s1 < s2 {
			return -1
		}
		if s1 > s2 {
			return 1
		}
	}

	// Compare pre-release/post-release phases
	if p1.phase < p2.phase {
		return -1
	}
	if p1.phase > p2.phase {
		return 1
	}

	// If phases are identical, compare phase numbers (e.g. rc1 vs rc2)
	if p1.phaseNum < p2.phaseNum {
		return -1
	}
	if p1.phaseNum > p2.phaseNum {
		return 1
	}

	if len(p1.preParts) > 0 || len(p2.preParts) > 0 {
		return comparePreParts(p1.preParts, p2.preParts)
	}

	return 0
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func comparePreParts(a, b []string) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] == b[i] {
			continue
		}
		aNum, bNum := isAllDigits(a[i]), isAllDigits(b[i])
		switch {
		case aNum && bNum:
			na, _ := strconv.Atoi(a[i])
			nb, _ := strconv.Atoi(b[i])
			if na < nb {
				return -1
			}
			if na > nb {
				return 1
			}
		case aNum != bNum:
			if aNum {
				return -1
			}
			return 1
		default:
			if a[i] < b[i] {
				return -1
			}
			return 1
		}
	}
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	return 0
}

// EvaluateConstraint evaluates whether versionStr satisfies the given constraint string
// in the context of the package ecosystem.
//
// Supported operators and formats:
//   - Empty constraint: returns false, nil (unconditional pin blocks all upgrades)
//   - Exact: "22.1.0", "=22.1.0", "==22.1.0"
//   - Relational: "<23", "<=22.5.0", ">1.0.0", ">=1.0.0", "!=2.0.0"
//   - Tilde: "~1.2.3" (patch-level updates allowed; >=1.2.3 and <1.3.0)
//   - Caret: "^1.2.3" (minor/patch updates allowed; >=1.2.3 and <2.0.0)
//   - Compound: comma-separated list of constraints, e.g. ">=20.0, <23.0"
//
// Return value:
//   - true: versionStr satisfies constraint (target is allowed / compatible)
//   - false: versionStr violates constraint (target is blocked / pinned)
func EvaluateConstraint(ecosystem, versionStr, constraint string) (bool, error) {
	constraint = strings.TrimSpace(constraint)
	if constraint == "" {
		return false, nil
	}
	versionStr = strings.TrimSpace(versionStr)
	if versionStr == "" {
		return false, nil
	}

	clauses := strings.Split(constraint, ",")
	for _, rawClause := range clauses {
		clause := strings.TrimSpace(rawClause)
		if clause == "" {
			continue
		}

		var op, ref string
		switch {
		case strings.HasPrefix(clause, "<="):
			op = "<="
			ref = clause[2:]
		case strings.HasPrefix(clause, ">="):
			op = ">="
			ref = clause[2:]
		case strings.HasPrefix(clause, "=="):
			op = "=="
			ref = clause[2:]
		case strings.HasPrefix(clause, "!="):
			op = "!="
			ref = clause[2:]
		case strings.HasPrefix(clause, "~="):
			op = "~="
			ref = clause[2:]
		case strings.HasPrefix(clause, "<"):
			op = "<"
			ref = clause[1:]
		case strings.HasPrefix(clause, ">"):
			op = ">"
			ref = clause[1:]
		case strings.HasPrefix(clause, "="):
			op = "="
			ref = clause[1:]
		case strings.HasPrefix(clause, "~"):
			op = "~"
			ref = clause[1:]
		case strings.HasPrefix(clause, "^"):
			op = "^"
			ref = clause[1:]
		default:
			op = "="
			ref = clause
		}

		ref = strings.TrimSpace(ref)
		if ref == "" {
			return false, fmt.Errorf("invalid constraint %q: missing version operand", clause)
		}
		if strings.HasPrefix(ref, "<") || strings.HasPrefix(ref, ">") || strings.HasPrefix(ref, "=") || strings.HasPrefix(ref, "~") || strings.HasPrefix(ref, "^") || strings.HasPrefix(ref, "!") || strings.ContainsAny(ref, " \t\r\n") || !strings.ContainsAny(ref, "0123456789") {
			return false, fmt.Errorf("invalid constraint %q: invalid version operand %q", clause, ref)
		}

		switch op {
		case "<":
			if Compare(ecosystem, versionStr, ref) >= 0 {
				return false, nil
			}
		case "<=":
			if Compare(ecosystem, versionStr, ref) > 0 {
				return false, nil
			}
		case ">":
			if Compare(ecosystem, versionStr, ref) <= 0 {
				return false, nil
			}
		case ">=":
			if Compare(ecosystem, versionStr, ref) < 0 {
				return false, nil
			}
		case "=", "==":
			if Compare(ecosystem, versionStr, ref) != 0 {
				return false, nil
			}
		case "!=":
			if Compare(ecosystem, versionStr, ref) == 0 {
				return false, nil
			}
		case "~", "~=":
			// Lower bound: >= ref
			if Compare(ecosystem, versionStr, ref) < 0 {
				return false, nil
			}
			// Upper bound: next minor
			pv := parseVersion(ref)
			var upperBound string
			if len(pv.segments) >= 2 {
				upperBound = fmt.Sprintf("%d.%d.0", pv.segments[0], pv.segments[1]+1)
			} else if len(pv.segments) == 1 {
				upperBound = fmt.Sprintf("%d.0.0", pv.segments[0]+1)
			} else {
				upperBound = ref
			}
			if Compare(ecosystem, versionStr, upperBound) >= 0 {
				return false, nil
			}
		case "^":
			// Lower bound: >= ref
			if Compare(ecosystem, versionStr, ref) < 0 {
				return false, nil
			}
			// Upper bound: next major (or next minor if major is 0, etc.)
			pv := parseVersion(ref)
			var upperBound string
			if len(pv.segments) == 0 {
				upperBound = ref
			} else if pv.segments[0] > 0 {
				upperBound = fmt.Sprintf("%d.0.0", pv.segments[0]+1)
			} else if len(pv.segments) > 1 && pv.segments[1] > 0 {
				upperBound = fmt.Sprintf("0.%d.0", pv.segments[1]+1)
			} else if len(pv.segments) > 2 {
				upperBound = fmt.Sprintf("0.0.%d", pv.segments[2]+1)
			} else {
				upperBound = "1.0.0"
			}
			if Compare(ecosystem, versionStr, upperBound) >= 0 {
				return false, nil
			}
		}
	}

	return true, nil
}
