package ssh

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"unicode"
)

const (
	MaxDisplayNameRunes = 32

	MaxClientNameLen = 32
)

var clientNameRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,32}$`)

func ValidClientName(name string) bool { return clientNameRe.MatchString(name) }

var translit = map[rune]string{
	'а': "a", 'б': "b", 'в': "v", 'г': "g", 'д': "d", 'е': "e", 'ё': "e", 'ж': "zh", 'з': "z",
	'и': "i", 'й': "y", 'к': "k", 'л': "l", 'м': "m", 'н': "n", 'о': "o", 'п': "p", 'р': "r",
	'с': "s", 'т': "t", 'у': "u", 'ф': "f", 'х': "kh", 'ц': "ts", 'ч': "ch", 'ш': "sh",
	'щ': "shch", 'ъ': "", 'ы': "y", 'ь': "", 'э': "e", 'ю': "yu", 'я': "ya",
}

func isSlugChar(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_'
}

func CleanDisplayName(name string) string {
	var b strings.Builder
	for _, r := range name {
		if unicode.IsControl(r) {
			continue
		}
		b.WriteRune(r)
	}
	s := strings.Join(strings.Fields(b.String()), " ")
	if r := []rune(s); len(r) > MaxDisplayNameRunes {
		s = strings.TrimSpace(string(r[:MaxDisplayNameRunes]))
	}
	return s
}

func SafeClientName(display string) string {
	var tr strings.Builder
	for _, r := range display {
		if rep, ok := translit[unicode.ToLower(r)]; ok {
			if unicode.IsUpper(r) && rep != "" {
				rep = strings.ToUpper(rep[:1]) + rep[1:]
			}
			tr.WriteString(rep)
			continue
		}
		tr.WriteRune(r)
	}

	var out []rune
	prevDash := false
	for _, r := range tr.String() {
		if isSlugChar(r) {
			out = append(out, r)
			prevDash = false
			continue
		}
		if !prevDash {
			out = append(out, '-')
			prevDash = true
		}
	}
	s := strings.Trim(string(out), "-_")
	if len(s) > MaxClientNameLen {
		s = strings.Trim(s[:MaxClientNameLen], "-_")
	}
	if s == "" {
		sum := sha256.Sum256([]byte(display))
		s = "user-" + hex.EncodeToString(sum[:3])
	}
	return s
}
