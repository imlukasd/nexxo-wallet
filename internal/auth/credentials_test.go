// nexxo-fp: 97e72913
package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestPasswordPolicyAndVerification(t *testing.T) {
	s := New(nil, false)
	ctx := t.Context()
	raw := " " + strings.Repeat("e\u0301", 13) + " "
	encoded, err := s.hashPassword(ctx, raw)
	if err != nil {
		t.Fatal("valid enrollment failed")
	}
	const prefix = "$argon2id$v=19$m=19456,t=2,p=1$"
	if !strings.HasPrefix(encoded, prefix) || len(encoded) != len(prefix)+22+1+43 {
		t.Fatal("unexpected PHC format")
	}
	composed := " " + strings.Repeat("\u00e9", 13) + " "
	for _, tc := range []struct {
		input string
		want  bool
	}{
		{composed, true}, {raw, true}, {strings.TrimSpace(composed), false}, {composed + "x", false},
	} {
		ok, err := s.verifyPassword(ctx, tc.input, encoded)
		if err != nil || ok != tc.want {
			t.Fatal("incorrect password verification result")
		}
	}
	if _, err := s.hashPassword(ctx, strings.Repeat("\u00e9", 128)); err != nil {
		t.Fatal("maximum rejected")
	}
	for _, bad := range []string{"", strings.Repeat("a", 14), strings.Repeat("a", 129), strings.Repeat("a", 15) + "\xff"} {
		if got, err := s.hashPassword(ctx, bad); !errors.Is(err, errInvalidPassword) || got != "" {
			t.Fatal("invalid password accepted")
		}
	}
}

func TestRejectInvalidPHCBeforeHashAdmission(t *testing.T) {
	s := New(nil, false)
	good, err := s.hashPassword(t.Context(), strings.Repeat("a", 15))
	if err != nil {
		t.Fatal(err)
	}
	// A full budget distinguishes malformed data from work admitted to the KDF.
	for len(s.slots) < cap(s.slots) {
		s.slots <- struct{}{}
	}
	for _, bad := range []string{
		"", good + "=", good[:len(good)-1], strings.Repeat("x", 1<<16),
		strings.Replace(good, "argon2id", "argon2i", 1),
		strings.Replace(good, "v=19", "v=16", 1),
		strings.Replace(good, "19456", "99999", 1),
		strings.Replace(good, "19456", "4294967295", 1),
		strings.Replace(good, "t=2", "t=9", 1),
		strings.Replace(good, "p=1", "p=0", 1),
		good[:len(good)-1] + "!", good[:len(good)-1] + "B",
		strings.Replace(good, "p=1$", "p=1$!", 1)[:len(good)],
	} {
		if ok, err := s.verifyPassword(t.Context(), "", bad); ok || !errors.Is(err, errInvalidPHC) {
			t.Fatal("malformed or unsupported PHC reached hashing")
		}
	}
}

func TestSharedHashBudget(t *testing.T) {
	s := New(nil, false)
	if cap(s.slots) == 0 || cap(s.slots) > 2 {
		t.Fatal("unexpected initial hash budget")
	}
	raw := strings.Repeat("a", 15)
	encoded, err := s.hashPassword(t.Context(), raw)
	if err != nil || len(s.slots) != 0 {
		t.Fatal("slot leaked")
	}
	for len(s.slots) < cap(s.slots) {
		s.slots <- struct{}{}
	}
	if _, err := s.hashPassword(t.Context(), raw); !errors.Is(err, errBusy) {
		t.Fatal("enrollment bypassed limit")
	}
	for _, phc := range []string{encoded, dummyPHC} {
		if _, err := s.verifyPassword(t.Context(), raw, phc); !errors.Is(err, errBusy) {
			t.Fatal("verification bypassed limit")
		}
	}
	<-s.slots
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if ok, err := s.verifyPassword(ctx, raw, encoded); ok || !errors.Is(err, context.Canceled) {
		t.Fatal("canceled verification succeeded")
	}
	if ok, err := s.verifyPassword(t.Context(), raw, encoded); !ok || err != nil {
		t.Fatal("slot unavailable after cancellation")
	}
}

func TestParallelPasswordWork(t *testing.T) {
	s := New(nil, false)
	start := make(chan struct{})
	done := make(chan error, 8)
	for range cap(done) {
		go func() {
			<-start
			_, err := s.hashPassword(t.Context(), strings.Repeat("a", 15))
			done <- err
		}()
	}
	close(start)
	success := 0
	for range cap(done) {
		if err := <-done; err == nil {
			success++
		} else if !errors.Is(err, errBusy) {
			t.Error("unexpected error")
		}
	}
	if success == 0 || len(s.slots) != 0 {
		t.Fatal("no progress or leaked hash slot")
	}
}
