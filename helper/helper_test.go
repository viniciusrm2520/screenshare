package helper

import "testing"

func TestOriginAllowed(t *testing.T) {
	allowed := map[string]bool{"https://share.example.com": true}
	cases := map[string]bool{
		"http://localhost:8090":      true,
		"http://127.0.0.1:8090":      true,
		"https://share.example.com":  true,
		"https://SHARE.example.com/": true,
		"https://evil.example.com":   false,
		"null":                       false,
		"":                           false,
	}
	for o, want := range cases {
		if got := originAllowed(o, allowed); got != want {
			t.Errorf("originAllowed(%q) = %v, want %v", o, got, want)
		}
	}
}

func TestCleanText(t *testing.T) {
	if got := cleanText("  Ana\x00\nBia  ", 32); got != "AnaBia" {
		t.Errorf("got %q", got)
	}
	if got := cleanText("ééééé", 3); got != "ééé" {
		t.Errorf("got %q", got)
	}
}
