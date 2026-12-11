package topo

// DockerParent draws the one structural link of a container or stack node
// that the Docker source reports: a container member_of its stack, a stack
// or a container without a compose project runs_on its host. Docker links
// of the node that point elsewhere (the container moved to another project,
// or lost its project) are removed. Each drawn link is recorded by key
// ("docker:<from>:<type>=<to>"), so a link deleted on the map is not drawn
// again; the key is dropped when the node is forgotten. It reports whether
// the map changed.
func (m *Map) DockerParent(from, typ, to string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	changed := false
	have := false
	for id, l := range m.links {
		if l.From != from || l.Origin != OriginDocker || (l.Type != MemberOf && l.Type != RunsOn) {
			if l.From == from && l.To == to && l.Type == typ {
				have = true
			}
			continue
		}
		if l.Type == typ && l.To == to {
			have = true
			continue
		}
		if err := m.repo.DeleteLink(id); err != nil {
			return changed, err
		}
		delete(m.links, id)
		changed = true
	}
	if have {
		if changed {
			m.notifyLocked()
		}
		return changed, nil
	}
	if !m.hasNode(from) || !m.hasNode(to) {
		return changed, nil
	}
	key := "docker:" + from + ":" + typ + "=" + to
	done, err := m.repo.ImportKeys()
	if err != nil {
		return changed, err
	}
	if done[key] {
		if changed {
			m.notifyLocked()
		}
		return changed, nil
	}
	if _, err := m.insertLinkLocked(Link{From: from, To: to, Type: typ, FailurePasses: true,
		Note: "docker: container list of the host", Origin: OriginDocker}); err != nil {
		return changed, err
	}
	if err := m.repo.MarkImported([]string{key}, m.now()); err != nil {
		return true, err
	}
	return true, nil
}

// HasManualLink reports whether a link drawn or edited by hand names the
// node: such a node is kept when it would be forgotten.
func (m *Map) HasManualLink(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, l := range m.links {
		if (l.From == id || l.To == id) && l.Origin == OriginManual {
			return true
		}
	}
	return false
}

// HasBindings reports whether a node holds a binding: a bound node_bindings
// row or an active integration object, other than those of exceptInstance.
// A bound node counts as manually edited and is never forgotten
// automatically.
func (m *Map) HasBindings(node, exceptInstance string) (bool, error) {
	return m.repo.NodeHasBindings(node, exceptInstance)
}
