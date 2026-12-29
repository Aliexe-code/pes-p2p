//go:build !windows

package controller

import (
	"strings"
	"testing"
)

func TestUnsupportedPlatformErrorsAreFriendly(t *testing.T) {
	if _, err := OpenLocal(-1); err == nil || !strings.Contains(err.Error(), "Fix:") ||
		!strings.Contains(err.Error(), "Windows") {
		t.Fatalf("OpenLocal error = %v", err)
	}
	if _, err := OpenVirtual(); err == nil || !strings.Contains(err.Error(), "Fix:") ||
		!strings.Contains(err.Error(), "ViGEmBus") {
		t.Fatalf("OpenVirtual error = %v", err)
	}
}
