ALTER TABLE runs ADD COLUMN trace TEXT CHECK (trace IS NULL OR json_valid(trace));
