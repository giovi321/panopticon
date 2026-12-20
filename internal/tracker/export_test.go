package tracker

// RewriteLinkRows runs the link row rewrite without the rest of Poll.
func (v *Vault) RewriteLinkRows() error { return v.rewriteLinkRows() }

// DisplayText runs the node name replacement on thread text.
func (v *Vault) DisplayText(s string) string { return v.displayText(s) }
