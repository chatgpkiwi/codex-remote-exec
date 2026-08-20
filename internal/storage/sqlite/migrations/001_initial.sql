CREATE TABLE projects (
 id TEXT PRIMARY KEY, name TEXT NOT NULL, slug TEXT NOT NULL UNIQUE, repo_path TEXT NOT NULL UNIQUE,
 repo_url TEXT, default_agent TEXT, default_reasoning_effort TEXT,
 created_at TEXT NOT NULL, updated_at TEXT NOT NULL, archived_at TEXT,
 CHECK (default_reasoning_effort IS NULL OR default_reasoning_effort IN ('low','medium','high'))
);
CREATE TABLE chats (
 id TEXT PRIMARY KEY, project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
 title TEXT, agent_name TEXT NOT NULL, reasoning_effort TEXT NOT NULL CHECK (reasoning_effort IN ('low','medium','high')),
 backend_thread_id TEXT, status TEXT NOT NULL CHECK (status IN ('active','abandoned')),
 created_at TEXT NOT NULL, updated_at TEXT NOT NULL, reset_at TEXT
);
CREATE INDEX chats_project_updated ON chats(project_id, updated_at DESC);
CREATE TABLE invocations (
 id TEXT PRIMARY KEY, project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
 chat_id TEXT NOT NULL REFERENCES chats(id) ON DELETE CASCADE, agent_name TEXT NOT NULL,
 reasoning_effort TEXT NOT NULL CHECK (reasoning_effort IN ('low','medium','high')),
 request_text TEXT NOT NULL, response_summary TEXT, status TEXT NOT NULL CHECK (status IN ('running','succeeded','failed')),
 started_at TEXT NOT NULL, finished_at TEXT, error_text TEXT
);
CREATE INDEX invocations_chat_started ON invocations(chat_id, started_at DESC);
CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);
