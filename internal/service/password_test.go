package service

import (
	"errors"
	"strings"
	"testing"
)

func TestValidatePassword(t *testing.T) {
	cases := []struct {
		pw string
		ok bool
	}{
		{"", false},
		{"short", false},
		{strings.Repeat("a", MinPasswordLen-1), false},
		{strings.Repeat("a", MinPasswordLen), true},
		{strings.Repeat("å", MinPasswordLen), true}, // 12 characters, 24 bytes
		{strings.Repeat("a", maxPasswordBytes), true},
		{strings.Repeat("a", maxPasswordBytes+1), false},
		{strings.Repeat("å", 37), false}, // 37 characters, 74 bytes
	}
	for _, c := range cases {
		err := ValidatePassword(c.pw)
		if (err == nil) != c.ok {
			t.Errorf("ValidatePassword(%d bytes): err=%v, want ok=%v", len(c.pw), err, c.ok)
		}
		if err != nil && !errors.Is(err, ErrInvalidInput) {
			t.Errorf("ValidatePassword(%d bytes): %v does not wrap ErrInvalidInput", len(c.pw), err)
		}
	}
}
