-- Agents are first-class users that authenticate only via API tokens.
-- Humans keep kind='human' (the default); agents never get a password login.
ALTER TABLE users
    ADD COLUMN kind TEXT NOT NULL DEFAULT 'human'
        CHECK (kind IN ('human', 'agent'));

CREATE INDEX idx_users_org_kind ON users (org_id, kind);
