package hostname

import (
	"strings"
	"testing"
)

func TestConvert(t *testing.T) {
	c, err := NewConverter(map[int]Rule{
		10: {Regex: "ue-", Substitute: "x-"}, // only matches what rule 2 made
		2:  {Regex: "ü", Substitute: "ue"},
		3:  {Regex: `^(\w+) of (\w+)$`, Substitute: "$2-$1"},
	})
	if err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string]string{
		"Living Room_TV": "livingroomtv",
		"TÜ-1":           "tx-1",
		"Phone of Ann":   "ann-phone",
		"a,b.c":          "abc",
		"日本":             "",
	} {
		// The order of the rules must not depend on the iteration order of a map.
		for range 20 {
			if got := c.Convert(name); got != want {
				t.Fatalf("%q: got %q, want %q", name, got, want)
			}
		}
	}
}

func TestInvalidRule(t *testing.T) {
	if _, err := NewConverter(map[int]Rule{1: {Regex: "("}}); err == nil {
		t.Error("no error")
	}
}

func TestValid(t *testing.T) {
	label := strings.Repeat("a", 63)

	for _, name := range []string{"a", "1", "ab", "a-b.local", "a--b.c-d", label + ".b", strings.Repeat("a.", 126) + "a"} {
		if !Valid(name) {
			t.Errorf("%q is not valid", name)
		}
	}

	for _, name := range []string{
		"", ".local", "-a", "a-", "a.", "a..b", "A", "a b", "a,b", "a_b", "ab!", "a-.b", "a.-b", "a.-.b", label + "a", "b." + label + "a", strings.Repeat("a.", 126) + "ab",
	} {
		if Valid(name) {
			t.Errorf("%q is valid", name)
		}
	}
}

func TestValidSubstitute(t *testing.T) {
	for substitute, want := range map[string]bool{"ue": true, "-": true, "$1": true, "": false, ",": false, "_": false} {
		if got := ValidSubstitute(substitute); got != want {
			t.Errorf("%q: %t", substitute, got)
		}
	}
}

func TestNormalizeDomain(t *testing.T) {
	if got := NormalizeDomain(".Home.LAN."); got != "home.lan" {
		t.Errorf("got %q", got)
	}
}
