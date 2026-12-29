-- Epics turn into ordinary tickets on their board.
DROP INDEX idx_tickets_epics;
DROP INDEX idx_tickets_epic;
ALTER TABLE tickets
  DROP CONSTRAINT tickets_epic_is_container,
  DROP COLUMN epic_id,
  DROP COLUMN kind;
