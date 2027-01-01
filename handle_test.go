package main

import (
	"strings"
	"testing"
)

func TestHandles(t *testing.T) {
	k := func(end string) string { return strings.Repeat("0", 64-len(end)) + end }
	h := handlesOf(map[string]string{
		"cascade": k("2345"), "sam": k("2345"), // the same end, but not the same name
		"Chris": k("a12345"), "chris": k("b92345"), "CHRIS": k("7777"),
	})
	for name, want := range map[string]string{
		"cascade": "@cascade..2345", "sam": "@sam..2345",
		"Chris": "@Chris..12345", "chris": "@chris..92345", "CHRIS": "@CHRIS..7777",
	} {
		if h[name].Short != want {
			t.Errorf("%s: %s, want %s", name, h[name].Short, want)
		}
	}
	if h["cascade"].Full != "@cascade.."+k("2345") {
		t.Errorf("full: %s", h["cascade"].Full)
	}
	if len(handlesOf(map[string]string{"x": "", "": k("1")})) != 0 {
		t.Error("made a username without a name or a key")
	}
}

func TestSearchingMentions(t *testing.T) {
	key := strings.Repeat("0a", 32)
	r := recFrom("1", "b", "u", "2027-01-01T00:00:00Z", "hi @Mary Jane.."+key+" welcome", nil)
	if !r.matches(parseQuery(`"mary jane welcome"`), nil) || r.matches(parseQuery(key), nil) {
		t.Errorf("searched as %q", r.X)
	}
}
