-- Issues, part A: the problems table becomes issues, and every column that
-- points at it is problem_id no more but issue_id. A Go step (issuecards.go)
-- rewrites the saved dashboard layouts in the same transaction.
--
-- Back up the database before this migration is deployed. A downgrade needs
-- that backup: older binaries look for the problems table and do not start
-- on a database that has been migrated.

ALTER TABLE problems RENAME TO issues;

ALTER TABLE events RENAME COLUMN problem_id TO issue_id;
ALTER TABLE folds RENAME COLUMN problem_id TO issue_id;
ALTER TABLE deliveries RENAME COLUMN problem_id TO issue_id;
ALTER TABLE tracked RENAME COLUMN problem_id TO issue_id;
ALTER TABLE vault_notes RENAME COLUMN problem_id TO issue_id;
ALTER TABLE notices RENAME COLUMN problem_id TO issue_id;

DROP INDEX problems_one_active;
DROP INDEX problems_node;
DROP INDEX events_problem;
DROP INDEX folds_problem;
DROP INDEX deliveries_problem;

CREATE UNIQUE INDEX issues_one_active ON issues (fingerprint) WHERE state <> 'resolved';
CREATE INDEX issues_node ON issues (node);
CREATE INDEX events_issue ON events (issue_id, id);
CREATE INDEX folds_issue ON folds (issue_id, id);
CREATE INDEX deliveries_issue ON deliveries (issue_id, id);
