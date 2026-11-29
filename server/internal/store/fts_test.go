package store

import "testing"

func TestSanitizeFTSTerm(t *testing.T) {
	if got := sanitizeFTSTerm(`foo" OR 1=1 --`); got != "fooOR11--" {
		t.Fatalf("operators/quotes should be stripped, got %q", got)
	}
	if got := sanitizeFTSTerm("NVIDIA-Corp_2.0"); got != "NVIDIA-Corp_2.0" {
		t.Fatalf("should keep hyphen/underscore/dot, got %q", got)
	}
	if got := sanitizeFTSTerm("@@@"); got != "" {
		t.Fatalf("punctuation-only term should be empty, got %q", got)
	}
	if got := sanitizeFTSTerm("华为"); got != "华为" {
		t.Fatalf("CJK letters should be kept, got %q", got)
	}
}
