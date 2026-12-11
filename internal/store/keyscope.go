package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/giovi321/panopticon/internal/engine"
	"github.com/giovi321/panopticon/internal/state"
)

// goSteps are migration steps written in Go, run after the SQL file of the
// same version and in its transaction.
var goSteps = map[int]func(tx *sql.Tx) error{
	19: scopeIntegrationKeys,
	28: renameIssueCards,
}

// keyMove is one item moved to its instance's scoped key.
type keyMove struct {
	inst, node, oldKey, newKey string
}

func (m keyMove) oldID() string { return state.ItemID(m.node, m.oldKey) }
func (m keyMove) newID() string { return state.ItemID(m.node, m.newKey) }

// KeyScopeReport counts what scopeIntegrationKeys changed.
type KeyScopeReport struct {
	Scoped         []string // instances that now write scoped keys
	Items          int      // items moved
	Issues         int      // active issues moved with their item
	RulesRewritten int      // rules whose key now names the scoped keys
	RulesCopied    int      // copies of a rule made for one instance
	RulesLeft      int      // rules that matched a moved item and could not follow it
	Cards          int      // dashboard cards rewritten
	CardsLeft      int      // cards that named a moved item and could not follow it
}

// scopeIntegrationKeys is the Go step of migration 19 (DECISIONS
// 2026-12-08, item keys per integration instance). The oldest instance of
// each type keeps the plain "<prefix>/" keys; every later one gets
// scoped_keys and its items move from "<prefix>/<key>" to
// "<prefix>/<id>/<key>".
//
// An item belongs to the instance that last wrote it (items.source). A key
// two instances shared on one node goes, with its whole history, to the one
// that wrote it last; the other writes the plain key again and starts a new
// item. Items of deleted instances are left as they are. The references
// follow each moved item: history series, item map bindings, active
// issues (rule, key and fingerprint, with their folds and tracking), rule
// selectors and dashboard cards. A rule that matched only moved items of
// one instance is rewritten to the scoped key; one that also matches items
// that stayed is copied for each instance, named "<name> (<instance id>)".
// Resolved issues keep the key they were raised on.
//
// Running it again changes nothing: the flags come out the same and keys
// that already carry the instance id are not moved.
func scopeIntegrationKeys(tx *sql.Tx) error {
	rep, err := scopeKeys(tx)
	if err != nil {
		return err
	}
	if len(rep.Scoped) > 0 {
		slog.Info("integration item keys scoped per instance", "instances", rep.Scoped, "items", rep.Items,
			"issues", rep.Issues, "rulesRewritten", rep.RulesRewritten, "rulesCopied", rep.RulesCopied,
			"rulesLeft", rep.RulesLeft, "cards", rep.Cards, "cardsLeft", rep.CardsLeft)
	}
	return nil
}

func scopeKeys(tx *sql.Tx) (KeyScopeReport, error) {
	var rep KeyScopeReport
	scoped, err := assignScopes(tx)
	if err != nil {
		return rep, err
	}
	rep.Scoped = scoped
	if len(scoped) == 0 {
		return rep, nil
	}
	moves, err := planMoves(tx, scoped)
	if err != nil {
		return rep, err
	}
	for _, mv := range moves {
		if _, err := tx.Exec(`UPDATE items SET id = ?, key = ? WHERE id = ?`, mv.newID(), mv.newKey, mv.oldID()); err != nil {
			return rep, err
		}
		if _, err := tx.Exec(`UPDATE OR IGNORE history_series SET item = ? WHERE item = ?`, mv.newID(), mv.oldID()); err != nil {
			return rep, err
		}
		if _, err := tx.Exec(`UPDATE OR IGNORE node_bindings SET ref = ? WHERE ref = ?`, "item:"+mv.newID(), "item:"+mv.oldID()); err != nil {
			return rep, err
		}
	}
	rep.Items = len(moves)
	if len(moves) == 0 {
		return rep, nil
	}
	present := map[[2]string]bool{}
	keys := map[string]bool{}
	rows, err := tx.Query(`SELECT node, key FROM items`)
	if err != nil {
		return rep, err
	}
	for rows.Next() {
		var n, k string
		if err := rows.Scan(&n, &k); err != nil {
			rows.Close()
			return rep, err
		}
		present[[2]string{n, k}] = true
		keys[k] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return rep, err
	}
	target, sel, err := followRules(tx, moves, keys, &rep)
	if err != nil {
		return rep, err
	}
	if err := followIssues(tx, moves, target, sel, &rep); err != nil {
		return rep, err
	}
	if err := followCards(tx, moves, present, &rep); err != nil {
		return rep, err
	}
	return rep, nil
}

