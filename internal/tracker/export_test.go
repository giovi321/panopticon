package tracker

// RewriteLinkRows runs the link row rewrite without the rest of Poll.
func (v *Vault) RewriteLinkRows() error { return v.rewriteLinkRows() }
