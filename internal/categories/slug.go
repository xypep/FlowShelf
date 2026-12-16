package categories

import (
	"strings"
	"unicode"
)

// SlugMaxLen limits one path segment.
const SlugMaxLen = 64

// transliterations covers the letters that commonly appear in category names
// and have an established ASCII spelling.
var transliterations = map[rune]string{
	'ä': "ae", 'ö': "oe", 'ü': "ue", 'ß': "ss",
	'à': "a", 'á': "a", 'â': "a", 'ã': "a", 'å': "a", 'æ': "ae",
	'ç': "c", 'è': "e", 'é': "e", 'ê': "e", 'ë': "e",
	'ì': "i", 'í': "i", 'î': "i", 'ï': "i", 'ñ': "n",
	'ò': "o", 'ó': "o", 'ô': "o", 'õ': "o", 'ø': "o", 'œ': "oe",
	'ù': "u", 'ú': "u", 'û': "u", 'ý': "y", 'ÿ': "y",
}

// Slugify turns a name into a URL segment: lower-case ASCII letters and
// digits, words joined by single dashes. It returns "" if nothing usable is
// left (e.g. for a name written entirely in another script).
func Slugify(name string) string {
	var b strings.Builder
	pendingDash := false
	for _, r := range strings.ToLower(name) {
		var part string
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			part = string(r)
		case transliterations[r] != "":
			part = transliterations[r]
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			continue // unknown letter: drop it without splitting the word
		default:
			pendingDash = b.Len() > 0
			continue
		}
		if pendingDash {
			b.WriteByte('-')
			pendingDash = false
		}
		b.WriteString(part)
	}
	slug := b.String()
	if len(slug) > SlugMaxLen {
		slug = strings.TrimRight(slug[:SlugMaxLen], "-")
	}
	return slug
}

// ValidSlug reports whether slug is already in canonical form.
func ValidSlug(slug string) bool {
	if slug == "" || len(slug) > SlugMaxLen || slug[0] == '-' || slug[len(slug)-1] == '-' {
		return false
	}
	for i := 0; i < len(slug); i++ {
		c := slug[i]
		isAlnum := (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9')
		if !isAlnum && c != '-' {
			return false
		}
		if c == '-' && slug[i-1] == '-' {
			return false
		}
	}
	return true
}
