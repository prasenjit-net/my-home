ALTER TABLE task_revisions ADD COLUMN created_at TEXT;
ALTER TABLE task_revisions ADD COLUMN author_owner TEXT;
ALTER TABLE task_revisions ADD COLUMN note TEXT NOT NULL DEFAULT '';
UPDATE task_revisions SET
    created_at = (SELECT created_at FROM tasks WHERE tasks.id = task_revisions.task_id),
    author_owner = (SELECT owner_id FROM tasks WHERE tasks.id = task_revisions.task_id)
WHERE created_at IS NULL;
ALTER TABLE tasks ADD COLUMN copied_from TEXT REFERENCES tasks(id);
