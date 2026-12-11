-- Per-user preferences (decision 130): one JSON value per user and key, for
-- choices that follow a login across devices, such as the columns of a table.
CREATE TABLE user_prefs (
    username   TEXT NOT NULL,
    key        TEXT NOT NULL,
    value      TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    PRIMARY KEY (username, key)
);
