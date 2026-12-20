CREATE TABLE occurrences_new (
    id INTEGER PRIMARY KEY,
    task_id TEXT NOT NULL,
    revision INTEGER NOT NULL,
    trigger_id TEXT NOT NULL,
    occurrence_key TEXT NOT NULL,
    due_at TEXT NOT NULL,
    expires_at TEXT,
    outcome TEXT NOT NULL CHECK (outcome IN ('planned', 'admitted', 'gate_false', 'gate_indeterminate', 'missed', 'after_stop', 'overlap', 'cooldown')),
    snapshot TEXT CHECK (snapshot IS NULL OR json_valid(snapshot)),
    decided_at TEXT,
    trigger_data TEXT CHECK (trigger_data IS NULL OR json_valid(trigger_data)),
    UNIQUE (task_id, trigger_id, occurrence_key),
    FOREIGN KEY (task_id, revision) REFERENCES task_revisions(task_id, revision)
);
INSERT INTO occurrences_new (id, task_id, revision, trigger_id, occurrence_key, due_at, expires_at, outcome, snapshot, decided_at)
SELECT id, task_id, revision, trigger_id, occurrence_key, due_at, expires_at, outcome, snapshot, decided_at FROM occurrences;
DROP TABLE occurrences;
ALTER TABLE occurrences_new RENAME TO occurrences;
CREATE INDEX occurrences_due ON occurrences(due_at, id) WHERE outcome = 'planned';
CREATE INDEX occurrences_task ON occurrences(task_id, due_at);
CREATE INDEX occurrences_trigger ON occurrences(task_id, trigger_id, outcome, due_at);
ALTER TABLE tasks ADD COLUMN cutoff_at TEXT;
