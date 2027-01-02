package auth

import "testing"

func TestRefundGivesBackOneTokenUpToTheBurst(t *testing.T) {
	l := NewRateLimiter(0.001, 2)
	l.Allow("k")
	l.Allow("k")
	if ok, _ := l.Allow("k"); ok {
		t.Fatal("bucket should be empty")
	}
	l.Refund("k")
	if ok, _ := l.Allow("k"); !ok {
		t.Error("refund did not give the token back")
	}
	l.Refund("k")
	l.Refund("k")
	l.Refund("k")
	n := 0
	for ok, _ := l.Allow("k"); ok; ok, _ = l.Allow("k") {
		n++
	}
	if n != 2 {
		t.Errorf("refunds went past the burst: %d", n)
	}
	l.Refund("unknown")
}
