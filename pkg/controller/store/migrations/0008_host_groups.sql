-- upgradoor controller schema, step 8: host groups. A host belongs to the
-- group of the certificate it last presented, a rollout serves the hosts of
-- one group; '' is the default group. group_settings holds each named
-- group's own settings, one row per set field.

ALTER TABLE hosts ADD COLUMN grp TEXT NOT NULL DEFAULT '';

ALTER TABLE rollouts ADD COLUMN grp TEXT NOT NULL DEFAULT '';

CREATE TABLE group_settings (
    grp   TEXT NOT NULL,
    key   TEXT NOT NULL,
    value TEXT NOT NULL,                 -- JSON value
    PRIMARY KEY (grp, key)
) WITHOUT ROWID;
