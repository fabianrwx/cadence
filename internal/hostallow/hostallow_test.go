package hostallow

import "testing"

func TestNormalizeAndContainsFailClosed(t *testing.T) {
	if _, err := Normalize("http://github.com"); err == nil {
		t.Fatal("expected insecure http host rejected by default")
	}
	if _, err := Normalize("https://*.github.com"); err == nil {
		t.Fatal("expected wildcard rejected by default")
	}
	h, err := Normalize("GitHub.com")
	if err != nil || h != "https://github.com" {
		t.Fatalf("unexpected normalize result: %q, %v", h, err)
	}
	if Contains(nil, "https://github.com") {
		t.Fatal("empty allowlist must deny all")
	}
	if !Contains([]string{"https://github.com"}, "https://github.com") {
		t.Fatal("expected exact match")
	}
	// Bare domain must never match wildcard entry.
	if Contains([]string{"https://*.example.com"}, "https://example.com") {
		t.Fatal("bare domain must not match wildcard")
	}
	if !Contains([]string{"https://*.example.com"}, "https://git.example.com") {
		t.Fatal("subdomain should match wildcard")
	}
}
