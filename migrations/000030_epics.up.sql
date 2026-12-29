-- Epics: a ticket of kind 'epic' is a container. It keeps a ticket's number,
-- title, description, comments, links and history, and other tickets point at
-- it with epic_id ("part of"). An epic's lead is its assignee_id.
--
-- column_id stays set on an epic (the board's first column) although epics are
-- never on a board: the previous release reads it as NOT NULL.
ALTER TABLE tickets
  ADD COLUMN kind    TEXT NOT NULL DEFAULT 'ticket' CHECK (kind IN ('ticket', 'epic')),
  ADD COLUMN epic_id UUID REFERENCES tickets(id) ON DELETE SET NULL,
  -- An epic is not nested, not in a sprint and not estimated.
  ADD CONSTRAINT tickets_epic_is_container
    CHECK (kind = 'ticket' OR (epic_id IS NULL AND sprint_id IS NULL AND story_points IS NULL));

-- Led by epic_id, not org_id: the foreign key's ON DELETE looks rows up by it.
CREATE INDEX idx_tickets_epic  ON tickets (epic_id, org_id) WHERE epic_id IS NOT NULL;
CREATE INDEX idx_tickets_epics ON tickets (org_id, board_id) WHERE kind = 'epic';
