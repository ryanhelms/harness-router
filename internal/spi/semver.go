package spi

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	semverRE      = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$`)
	rangeTokenRE  = regexp.MustCompile(`^(<=|>=|<|>|=|\^|~)?(.+)$`)
	digitsOnlyRE  = regexp.MustCompile(`^\d+$`)
)

// Semver represents a parsed Semantic Version 2.0.0 tuple.
type Semver struct {
	Major int
	Minor int
	Patch int
	Pre   []string
}

// ParseSemver parses a SemVer 2.0.0 string.
func ParseSemver(raw string) (Semver, bool) {
	m := semverRE.FindStringSubmatch(strings.TrimSpace(raw))
	if m == nil {
		return Semver{}, false
	}
	maj, err1 := strconv.Atoi(m[1])
	minV, err2 := strconv.Atoi(m[2])
	pat, err3 := strconv.Atoi(m[3])
	if err1 != nil || err2 != nil || err3 != nil {
		return Semver{}, false
	}
	var pre []string
	if m[4] != "" {
		pre = strings.Split(m[4], ".")
	}
	return Semver{Major: maj, Minor: minV, Patch: pat, Pre: pre}, true
}

// CompareSemver orders a vs b per SemVer 2.0.0 (-1, 0, +1).
func CompareSemver(a, b Semver) int {
	if a.Major != b.Major {
		if a.Major < b.Major {
			return -1
		}
		return 1
	}
	if a.Minor != b.Minor {
		if a.Minor < b.Minor {
			return -1
		}
		return 1
	}
	if a.Patch != b.Patch {
		if a.Patch < b.Patch {
			return -1
		}
		return 1
	}
	if len(a.Pre) == 0 && len(b.Pre) == 0 {
		return 0
	}
	if len(a.Pre) == 0 {
		return 1
	}
	if len(b.Pre) == 0 {
		return -1
	}
	limit := len(a.Pre)
	if len(b.Pre) > limit {
		limit = len(b.Pre)
	}
	for i := 0; i < limit; i++ {
		if i >= len(a.Pre) {
			return -1
		}
		if i >= len(b.Pre) {
			return 1
		}
		ai, bi := a.Pre[i], b.Pre[i]
		if ai == bi {
			continue
		}
		an := digitsOnlyRE.MatchString(ai)
		bn := digitsOnlyRE.MatchString(bi)
		if an && bn {
			av, _ := strconv.Atoi(ai)
			bv, _ := strconv.Atoi(bi)
			if av < bv {
				return -1
			}
			return 1
		}
		if an {
			return -1
		}
		if bn {
			return 1
		}
		if ai < bi {
			return -1
		}
		return 1
	}
	return 0
}

// ChannelToDefaultVersion returns the default SemVer for a contract's Option C epoch channel.
func ChannelToDefaultVersion(contractID string) string {
	at := strings.LastIndex(contractID, "@")
	if at < 0 {
		return "1.0.0"
	}
	epoch := contractID[at+1:]
	if strings.HasPrefix(epoch, "0.") {
		return epoch + ".0"
	}
	return epoch + ".0.0"
}

// MatchesChannel verifies that version satisfies the contract's Option C epoch channel (@1 or @0.1).
func MatchesChannel(contractID, version string) bool {
	sv, ok := ParseSemver(version)
	if !ok {
		return false
	}
	at := strings.LastIndex(contractID, "@")
	if at < 0 {
		return false
	}
	epoch := contractID[at+1:]
	if strings.HasPrefix(epoch, "0.") {
		minor, err := strconv.Atoi(strings.TrimPrefix(epoch, "0."))
		return err == nil && sv.Major == 0 && sv.Minor == minor
	}
	major, err := strconv.Atoi(epoch)
	return err == nil && sv.Major == major
}

// SatisfiesSemver reports whether version satisfies rangeExpr (^, ~, >=, <=, >, <, =, *, ||).
func SatisfiesSemver(version, rangeExpr string, includePrerelease bool) bool {
	trimmed := strings.TrimSpace(rangeExpr)
	if trimmed == "" || trimmed == "*" {
		return true
	}
	sv, ok := ParseSemver(version)
	if !ok {
		return false
	}
	for _, branch := range strings.Split(trimmed, "||") {
		tokens := strings.Fields(branch)
		if len(tokens) == 0 {
			continue
		}
		okBranch := true
		preMatch := false
		for _, tok := range tokens {
			if tok == "*" || tok == "x" || tok == "X" {
				continue
			}
			m := rangeTokenRE.FindStringSubmatch(tok)
			if m == nil {
				okBranch = false
				break
			}
			op := m[1]
			if op == "" {
				op = "="
			}
			tv, okTarget := ParseSemver(m[2])
			if !okTarget {
				okBranch = false
				break
			}
			if len(tv.Pre) > 0 && tv.Major == sv.Major && tv.Minor == sv.Minor && tv.Patch == sv.Patch {
				preMatch = true
			}
			switch op {
			case "^":
				var upper Semver
				switch {
				case tv.Major > 0:
					upper = Semver{Major: tv.Major + 1}
				case tv.Minor > 0:
					upper = Semver{Major: 0, Minor: tv.Minor + 1}
				default:
					upper = Semver{Major: 0, Minor: 0, Patch: tv.Patch + 1}
				}
				if CompareSemver(sv, tv) < 0 || CompareSemver(sv, upper) >= 0 {
					okBranch = false
				}
			case "~":
				upper := Semver{Major: tv.Major, Minor: tv.Minor + 1}
				if CompareSemver(sv, tv) < 0 || CompareSemver(sv, upper) >= 0 {
					okBranch = false
				}
			default:
				cmp := CompareSemver(sv, tv)
				switch op {
				case "=":
					if cmp != 0 {
						okBranch = false
					}
				case ">":
					if cmp <= 0 {
						okBranch = false
					}
				case ">=":
					if cmp < 0 {
						okBranch = false
					}
				case "<":
					if cmp >= 0 {
						okBranch = false
					}
				case "<=":
					if cmp > 0 {
						okBranch = false
					}
				default:
					okBranch = false
				}
			}
			if !okBranch {
				break
			}
		}
		if okBranch && (len(sv.Pre) == 0 || includePrerelease || preMatch) {
			return true
		}
	}
	return false
}
