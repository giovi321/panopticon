package smartreview

import (
	"strings"
	"testing"
)

const goodReply = `{"base_verdict":"replace_soon","verdict":"replace_soon","confidence":"high","summary":"Pending sectors grew.",
"reasons":[{"signal":"Current_Pending_Sector","evidence":"8, was 0","weight":"major"}],
"array_risk":"reduced","actions":["Order a spare"]}`

func TestParseFenced(t *testing.T) {
	for _, in := range []string{goodReply, "```json\n" + goodReply + "\n```", "```\n" + goodReply + "\n```\n", "Here:\n```json\n" + goodReply + "\n```"} {
		v, err := ParseReply(in)
		if err != nil {
			t.Fatalf("%q: %v", in[:12], err)
		}
		if v.Verdict != "replace_soon" || v.BaseVerdict != "replace_soon" || v.Confidence != "high" || v.ArrayRisk != "reduced" ||
			len(v.Reasons) != 1 || v.Reasons[0].Signal != "Current_Pending_Sector" || v.Reasons[0].Weight != "major" ||
			len(v.Actions) != 1 {
			t.Fatalf("parsed wrong: %+v", v)
		}
	}
}

func TestParseRejectsUnknownVerdict(t *testing.T) {
	cases := map[string]string{
		"verdict":      strings.Replace(goodReply, `"verdict":"replace_soon"`, `"verdict":"doomed"`, 1),
		"base_verdict": strings.Replace(goodReply, `"base_verdict":"replace_soon",`, ``, 1),
		"confidence":   strings.Replace(goodReply, `"high"`, `"certain"`, 1),
		"array_risk":   strings.Replace(goodReply, `"reduced"`, `"maybe"`, 1),
		"weight":       strings.Replace(goodReply, `"major"`, `"huge"`, 1),
		"two":          goodReply + goodReply,
		"none":         "no json here",
		"summary":      strings.Replace(goodReply, "Pending sectors grew.", "", 1),
	}
	for name, in := range cases {
		_, err := ParseReply(in)
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		if name != "two" && name != "none" && !strings.Contains(err.Error(), name) {
			t.Errorf("%s: error does not name the field: %v", name, err)
		}
	}
}

// reply builds a reply with the given base verdict, verdict and array risk.
func reply(base, verdict, risk string) string {
	return `{"base_verdict":"` + base + `","verdict":"` + verdict + `","confidence":"high","summary":"s.",
"reasons":[],"array_risk":"` + risk + `","actions":[]}`
}

// The base verdict is the drive's own verdict before a partner raise: equal
// to the verdict, or one step below it when the array is a risk.
func TestParseBaseVerdict(t *testing.T) {
	ok := [][3]string{
		{"watch", "watch", "none"},
		{"watch", "replace_soon", "at_risk"},
		{"watch", "watch", "at_risk"},
		{"healthy", "watch", "at_risk"},
		{"watch", "watch", "reduced"},
		{"replace_now", "replace_now", "at_risk"},
	}
	for _, c := range ok {
		v, err := ParseReply(reply(c[0], c[1], c[2]))
		if err != nil {
			t.Errorf("%v rejected: %v", c, err)
			continue
		}
		if v.BaseVerdict != c[0] || v.Verdict != c[1] {
			t.Errorf("%v parsed as %+v", c, v)
		}
	}
	bad := [][3]string{
		{"healthy", "replace_soon", "at_risk"}, // two steps
		{"healthy", "replace_now", "at_risk"},  // three steps
		{"watch", "replace_soon", "none"},      // raised with no array risk
		{"replace_soon", "watch", "at_risk"},   // base above verdict
		{"doomed", "watch", "none"},            // not a verdict
	}
	for _, c := range bad {
		_, err := ParseReply(reply(c[0], c[1], c[2]))
		if err == nil {
			t.Errorf("%v accepted", c)
			continue
		}
		if !strings.Contains(err.Error(), "base_verdict") {
			t.Errorf("%v: error does not name base_verdict: %v", c, err)
		}
	}
}
