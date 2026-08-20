-- Phase 3 represented inherited chat selection in memory. Phase 4 persists
-- that distinction, so NULL means inherit while a non-NULL value is an
-- explicit chat override. Rebuild dependent tables transactionally.
CREATE TABLE chats_new (
 id TEXT PRIMARY KEY, project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
 title TEXT, agent_name TEXT, reasoning_effort TEXT CHECK (reasoning_effort IS NULL OR reasoning_effort IN ('low','medium','high')),
 backend_thread_id TEXT, status TEXT NOT NULL CHECK (status IN ('active','abandoned')),
 created_at TEXT NOT NULL, updated_at TEXT NOT NULL, reset_at TEXT
);
INSERT INTO chats_new SELECT id,project_id,title,agent_name,reasoning_effort,backend_thread_id,status,created_at,updated_at,reset_at FROM chats;
CREATE TABLE invocations_new (
 id TEXT PRIMARY KEY, project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
 chat_id TEXT NOT NULL REFERENCES chats_new(id) ON DELETE CASCADE, agent_name TEXT NOT NULL,
 reasoning_effort TEXT NOT NULL CHECK (reasoning_effort IN ('low','medium','high')),
 request_text TEXT NOT NULL, response_summary TEXT, status TEXT NOT NULL CHECK (status IN ('running','succeeded','failed')),
 started_at TEXT NOT NULL, finished_at TEXT, error_text TEXT
);
INSERT INTO invocations_new SELECT id,project_id,chat_id,agent_name,reasoning_effort,request_text,response_summary,status,started_at,finished_at,error_text FROM invocations;
DROP TABLE invocations;
DROP TABLE chats;
ALTER TABLE chats_new RENAME TO chats;
ALTER TABLE invocations_new RENAME TO invocations;
CREATE INDEX chats_project_updated ON chats(project_id, updated_at DESC);
CREATE INDEX invocations_chat_started ON invocations(chat_id, started_at DESC);
