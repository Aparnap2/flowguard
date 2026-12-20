package auth

import (
	"errors"
	"strings"
	"testing"
)

func TestValidatePassword(t *testing.T) {
	cases := []struct {
		name     string
		password string
		want     error
	}{
		{"valid", "correct-horse-battery", nil},
		{"too short", "short-pass", ErrPasswordTooShort},
		{"blank", "            ", ErrPasswordTooWeak},
		{"too long", strings.Repeat("a", 73), ErrPasswordTooLong},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidatePassword(tc.password)
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestHashAndVerifyPassword(t *testing.T) {
	const password = "correct-horse-battery"
	hash, err := HashPassword(password)
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if hash == password {
		t.Fatal("password stored in plain text")
	}
	if !VerifyPassword(hash, password) {
		t.Fatal("correct password did not verify")
	}
	if VerifyPassword(hash, "wrong-password-123") {
		t.Fatal("wrong password verified")
	}
	if _, err := HashPassword("short"); !errors.Is(err, ErrPasswordTooShort) {
		t.Fatalf("weak password accepted or wrong error: %v", err)
	}
}
