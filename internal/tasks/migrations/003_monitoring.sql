ALTER TABLE occurrences ADD COLUMN decided_at TEXT;
ALTER TABLE tasks ADD COLUMN state_changed_at TEXT;
UPDATE tasks SET state_changed_at = COALESCE(activated_at, created_at) WHERE state_changed_at IS NULL;
CREATE TABLE acknowledgements (
    scope TEXT PRIMARY KEY,
    acknowledged_at TEXT NOT NULL
);
CREATE INDEX occurrences_task ON occurrences(task_id, due_at);
CREATE INDEX task_revisions_session ON task_revisions(author_session);
