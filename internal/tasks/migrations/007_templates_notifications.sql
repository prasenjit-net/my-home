CREATE TABLE task_templates (
    id TEXT NOT NULL,
    version INTEGER NOT NULL CHECK (version >= 1),
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    parameters TEXT NOT NULL,
    body TEXT NOT NULL,
    builtin INTEGER NOT NULL DEFAULT 0,
    author_owner TEXT NOT NULL DEFAULT '',
    author_session TEXT NOT NULL DEFAULT '',
    operation_key TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    PRIMARY KEY (id, version)
);
CREATE UNIQUE INDEX task_templates_operation ON task_templates(author_session, operation_key) WHERE operation_key <> '';
ALTER TABLE task_revisions ADD COLUMN template_id TEXT;
ALTER TABLE task_revisions ADD COLUMN template_version INTEGER;
ALTER TABLE task_revisions ADD COLUMN template_parameters TEXT;
CREATE TABLE notifications (
    id INTEGER PRIMARY KEY,
    task_id TEXT NOT NULL REFERENCES tasks(id),
    revision INTEGER NOT NULL,
    source TEXT NOT NULL UNIQUE,
    kind TEXT NOT NULL CHECK (kind IN ('failed', 'partial', 'uncertain', 'missed', 'blocked')),
    detail TEXT NOT NULL DEFAULT '',
    service TEXT NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('pending', 'sending', 'sent', 'failed', 'refused', 'suppressed')),
    error TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL,
    attempted_at TEXT,
    completed_at TEXT
);
CREATE INDEX notifications_pending ON notifications(state, id);
CREATE INDEX notifications_task ON notifications(task_id, created_at);
