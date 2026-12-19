// Package limits holds the vocabulary for what may be uploaded: byte sizes
// as people write them, lists of allowed file types, and the rules that
// apply to files in one place. It decides nothing about who or where;
// internal/categories resolves the rules of a category and
// internal/uploads enforces them.
package limits

import (
	"fmt"
	"strconv"
	"strings"
)

// Rules are what applies to a file in one place.
type Rules struct {
	// MaxBytes is the largest size of a single file.
	MaxBytes int64
	// Types are the allowed file types; empty allows every type.
	Types Types
}

// ParseBytes parses a byte size such as "5368709120", "500MB" or "5 GiB".
// Decimal suffixes (KB, MB, GB, TB) and binary ones (KiB, MiB, GiB, TiB) are
// both read as powers of 1024, which is what people mean for upload limits.
func ParseBytes(s string) (int64, error) {
	s = strings.TrimSpace(s)
	i := 0
	for i < len(s) && (s[i] >= '0' && s[i] <= '9' || s[i] == '.') {
		i++
	}
	number, unit := s[:i], strings.ToUpper(strings.TrimSpace(s[i:]))
	if number == "" {
		return 0, fmt.Errorf("%q is not a size (examples: 5368709120, 500MB, 5GB)", s)
	}
	value, err := strconv.ParseFloat(number, 64)
	if err != nil {
		return 0, fmt.Errorf("%q is not a size (examples: 5368709120, 500MB, 5GB)", s)
	}
	shift, ok := map[string]uint{
		"": 0, "B": 0,
		"K": 10, "KB": 10, "KIB": 10,
		"M": 20, "MB": 20, "MIB": 20,
		"G": 30, "GB": 30, "GIB": 30,
		"T": 40, "TB": 40, "TIB": 40,
	}[unit]
	if !ok {
		return 0, fmt.Errorf("%q has an unknown unit %q (use KB, MB, GB or TB)", s, unit)
	}
	bytes := value * float64(int64(1)<<shift)
	if bytes >= float64(MaxBytes) {
		return 0, fmt.Errorf("%q is too large", s)
	}
	return int64(bytes), nil
}

// MaxBytes is the largest size ParseBytes accepts (1024 TB): far beyond any
// real limit, and small enough that sums of sizes cannot overflow.
const MaxBytes int64 = 1 << 50

// FormatBytes renders a size for people: "17 B", "1.5 MB", "5 GB". Units
// are powers of 1024, matching ParseBytes, so a formatted limit can be
// typed back in.
func FormatBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return strconv.FormatInt(n, 10) + " B"
	}
	value, suffix := float64(n), ""
	for _, s := range []string{"KB", "MB", "GB", "TB"} {
		value /= unit
		suffix = s
		if value < unit {
			break
		}
	}
	if value >= 100 {
		return fmt.Sprintf("%.0f %s", value, suffix)
	}
	return strings.TrimSuffix(fmt.Sprintf("%.1f", value), ".0") + " " + suffix
}

// InputBytes renders a size for a form field so that ParseBytes reads back
// exactly n: the friendly form where that is exact ("1.5 GB"), plain bytes
// otherwise ("1471026298 B").
func InputBytes(n int64) string {
	friendly := FormatBytes(n)
	if back, err := ParseBytes(friendly); err == nil && back == n {
		return friendly
	}
	return strconv.FormatInt(n, 10) + " B"
}

// Types is a list of allowed file types, given by the ending of the file
// name without the dot ("zip", "tar.gz"), lower case, without duplicates.
// The empty list allows every type.
type Types []string

const (
	// TypeMaxLen is the longest single file ending.
	TypeMaxLen = 16
	// TypesMax is how many endings one list can hold.
	TypesMax = 100
)

// ParseTypes reads what an admin typed: endings separated by commas or
// spaces, with or without a leading "." or "*.", in any case.
func ParseTypes(input string) (Types, error) {
	var types Types
	seen := map[string]bool{}
	for _, word := range strings.FieldsFunc(input, func(r rune) bool { return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r' }) {
		ending := strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(word, "*"), "."))
		if !validType(ending) {
			return nil, fmt.Errorf("%q is not a file ending", word)
		}
		if !seen[ending] {
			seen[ending] = true
			types = append(types, ending)
		}
	}
	if len(types) > TypesMax {
		return nil, fmt.Errorf("more than %d file endings", TypesMax)
	}
	return types, nil
}

// validType accepts letters and digits, with single dots, dashes or
// underscores between them ("tar.gz", "7z", "mc-world").
func validType(ending string) bool {
	if ending == "" || len(ending) > TypeMaxLen {
		return false
	}
	separator := true // no separator at the start
	for _, r := range ending {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			separator = false
		case (r == '.' || r == '-' || r == '_') && !separator:
			separator = true
		default:
			return false
		}
	}
	return !separator
}

// String joins the list the way it is shown and stored: "zip, png".
// ParseTypes reads the result back.
func (t Types) String() string { return strings.Join(t, ", ") }

// Allows reports whether a file of this name may be uploaded. A name
// without an ending only passes when every type is allowed.
func (t Types) Allows(filename string) bool {
	if len(t) == 0 {
		return true
	}
	name := strings.ToLower(filename)
	for _, ending := range t {
		// The name must be more than the ending itself: ".zip" has no stem.
		if len(name) > len(ending)+1 && strings.HasSuffix(name, "."+ending) {
			return true
		}
	}
	return false
}
