package dashboard

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// The card documentation (docs.go) and the web registry describe the same
// card types. This test reads the registry's source and fails when a type,
// a size limit or a settings key is in one and not the other, so a new card
// type or setting cannot ship half described.

const webSrc = "../../web/src"

func readWeb(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(webSrc, rel))
	if err != nil {
		t.Fatalf("the web sources are needed for this check: %v", err)
	}
	return string(b)
}

var (
	typeRe = regexp.MustCompile(`(?m)^\s+type: "([a-z-]+)",`)
	sizeRe = regexp.MustCompile(`size: \{ initial: \{ w: (\d+), h: (\d+) \}, min: \{ w: (\d+), h: (\d+) \}, maxH: (\d+) \}`)
)

func TestDocsMatchTheWebRegistry(t *testing.T) {
	files, err := filepath.Glob(filepath.Join(webSrc, "dashboard/cards/*.tsx"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no card files under %s: %v", webSrc, err)
	}
	// The settings readers live in the card files and in lib/cards.ts.
	shared := readWeb(t, "lib/cards.ts")
	webTypes := map[string]bool{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		m := typeRe.FindStringSubmatch(src)
		if m == nil || !strings.Contains(src, "registerCard") && !strings.Contains(src, "CardType<") {
			continue // a helper file, not a card
		}
		typ := m[1]
		webTypes[typ] = true
		doc, ok := DocOf(typ)
		if !ok {
			t.Errorf("web card type %q has no description in docs.go", typ)
			continue
		}
		sz := sizeRe.FindStringSubmatch(src)
		if sz == nil {
			t.Errorf("%s: no size line found", f)
			continue
		}
		n := func(i int) int { v, _ := strconv.Atoi(sz[i]); return v }
		if doc.Initial.W != n(1) || doc.Initial.H != n(2) {
			t.Errorf("%s: initial size is %dx%d in the web registry, %dx%d in docs.go", typ, n(1), n(2), doc.Initial.W, doc.Initial.H)
		}
		spec := CardTypes[typ]
		if spec.MinW != n(3) || spec.MinH != n(4) || spec.MaxH != n(5) {
			t.Errorf("%s: limits are minW %d minH %d maxH %d in the web registry, %d %d %d in CardTypes", typ, n(3), n(4), n(5), spec.MinW, spec.MinH, spec.MaxH)
		}
		haystack := src + shared
		for _, s := range doc.Settings {
			if !readsKey(haystack, s.Key) {
				t.Errorf("%s: docs.go describes the setting %q, the web card never reads it", typ, s.Key)
			}
			for _, it := range s.Items {
				if !regexp.MustCompile(`\b` + it.Key + `\b`).MatchString(shared) {
					t.Errorf("%s: docs.go describes %s[].%s, lib/cards.ts never reads it", typ, s.Key, it.Key)
				}
			}
		}
		// The other way: a key the web card reads that docs.go lacks.
		for _, key := range rawKeys(haystack) {
			if key == "title" {
				continue
			}
			found := false
			for _, s := range doc.Settings {
				found = found || s.Key == key
			}
			if !found && typeReadsKey(typ, src, shared, key) {
				t.Errorf("%s: the web card reads the setting %q, docs.go does not describe it", typ, key)
			}
		}
	}
	for typ := range CardTypes {
		if !webTypes[typ] {
			t.Errorf("CardTypes has %q, the web registry has no such card", typ)
		}
	}
	if len(webTypes) != len(CardTypes) || len(Docs()) != len(CardTypes) {
		t.Errorf("web has %d card types, CardTypes %d, docs.go %d", len(webTypes), len(CardTypes), len(Docs()))
	}
	// Also the stat metrics and the registry's picker list.
	stat := readWeb(t, "dashboard/cards/stat.tsx")
	doc, _ := DocOf("stat")
	for _, s := range doc.Settings {
		if s.Key != "metric" {
			continue
		}
		for _, m := range s.Enum {
			if !strings.Contains(stat, `id: "`+m+`"`) {
				t.Errorf("stat metric %q is in docs.go and not in stat.tsx", m)
			}
		}
		ids := regexp.MustCompile(`\{ id: "([a-z.]+)", label`).FindAllStringSubmatch(stat, -1)
		if len(ids) != len(s.Enum) {
			t.Errorf("stat.tsx has %d metrics, docs.go %d", len(ids), len(s.Enum))
		}
	}
	index := readWeb(t, "dashboard/cards/index.ts")
	if got := strings.Count(index, "registerCard("); got != len(CardTypes) {
		t.Errorf("cards/index.ts registers %d cards, CardTypes has %d", got, len(CardTypes))
	}
}

// readsKey reports whether web source reads a settings key: raw.key, or the
// key in a settings type, or quoted.
func readsKey(src, key string) bool {
	re := regexp.MustCompile(`raw\.` + key + `\b|\b` + key + `\??:|"` + key + `"`)
	return re.MatchString(src)
}

var rawRe = regexp.MustCompile(`\braw\.([a-zA-Z]+)\b`)

func rawKeys(src string) []string {
	seen := map[string]bool{}
	var out []string
	for _, m := range rawRe.FindAllStringSubmatch(src, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	return out
}

// typeReadsKey tells whether raw.<key> belongs to this card: lib/cards.ts
// serves several types, so a key there counts for the type only when the
// card's own reader (readHosts, readGauge, ...) is the one named.
func typeReadsKey(typ, cardSrc, shared, key string) bool {
	if regexp.MustCompile(`raw\.` + key + `\b`).MatchString(cardSrc) {
		return true
	}
	reader := map[string]string{"hosts": "readHosts", "gauge": "readGauge", "timeseries": "readSeries", "minimap": "readMinimap"}[typ]
	if reader == "" || !strings.Contains(cardSrc, reader) {
		return false
	}
	i := strings.Index(shared, "export function "+reader)
	if i < 0 {
		return false
	}
	body := shared[i:]
	if j := strings.Index(body[1:], "\nexport "); j >= 0 {
		body = body[:j+1]
	}
	return regexp.MustCompile(`raw\.` + key + `\b`).MatchString(body)
}
