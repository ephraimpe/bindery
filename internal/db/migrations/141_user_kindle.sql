-- +migrate Up

-- Send to Kindle (kindle fork, K1/K2). Each account may hold the address of
-- its Kindle's Send to Kindle inbox, and every attempt to email a book there
-- is recorded so the account and the admin can see whether it went.
--
-- kindle_email is NULL for an account that has not given one; nothing is sent
-- to such an account.
ALTER TABLE users ADD COLUMN kindle_email TEXT;

-- One row per attempt. status is 'sent' or 'failed'; error holds the reason
-- for a failure. The book reference is kept loose (SET NULL) so deleting a
-- book does not erase the record that it was sent; deleting the account
-- removes its history.
CREATE TABLE kindle_deliveries (
    id         INTEGER  PRIMARY KEY AUTOINCREMENT,
    user_id    INTEGER  NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    book_id    INTEGER  REFERENCES books(id) ON DELETE SET NULL,
    book_title TEXT     NOT NULL DEFAULT '',
    recipient  TEXT     NOT NULL DEFAULT '',
    path       TEXT     NOT NULL DEFAULT '',
    source     TEXT     NOT NULL DEFAULT '' CHECK (source IN ('', 'import', 'manual', 'test')),
    status     TEXT     NOT NULL CHECK (status IN ('sent', 'failed')),
    error      TEXT     NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
);

CREATE INDEX idx_kindle_deliveries_user ON kindle_deliveries(user_id, created_at);
CREATE INDEX idx_kindle_deliveries_book ON kindle_deliveries(book_id, user_id);

-- +migrate Down

DROP TABLE IF EXISTS kindle_deliveries;
ALTER TABLE users DROP COLUMN kindle_email;
