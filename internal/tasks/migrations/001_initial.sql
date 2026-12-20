CREATE TABLE tasks (
    id TEXT PRIMARY KEY,
    state TEXT NOT NULL CHECK (state IN ('draft', 'active', 'paused', 'blocked', 'draining', 'completed', 'cancelled')),
    state_reason TEXT NOT NULL DEFAULT '',
    current_revision INTEGER NOT NULL,
    created_at TEXT NOT NULL,
    owner_id TEXT NOT NULL,
    created_as_draft INTEGER NOT NULL CHECK (created_as_draft IN (0, 1)),
    activated_at TEXT,
    FOREIGN KEY (id, current_revision) REFERENCES task_revisions(task_id, revision) DEFERRABLE INITIALLY DEFERRED
);
CREATE TABLE task_revisions (
    task_id TEXT NOT NULL REFERENCES tasks(id),
    revision INTEGER NOT NULL,
    definition TEXT NOT NULL CHECK (json_valid(definition)),
    author_session TEXT NOT NULL,
    operation_key TEXT NOT NULL,
    PRIMARY KEY (task_id, revision),
    UNIQUE (author_session, operation_key)
);
CREATE TABLE occurrences (
    id INTEGER PRIMARY KEY,
    task_id TEXT NOT NULL,
    revision INTEGER NOT NULL,
    trigger_id TEXT NOT NULL,
    occurrence_key TEXT NOT NULL,
    due_at TEXT NOT NULL,
    expires_at TEXT,
    outcome TEXT NOT NULL CHECK (outcome IN ('planned', 'admitted', 'gate_false', 'gate_indeterminate', 'missed', 'after_stop')),
    snapshot TEXT CHECK (snapshot IS NULL OR json_valid(snapshot)),
    UNIQUE (task_id, trigger_id, occurrence_key),
    FOREIGN KEY (task_id, revision) REFERENCES task_revisions(task_id, revision)
);
CREATE INDEX occurrences_due ON occurrences(due_at, id) WHERE outcome = 'planned';
CREATE TABLE runs (
    id TEXT PRIMARY KEY,
    occurrence_id INTEGER NOT NULL UNIQUE REFERENCES occurrences(id),
    state TEXT NOT NULL CHECK (state IN ('queued', 'running', 'interrupted', 'succeeded', 'skipped', 'failed', 'partial', 'cancelled', 'expired', 'uncertain')),
    claimed_by TEXT,
    claimed_at TEXT,
    completed_at TEXT,
    snapshot TEXT CHECK (snapshot IS NULL OR json_valid(snapshot)),
    gate_result TEXT,
    outcome TEXT
);
CREATE INDEX runs_state ON runs(state);
CREATE TABLE step_attempts (
    run_id TEXT NOT NULL REFERENCES runs(id),
    step_id TEXT NOT NULL,
    attempt INTEGER NOT NULL,
    started_at TEXT NOT NULL,
    completed_at TEXT,
    request TEXT NOT NULL CHECK (json_valid(request)),
    result TEXT CHECK (result IS NULL OR json_valid(result)),
    observed_state TEXT CHECK (observed_state IS NULL OR json_valid(observed_state)),
    PRIMARY KEY (run_id, step_id, attempt)
);
