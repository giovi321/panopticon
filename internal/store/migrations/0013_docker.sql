-- Docker containers and compose stacks (K0). A container or stack node that
-- left its host's complete list is gone since this time; it is forgotten
-- after the forget time unless it has manual edits. Empty when present.
-- The default container rules are seeded from Go (engine.DockerRules), once
-- per database under the meta key rules_seeded_docker, so a fresh database
-- still gets the base rules first and an existing one keeps its own rules.
ALTER TABLE nodes ADD COLUMN gone_since TEXT NOT NULL DEFAULT '';
