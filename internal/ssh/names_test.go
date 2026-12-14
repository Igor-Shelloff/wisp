package ssh

import (
	"strings"
	"testing"
)

func TestSafeClientName(t *testing.T) {
	cases := map[string]string{
		"Anna":          "Anna",
		"Host":          "Host",
		"Анна":          "Anna",
		"Иван Петров":   "Ivan-Petrov",
		"Щукин":         "Shchukin",
		"Ёжик":          "Ezhik",
		"Юлия":          "Yuliya",
		"Иван_Иванов-2": "Ivan_Ivanov-2",
		"a; rm -rf /":   "a-rm-rf",
		"$(reboot)":     "reboot",
		"../../etc":     "etc",
	}
	for in, want := range cases {
		if got := SafeClientName(in); got != want {
			t.Errorf("SafeClientName(%q) = %q, ожидали %q", in, got, want)
		}
	}
}

func TestSafeClientNameAlwaysValid(t *testing.T) {
	inputs := []string{"", "   ", "😀😀", "日本語", "'; DROP TABLE", strings.Repeat("я", 100), strings.Repeat("a", 100), "a\nb"}
	for _, in := range inputs {
		got := SafeClientName(in)
		if !ValidClientName(got) {
			t.Errorf("SafeClientName(%q) = %q: недопустимое имя", in, got)
		}
		if got != SafeClientName(in) {
			t.Errorf("SafeClientName(%q) должна давать один и тот же результат", in)
		}
	}
	if SafeClientName("😀") == SafeClientName("🎉") {
		t.Error("разные имена без букв должны давать разные запасные имена")
	}
}

func TestValidClientName(t *testing.T) {
	for _, ok := range []string{"Anna", "a_b-c", "X1"} {
		if !ValidClientName(ok) {
			t.Errorf("%q должно быть допустимо", ok)
		}
	}
	for _, bad := range []string{"", "Анна", "a b", "a;b", "a/b", "a$b", strings.Repeat("a", 33), "a\nb"} {
		if ValidClientName(bad) {
			t.Errorf("%q не должно быть допустимо", bad)
		}
	}
}

func TestCleanDisplayName(t *testing.T) {
	cases := map[string]string{
		"  Анна  ":              "Анна",
		"Иван   Петров":         "Иван Петров",
		"A\x00B\x07C":           "ABC",
		strings.Repeat("я", 50): strings.Repeat("я", MaxDisplayNameRunes),
		"":                      "",
	}
	for in, want := range cases {
		if got := CleanDisplayName(in); got != want {
			t.Errorf("CleanDisplayName(%q) = %q, ожидали %q", in, got, want)
		}
	}
}
