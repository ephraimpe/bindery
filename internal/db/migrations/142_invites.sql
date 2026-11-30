-- +migrate Up

-- Invite links (kindle fork, K4). An admin makes a code; whoever opens
-- /join?code=... before it expires may create one requester account with it.
-- A code is single use: used_by is set in the same transaction that creates
-- the account, and a code with used_by set is never accepted again.
CREATE TABLE invites (
    code       TEXT     PRIMARY KEY,
    note       TEXT     NOT NULL DEFAULT '',
    created_by INTEGER  REFERENCES users(id) ON DELETE SET NULL,
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
    expires_at DATETIME NOT NULL,
    used_by    INTEGER  REFERENCES users(id) ON DELETE SET NULL,
    used_at    DATETIME
);

-- +migrate Down

DROP TABLE IF EXISTS invites;
