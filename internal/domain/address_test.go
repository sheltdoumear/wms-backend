package domain

import "testing"

func TestNormalizeAddress(t *testing.T) {
	for input, expected := range map[string]string{
		"A-1-1":             "A-1-1",
		" а – 1 − 1 ":       "A-1-1",
		"в\u00a0‑\u202f2—3": "B-2-3",
		"c-1-1":             "C-1-1",
		"\t ":               "",
	} {
		if got := NormalizeAddress(input); got != expected {
			t.Errorf("NormalizeAddress(%q) = %q, want %q", input, got, expected)
		}
	}
}
