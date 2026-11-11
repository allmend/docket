-- A deactivated user keeps their row (tickets, comments and history still name
-- them) but cannot sign in, refresh a session or use an API token they created.
ALTER TABLE users ADD COLUMN deactivated_at TIMESTAMPTZ;
