CREATE TABLE runs_new (
    id TEXT PRIMARY KEY,
    occurrence_id INTEGER NOT NULL UNIQUE REFERENCES occurrences(id),
    state TEXT NOT NULL CHECK (state IN ('queued', 'running', 'waiting', 'interrupted', 'succeeded', 'skipped', 'failed', 'partial', 'cancelled', 'expired', 'uncertain')),
    claimed_by TEXT,
    claimed_at TEXT,
    completed_at TEXT,
    snapshot TEXT CHECK (snapshot IS NULL OR json_valid(snapshot)),
    gate_result TEXT,
    outcome TEXT,
    trace TEXT CHECK (trace IS NULL OR json_valid(trace)),
    resume_at TEXT,
    wait_entities TEXT CHECK (wait_entities IS NULL OR json_valid(wait_entities))
);
INSERT INTO runs_new (id, occurrence_id, state, claimed_by, claimed_at, completed_at, snapshot, gate_result, outcome, trace)
SELECT id, occurrence_id, state, claimed_by, claimed_at, completed_at, snapshot, gate_result, outcome, trace FROM runs;
DROP TABLE runs;
ALTER TABLE runs_new RENAME TO runs;
CREATE INDEX runs_state ON runs(state);
CREATE INDEX runs_waiting ON runs(resume_at) WHERE state = 'waiting';
CREATE TABLE run_progress (
    seq INTEGER PRIMARY KEY,
    run_id TEXT NOT NULL REFERENCES runs(id),
    step_key TEXT NOT NULL,
    entry TEXT NOT NULL CHECK (json_valid(entry)),
    recorded_at TEXT NOT NULL,
    UNIQUE (run_id, step_key)
);
