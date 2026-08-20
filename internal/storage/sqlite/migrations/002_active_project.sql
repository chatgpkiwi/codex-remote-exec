-- The active project is process-independent service state. A missing or
-- unavailable referenced project is treated as no active project by the app.
INSERT INTO settings(key, value) SELECT 'active_project_id', ''
WHERE NOT EXISTS (SELECT 1 FROM settings WHERE key = 'active_project_id');
