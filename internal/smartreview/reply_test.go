package smartreview

import (
	"strings"
	"testing"
)

const goodReply = `{"verdict":"replace_soon","confidence":"high","summary":"Pending sectors grew.",
"reasons":[{"signal":"Current_Pending_Sector","evidence":"8, was 0","weight":"major"}],
"array_risk":"reduced","actions":["Order a spare"]}`

func TestParseFenced(t *testing.T) {
	for _, in := range []string{goodReply, "```json\n" + goodReply + "\n```", "```\n" + goodReply + "\n```\n", "Here:\n```json\n" + goodReply + "\n```"} {
		v, err := ParseReply(in)
		if err != nil {
			t.Fatalf("%q: %v", in[:12], err)
		}
		if v.Verdict != "replace_soon" || v.Confidence != "high" || v.ArrayRisk != "reduced" ||
			len(v.Reasons) != 1 || v.Reasons[0].Signal != "Current_Pending_Sector" || v.Reasons[0].Weight != "major" ||
			len(v.Actions) != 1 {
			t.Fatalf("parsed wrong: %+v", v)
		}
	}
}

func TestParseRejectsUnknownVerdict(t *testing.T) {
	cases := map[string]string{
		"verdict":    strings.Replace(goodReply, "replace_soon", "doomed", 1),
		"confidence": strings.Replace(goodReply, `"high"`, `"certain"`, 1),
		"array_risk": strings.Replace(goodReply, `"reduced"`, `"maybe"`, 1),
		"weight":     strings.Replace(goodReply, `"major"`, `"huge"`, 1),
		"two":        goodReply + goodReply,
		"none":       "no json here",
		"summary":    strings.Replace(goodReply, "Pending sectors grew.", "", 1),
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
