package auth

import "testing"

func TestIsValidPort(t *testing.T) {
	t.Parallel()

	tests := map[string]bool{
		"":      false,
		"0":     false,
		"1":     true,
		"65535": true,
		"65536": false,
		"-1":    false,
		"+8080": false, // not a valid URL port, so redirecting to it would panic
		"80a":   false,
	}

	for port, want := range tests {
		if got := isValidPort(port); got != want {
			t.Errorf("isValidPort(%q) = %t, want %t", port, got, want)
		}
	}
}
