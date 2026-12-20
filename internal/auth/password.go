package auth

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"
)

// Password policy.
const (
	// MinPasswordLength is the minimum number of characters.
	MinPasswordLength = 12
	// MaxPasswordBytes is bcrypt's hard input limit.
	MaxPasswordBytes = 72
	// bcryptCost is deliberately expensive enough to slow offline attacks.
	bcryptCost = 12
)

// Password policy errors.
var (
	ErrPasswordTooShort = fmt.Errorf("password must be at least %d characters", MinPasswordLength)
	ErrPasswordTooLong  = fmt.Errorf("password must be at most %d bytes", MaxPasswordBytes)
	ErrPasswordTooWeak  = errors.New("password must not be only whitespace")
)

// dummyHash is compared against when an account does not exist so that login
// timing does not reveal account existence. It is not a secret.
var dummyHash = mustHash("flowguard-dummy-password-not-a-secret")

func mustHash(password string) []byte {
	h, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	if err != nil {
		panic("auth: cannot generate dummy bcrypt hash: " + err.Error())
	}
	return h
}

// ValidatePassword enforces the password policy.
func ValidatePassword(password string) error {
	if strings.TrimSpace(password) == "" {
		return ErrPasswordTooWeak
	}
	if utf8.RuneCountInString(password) < MinPasswordLength {
		return ErrPasswordTooShort
	}
	if len(password) > MaxPasswordBytes {
		return ErrPasswordTooLong
	}
	return nil
}

// HashPassword returns a bcrypt hash at the configured cost.
func HashPassword(password string) (string, error) {
	if err := ValidatePassword(password); err != nil {
		return "", err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcryptCost)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return string(hash), nil
}

// VerifyPassword compares a password with a stored hash in constant time with
// respect to the hash contents.
func VerifyPassword(hash, password string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

// burnPasswordCheck performs a bcrypt comparison against the dummy hash so an
// unknown account costs the same as a wrong password.
func burnPasswordCheck(password string) {
	_ = bcrypt.CompareHashAndPassword(dummyHash, []byte(password))
}
