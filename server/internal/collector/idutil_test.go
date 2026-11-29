package collector

import "testing"

func TestSnowflakeIDGreater(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"100", "99", true},
		{"99", "100", false},
		{"12345678901", "12345678900", true},
		{"12345678900", "12345678901", false},
		{" 200 ", "200", false},
		{"200", "200", false},
		{"", "1", false},
		{"1", "", true},
	}
	for _, tc := range cases {
		if got := snowflakeIDGreater(tc.a, tc.b); got != tc.want {
			t.Fatalf("snowflakeIDGreater(%q,%q)=%v want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestRedactSecret(t *testing.T) {
	got := redactSecret("token=abc123 failed", "abc123")
	if got != "token=*** failed" {
		t.Fatalf("unexpected redact: %q", got)
	}
	if redactSecret("no secret here", "") != "no secret here" {
		t.Fatalf("empty secret should leave message unchanged")
	}
}