// assignScopes sets scoped_keys on every instance but the oldest of its
// type and returns the scoped ids.
func assignScopes(tx *sql.Tx) ([]string, error) {
	type inst struct {
		id, typ string
		at      time.Time
	}
	rows, err := tx.Query(`SELECT id, type, created_at FROM integrations`)
	if err != nil {
		return nil, err
	}
	var all []inst
	for rows.Next() {
		var i inst
		var at string
		if err := rows.Scan(&i.id, &i.typ, &at); err != nil {
			rows.Close()
			return nil, err
		}
		i.at = parseTS(at)
		all = append(all, i)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.Slice(all, func(a, b int) bool {
		if !all[a].at.Equal(all[b].at) {
			return all[a].at.Before(all[b].at)
		}
		return all[a].id < all[b].id
	})
	first := map[string]bool{}
	var scoped []string
	for _, i := range all {
		flag := 0
		if first[i.typ] {
			flag = 1
			scoped = append(scoped, i.id)
		}
		first[i.typ] = true
		if _, err := tx.Exec(`UPDATE integrations SET scoped_keys = ? WHERE id = ?`, flag, i.id); err != nil {
			return nil, err
		}
	}
	sort.Strings(scoped)
	return scoped, nil
}

// planMoves lists the items of the scoped instances that still have a
// plain key.
func planMoves(tx *sql.Tx, scoped []string) ([]keyMove, error) {
	var moves []keyMove
	for _, inst := range scoped {
		rows, err := tx.Query(`SELECT node, key FROM items WHERE source = ? ORDER BY id`, state.SourceIntegrationPrefix+inst)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var node, key string
			if err := rows.Scan(&node, &key); err != nil {
				rows.Close()
				return nil, err
			}
			seg, rest, ok := strings.Cut(key, "/")
			if !ok || strings.HasPrefix(rest, inst+"/") {
				continue
			}
			moves = append(moves, keyMove{inst: inst, node: node, oldKey: key, newKey: seg + "/" + inst + "/" + rest})
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	// A scoped key that exists already is never overwritten.
	out := moves[:0]
	for _, mv := range moves {
		var n int
		if err := tx.QueryRow(`SELECT count(*) FROM items WHERE id = ?`, mv.newID()).Scan(&n); err != nil {
			return nil, err
		}
		if n > 0 {
			slog.Warn("integration item not moved: its scoped key exists already", "item", mv.oldID(), "to", mv.newKey)
			continue
		}
		out = append(out, mv)
	}
	return out, nil
}

// scopedPattern turns a rule key pattern that starts with "<seg>/" into the
// same pattern under "<seg>/<inst>/"; ok is false when it does not start so.
func scopedPattern(pattern, seg, inst string) (string, bool) {
	rest, ok := strings.CutPrefix(pattern, seg+"/")
	if !ok {
		return "", false
	}
	return seg + "/" + inst + "/" + rest, true
}

type ruleInst struct {
	rule int64
	inst string
}

// followRules rewrites or copies the rules whose key pattern matched a
// moved item and does not match its new key. It returns, per rule and
// instance, the rule that now selects that instance's moved items, and the
// key pattern of every rule after the change.
func followRules(tx *sql.Tx, moves []keyMove, keys map[string]bool, rep *KeyScopeReport) (map[ruleInst]int64, map[int64]string, error) {
	type rule struct {
		id        int64
		name, key string
	}
	rows, err := tx.Query(`SELECT id, name, type, sel_key FROM rules ORDER BY id`)
	if err != nil {
		return nil, nil, err
	}
	var rules []rule
	sel := map[int64]string{}
	for rows.Next() {
		var r rule
		var typ string
		if err := rows.Scan(&r.id, &r.name, &typ, &r.key); err != nil {
			rows.Close()
			return nil, nil, err
		}
		sel[r.id] = r.key
		if typ != engine.TypeAvailability {
			rules = append(rules, r)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	cols, err := ruleColumns(tx)
	if err != nil {
		return nil, nil, err
	}
	target := map[ruleInst]int64{}
	for _, r := range rules {
		hits := map[string][]keyMove{}
		for _, mv := range moves {
			if engine.Glob(r.key, mv.oldKey) && !engine.Glob(r.key, mv.newKey) {
				hits[mv.inst] = append(hits[mv.inst], mv)
			}
		}
		if len(hits) == 0 {
			continue
		}
		insts := make([]string, 0, len(hits))
		for inst := range hits {
			insts = append(insts, inst)
		}
		sort.Strings(insts)
		type plan struct{ inst, pattern string }
		var plans []plan
		for _, inst := range insts {
			seg, _, _ := strings.Cut(hits[inst][0].oldKey, "/")
			p, ok := scopedPattern(r.key, seg, inst)
			for _, mv := range hits[inst] {
				ok = ok && engine.Glob(p, mv.newKey)
			}
			if !ok {
				rep.RulesLeft++
				slog.Warn("rule key cannot follow the scoped integration keys; edit it", "rule", r.id, "name", r.name, "key", r.key, "instance", inst)
				continue
			}
			plans = append(plans, plan{inst, p})
		}
		if len(plans) == 0 {
			continue
		}
		keep := false
		for k := range keys {
			if engine.Glob(r.key, k) {
				keep = true
				break
			}
		}
		if !keep {
			if _, err := tx.Exec(`UPDATE rules SET sel_key = ? WHERE id = ?`, plans[0].pattern, r.id); err != nil {
				return nil, nil, err
			}
			sel[r.id] = plans[0].pattern
			target[ruleInst{r.id, plans[0].inst}] = r.id
			rep.RulesRewritten++
			plans = plans[1:]
		}
		for _, p := range plans {
			res, err := tx.Exec(`INSERT INTO rules (`+cols+`) SELECT `+cols+` FROM rules WHERE id = ?`, r.id)
			if err != nil {
				return nil, nil, err
			}
			id, err := res.LastInsertId()
			if err != nil {
				return nil, nil, err
			}
			if _, err := tx.Exec(`UPDATE rules SET name = ?, sel_key = ? WHERE id = ?`, r.name+" ("+p.inst+")", p.pattern, id); err != nil {
				return nil, nil, err
			}
			sel[id] = p.pattern
			target[ruleInst{r.id, p.inst}] = id
			rep.RulesCopied++
		}
	}
	return target, sel, nil
}

// ruleColumns lists the columns of rules but id, for a copy.
func ruleColumns(tx *sql.Tx) (string, error) {
	rows, err := tx.Query(`SELECT name FROM pragma_table_info('rules') ORDER BY cid`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var cols []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return "", err
		}
		if c != "id" {
			cols = append(cols, c)
		}
	}
	return strings.Join(cols, ", "), rows.Err()
}

func fingerprintOf(rule int64, node, key string) string {
	return strconv.FormatInt(rule, 10) + "|" + node + "|" + key
}

// followIssues moves the active issues of moved items to the new key,
// and to the rule copy made for the instance, when a rule selects it.
func followIssues(tx *sql.Tx, moves []keyMove, target map[ruleInst]int64, sel map[int64]string, rep *KeyScopeReport) error {
	for _, mv := range moves {
		rows, err := tx.Query(`SELECT id, rule_id FROM problems WHERE node = ? AND item_key = ? AND state <> 'resolved'`, mv.node, mv.oldKey)
		if err != nil {
			return err
		}
		type prob struct{ id, rule int64 }
		var list []prob
		for rows.Next() {
			var p prob
			if err := rows.Scan(&p.id, &p.rule); err != nil {
				rows.Close()
				return err
			}
			list = append(list, p)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for _, p := range list {
			to, ok := target[ruleInst{p.rule, mv.inst}]
			if !ok {
				pat, known := sel[p.rule]
				if !known || !engine.Glob(pat, mv.newKey) {
					// No rule selects the new key: the engine resolves it.
					continue
				}
				to = p.rule
			}
			oldFP, newFP := fingerprintOf(p.rule, mv.node, mv.oldKey), fingerprintOf(to, mv.node, mv.newKey)
			if _, err := tx.Exec(`UPDATE problems SET rule_id = ?, item_key = ?, fingerprint = ? WHERE id = ?`, to, mv.newKey, newFP, p.id); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE folds SET rule_id = ?, item_key = ?, fingerprint = ? WHERE fingerprint = ? AND ended = ''`, to, mv.newKey, newFP, oldFP); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE tracked SET fingerprint = ? WHERE problem_id = ?`, newFP, p.id); err != nil {
				return err
			}
			rep.Issues++
		}
	}
	return nil
}

// followCards rewrites the item keys stored in dashboard cards: a card on
// one node ("node" with "key" or "gauges[].key") follows that node's moved
// item; a card over several nodes ("nodes" with "key") follows when every
// listed node that had the key moved it to the same new key and none still
// has the old one.
func followCards(tx *sql.Tx, moves []keyMove, present map[[2]string]bool, rep *KeyScopeReport) error {
	moved := map[[2]string]string{}
	for _, mv := range moves {
		moved[[2]string{mv.node, mv.oldKey}] = mv.newKey
	}
	rows, err := tx.Query(`SELECT id, layout FROM dashboards`)
	if err != nil {
		return err
	}
	type dash struct{ id, layout string }
	var list []dash
	for rows.Next() {
		var d dash
		if err := rows.Scan(&d.id, &d.layout); err != nil {
			rows.Close()
			return err
		}
		list = append(list, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, d := range list {
		var doc map[string]any
		if err := json.Unmarshal([]byte(d.layout), &doc); err != nil {
			slog.Warn("dashboard layout unreadable; its cards keep their item keys", "dashboard", d.id, "err", err)
			continue
		}
		cards, _ := doc["cards"].([]any)
		changed := false
		for _, c := range cards {
			card, _ := c.(map[string]any)
			set, _ := card["settings"].(map[string]any)
			if set == nil {
				continue
			}
			switch n, done := followCard(set, moved, present); {
			case n > 0:
				changed = true
				rep.Cards++
			case done:
				rep.CardsLeft++
				slog.Warn("dashboard card names a moved integration item over several nodes; edit it", "dashboard", d.id, "card", card["id"])
			}
		}
		if !changed {
			continue
		}
		out, err := json.Marshal(doc)
		if err != nil {
			return fmt.Errorf("dashboard %s: %w", d.id, err)
		}
		if _, err := tx.Exec(`UPDATE dashboards SET layout = ? WHERE id = ?`, string(out), d.id); err != nil {
			return err
		}
	}
	return nil
}

// followCard rewrites one card's settings and returns the keys it changed;
// left is set when the card names a moved item it cannot follow.
func followCard(set map[string]any, moved map[[2]string]string, present map[[2]string]bool) (n int, left bool) {
	if node, ok := set["node"].(string); ok && node != "" {
		if k, ok := set["key"].(string); ok {
			if nk, ok := moved[[2]string{node, k}]; ok {
				set["key"] = nk
				n++
			}
		}
		gauges, _ := set["gauges"].([]any)
		for _, g := range gauges {
			gm, _ := g.(map[string]any)
			k, _ := gm["key"].(string)
			if nk, ok := moved[[2]string{node, k}]; ok && k != "" {
				gm["key"] = nk
				n++
			}
		}
		return n, false
	}
	nodes, _ := set["nodes"].([]any)
	k, _ := set["key"].(string)
	if len(nodes) == 0 || k == "" {
		return 0, false
	}
	newKey, hit, stays := "", false, false
	for _, x := range nodes {
		node, _ := x.(string)
		nk, ok := moved[[2]string{node, k}]
		switch {
		case ok && (newKey == "" || newKey == nk):
			newKey, hit = nk, true
		case ok:
			stays = true // two instances on the listed nodes
		case present[[2]string{node, k}]:
			stays = true
		}
	}
	if !hit {
		return 0, false
	}
	if stays {
		return 0, true
	}
	set["key"] = newKey
	return 1, false
}
