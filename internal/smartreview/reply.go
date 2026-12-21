package smartreview

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// Reason is one signal behind a verdict.
type Reason struct {
	Signal   string `json:"signal"`
	Evidence string `json:"evidence"`
	Weight   string `json:"weight"`
}

// Verdict is the parsed reply of a review.
type Verdict struct {
	// BaseVerdict is the drive's verdict on its own evidence, before any
	// one-step raise for its array; Verdict is the final one.
	BaseVerdict string   `json:"base_verdict"`
	Verdict     string   `json:"verdict"`
	Confidence  string   `json:"confidence"`
	Summary     string   `json:"summary"`
	Reasons     []Reason `json:"reasons"`
	ArrayRisk   string   `json:"array_risk"`
	Actions     []string `json:"actions"`
}

var (
	verdictValues    = []string{"healthy", "watch", "replace_soon", "replace_now"}
	confidenceValues = []string{"low", "medium", "high"}
	arrayRiskValues  = []string{"none", "reduced", "at_risk"}
	weightValues     = []string{"major", "minor"}
)

func oneOf(field, v string, allowed []string) error {
	for _, a := range allowed {
		if v == a {
			return nil
		}
	}
	return fmt.Errorf("%s %q is not one of %s", field, v, strings.Join(allowed, ", "))
}

// verdictRank orders the verdicts from healthy (0) to replace_now (3); -1
// for a value that is not a verdict.
func verdictRank(v string) int {
	for i, a := range verdictValues {
		if v == a {
			return i
		}
	}
	return -1
}

// checkBase holds the base verdict to the raise rule: the final verdict is
// the base or one step above it, and the base unless array_risk is at_risk.
func checkBase(v Verdict) error {
	if err := oneOf("base_verdict", v.BaseVerdict, verdictValues); err != nil {
		return err
	}
	base, final := verdictRank(v.BaseVerdict), verdictRank(v.Verdict)
	switch {
	case base > final:
		return fmt.Errorf("base_verdict %q is above verdict %q; the raise only moves a verdict up", v.BaseVerdict, v.Verdict)
	case final-base > 1:
		return fmt.Errorf("base_verdict %q is more than one step below verdict %q; the raise is one step", v.BaseVerdict, v.Verdict)
	case final != base && v.ArrayRisk != "at_risk":
		return fmt.Errorf("base_verdict %q differs from verdict %q though array_risk is %s; only at_risk raises", v.BaseVerdict, v.Verdict, v.ArrayRisk)
	}
	return nil
}

// stripFence returns the body of the first code fence in s, or s itself.
func stripFence(s string) string {
	s = strings.TrimSpace(s)
	i := strings.Index(s, "```")
	if i < 0 {
		return s
	}
	body := s[i+3:]
	// The rest of the opening line is the language tag.
	if nl := strings.IndexByte(body, '\n'); nl >= 0 {
		body = body[nl+1:]
	} else {
		return ""
	}
	if j := strings.Index(body, "```"); j >= 0 {
		body = body[:j]
	}
	return strings.TrimSpace(body)
}

// ParseReply reads the reply of a review: one JSON object, code fences
// stripped, every enumerated field one of its allowed values. The error
// says what is wrong, for the retry that appends it to the request.
func ParseReply(text string) (Verdict, error) {
	body := stripFence(text)
	if body == "" {
		return Verdict{}, fmt.Errorf("the reply holds no JSON object")
	}
	dec := json.NewDecoder(strings.NewReader(body))
	var v Verdict
	if err := dec.Decode(&v); err != nil {
		return Verdict{}, fmt.Errorf("the reply is not a JSON object: %v", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return Verdict{}, fmt.Errorf("the reply holds more than one JSON object or text after it")
	}
	if bytes.TrimSpace([]byte(body))[0] != '{' {
		return Verdict{}, fmt.Errorf("the reply is not a JSON object")
	}
	if strings.TrimSpace(v.Summary) == "" {
		return Verdict{}, fmt.Errorf("summary is empty")
	}
	if err := oneOf("verdict", v.Verdict, verdictValues); err != nil {
		return Verdict{}, err
	}
	if err := oneOf("confidence", v.Confidence, confidenceValues); err != nil {
		return Verdict{}, err
	}
	if err := oneOf("array_risk", v.ArrayRisk, arrayRiskValues); err != nil {
		return Verdict{}, err
	}
	if err := checkBase(v); err != nil {
		return Verdict{}, err
	}
	for i, r := range v.Reasons {
		if strings.TrimSpace(r.Signal) == "" {
			return Verdict{}, fmt.Errorf("reasons[%d] signal is empty", i)
		}
		if err := oneOf(fmt.Sprintf("reasons[%d] weight", i), r.Weight, weightValues); err != nil {
			return Verdict{}, err
		}
	}
	return v, nil
}
