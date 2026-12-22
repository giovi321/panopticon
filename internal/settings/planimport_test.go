package settings

// PlanImport and After are the interactive form of the import plan, kept
// for the tests of the planning engine the startup import uses.

// PlanImport reads a YAML document in the settings shape and says what
// importing it would do on top of e. It changes nothing. The whole document is
// refused, with an error that names the key, when it holds a secret value (a
// registry secret key, or a field that holds a secret itself), a list, a key
// the registry does not know, or a value that fails its checks or the
// loader's checks together with the rest. Only one YAML document is read; a
// second one is refused, empty or not, so nothing in it is dropped unseen. An
// error about a secret names the key and never repeats the value, and secret
// values are refused before any other check; errors about other settings can
// quote the offending value.
func PlanImport(e Effective, data []byte) (ImportPlan, error) {
	return planImport(e, data, false)
}

// After returns the settings as they are once Rows are saved by actor, and
// false when the plan has no rows to save.
func (p ImportPlan) After(actor string) (Effective, bool) {
	if p.next == nil {
		return Effective{}, false
	}
	keys := make([]string, 0, len(p.Rows))
	for _, r := range p.Rows {
		keys = append(keys, r.Key)
	}
	next := p.next.WithActor(actor, keys...)
	for _, l := range p.Lists {
		next = next.WithListActor(l.List, actor)
	}
	return next, true
}
