package authguard

import "testing"

func TestLoginLimiterIPv6AndLockout(t *testing.T) {
	lim := NewLoginLimiter()

	// IPv6 addresses sharing the same /64 prefix must share a single bucket.
	ipA := "2001:db8:1234:5678::1"
	ipB := "2001:db8:1234:5678::9999"
	acct := AccountKey("Alice")

	for i := 0; i < 4; i++ {
		lim.RecordFailKeys(ipA, acct)
		if ok, _ := lim.AllowKeys(ipB, acct); !ok {
			t.Fatalf("unexpected lockout after %d failures", i+1)
		}
	}
	lim.RecordFailKeys(ipB, acct)
	if ok, wait := lim.AllowKeys(ipA, acct); ok || wait <= 0 {
		t.Fatalf("expected lockout across shared /64 prefix, ok=%v wait=%v", ok, wait)
	}

	lim.ResetKeys(ipA, acct)
	if ok, _ := lim.AllowKeys(ipB, acct); !ok {
		t.Fatalf("expected ResetKeys to clear bucket")
	}
}
