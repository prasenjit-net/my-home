-- Home Assistant users who opened my-home through Home Assistant's sidebar.
-- They sign in to Home Assistant, not here, so they have no password; the
-- table remembers their names, to say who created a task. id is Home
-- Assistant's user ID.
CREATE TABLE home_assistant_users (
    id            TEXT PRIMARY KEY,
    username      TEXT NOT NULL,
    display_name  TEXT NOT NULL,
    first_seen_at TEXT NOT NULL,
    last_seen_at  TEXT NOT NULL
);
