package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRunnerTestFlags(t *testing.T) {
	var w bytes.Buffer
	if err := runnerTest([]string{"-host", "h", "-user", "u"}, &w); err == nil || !strings.Contains(err.Error(), "needs -host") {
		t.Errorf("missing key: %v", err)
	}
	err := runnerTest([]string{"-host", "h", "-user", "u", "-key", "k", "-deadline", "10m", "-timeout", "12m"}, &w)
	if err == nil || !strings.Contains(err.Error(), "twice") {
		t.Errorf("timeout under twice the deadline: %v", err)
	}
}
