package nut

import (
	"errors"
	"fmt"
	"testing"
)

func TestServerErrorText(t *testing.T) {
	if got := (&ServerError{Code: "ACCESS-DENIED"}).Error(); got != "upsd answered ERR ACCESS-DENIED" {
		t.Errorf("without text: %q", got)
	}
	if got := (&ServerError{Code: "UNKNOWN-UPS", Text: "no such ups"}).Error(); got != "upsd answered ERR UNKNOWN-UPS no such ups" {
		t.Errorf("with text: %q", got)
	}
	var se *ServerError
	wrapped := fmt.Errorf("poll: %w", &ServerError{Code: "X"})
	if !errors.As(wrapped, &se) || se.Code != "X" {
		t.Errorf("errors.As did not find the ServerError in %v", wrapped)
	}
}
