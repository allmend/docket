-- Optional agent-reported run metadata (tokens, model, wall time, diff stats).
-- Agents may omit any field; presence is enough for org rollups and ticket UI.
CREATE TABLE agent_runs (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    org_id            UUID NOT NULL REFERENCES orgs(id) ON DELETE CASCADE,
    ticket_id         UUID NOT NULL REFERENCES tickets(id) ON DELETE CASCADE,
    agent_user_id     UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    comment_id        UUID REFERENCES ticket_comments(id) ON DELETE SET NULL,
    -- Soft classification: '' (unspecified), 'code', or a short custom label.
    -- Diff fields alone also imply a code-related run in the UI.
    task_kind         TEXT NOT NULL DEFAULT '',
    model             TEXT NOT NULL DEFAULT '',
    prompt_tokens     INT,
    completion_tokens INT,
    total_tokens      INT,
    wall_ms           INT,
    diff_added        INT,
    diff_removed      INT,
    files_changed     INT,
    external_id       TEXT NOT NULL DEFAULT '',
    summary           TEXT NOT NULL DEFAULT '',
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT agent_runs_tokens_nonneg CHECK (
        (prompt_tokens IS NULL OR prompt_tokens >= 0)
        AND (completion_tokens IS NULL OR completion_tokens >= 0)
        AND (total_tokens IS NULL OR total_tokens >= 0)
        AND (wall_ms IS NULL OR wall_ms >= 0)
        AND (diff_added IS NULL OR diff_added >= 0)
        AND (diff_removed IS NULL OR diff_removed >= 0)
        AND (files_changed IS NULL OR files_changed >= 0)
    )
);

CREATE INDEX idx_agent_runs_org_agent_created
    ON agent_runs (org_id, agent_user_id, created_at DESC);
CREATE INDEX idx_agent_runs_org_model_created
    ON agent_runs (org_id, model, created_at DESC);
CREATE INDEX idx_agent_runs_ticket
    ON agent_runs (org_id, ticket_id, created_at ASC);
CREATE INDEX idx_agent_runs_comment
    ON agent_runs (org_id, comment_id)
    WHERE comment_id IS NOT NULL;
