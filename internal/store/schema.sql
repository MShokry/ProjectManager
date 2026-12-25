PRAGMA user_version = 2;

CREATE TABLE projects(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  slug TEXT NOT NULL UNIQUE,              -- [a-z0-9-]{1,48}
  name TEXT NOT NULL,
  description TEXT NOT NULL DEFAULT '',
  root_dir TEXT NOT NULL UNIQUE,          -- absolute
  docs_dir TEXT NOT NULL,                 -- absolute
  status TEXT NOT NULL DEFAULT 'active',  -- active|on_hold|done
  archived INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL, updated_at TEXT NOT NULL);

CREATE TABLE documents(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  source TEXT NOT NULL,                   -- docs|notes
  rel_path TEXT NOT NULL,                 -- slash separated, relative to its source folder
  title TEXT NOT NULL, ext TEXT NOT NULL,
  size INTEGER NOT NULL, mtime_ns INTEGER NOT NULL, sha256 TEXT NOT NULL,
  status TEXT NOT NULL,                   -- pending|processing|ready|needs_ocr|failed|missing|excluded
  error TEXT NOT NULL DEFAULT '',
  warning TEXT NOT NULL DEFAULT '',
  pages INTEGER NOT NULL DEFAULT 0, ocr_pages INTEGER NOT NULL DEFAULT 0,
  meta TEXT NOT NULL DEFAULT '{}',        -- e.g. {"from":"","to":"","date":"","subject":""}
  main INTEGER NOT NULL DEFAULT 0,
  indexed_at TEXT NOT NULL DEFAULT '',
  UNIQUE(project_id, source, rel_path));

CREATE TABLE chunks(
  id INTEGER PRIMARY KEY AUTOINCREMENT,   -- never reused
  project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  document_id INTEGER NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
  ord INTEGER NOT NULL,
  locator TEXT NOT NULL,                  -- "p. 3" | "slide 2" | "sheet Budget, rows 1-40" | "part 4"
  heading TEXT NOT NULL DEFAULT '',
  body TEXT NOT NULL,
  UNIQUE(document_id, ord));
CREATE INDEX chunks_project ON chunks(project_id);

CREATE VIRTUAL TABLE chunks_fts USING fts5(
  title, heading, body,                   -- normalised text; rowid = chunks.id
  content='', contentless_delete=1,
  tokenize='porter unicode61 remove_diacritics 2');

CREATE TABLE records(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  kind TEXT NOT NULL, title TEXT NOT NULL,
  body TEXT NOT NULL DEFAULT '', status TEXT NOT NULL,
  owner TEXT NOT NULL DEFAULT '', due TEXT NOT NULL DEFAULT '',
  priority TEXT NOT NULL DEFAULT '',      -- ''|low|medium|high
  probability INTEGER NOT NULL DEFAULT 0, impact INTEGER NOT NULL DEFAULT 0,  -- 0 unset, 1..5
  extra TEXT NOT NULL DEFAULT '{}', sources TEXT NOT NULL DEFAULT '[]',       -- JSON []Source
  created_at TEXT NOT NULL, updated_at TEXT NOT NULL, closed_at TEXT NOT NULL DEFAULT '');
CREATE INDEX records_list ON records(project_id, kind, status, due);

CREATE TABLE proposals(
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  project_id INTEGER NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
  action TEXT NOT NULL,                   -- create|update
  record_id INTEGER NOT NULL DEFAULT 0,
  fields TEXT NOT NULL,                   -- JSON RecordPatch
  sources TEXT NOT NULL DEFAULT '[]',
  reason TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL DEFAULT 'pending', -- pending|accepted|rejected
  created_at TEXT NOT NULL, decided_at TEXT NOT NULL DEFAULT '');

CREATE TABLE sessions(                    -- one active row per scope
  id TEXT PRIMARY KEY,                    -- UUID given to claude
  history_id TEXT NOT NULL,               -- reset boundary for carried history
  scope INTEGER NOT NULL,                 -- project id, 0 = portfolio
  model TEXT NOT NULL, prompt_version INTEGER NOT NULL,
  turns INTEGER NOT NULL DEFAULT 0, context_tokens INTEGER NOT NULL DEFAULT 0,
  cost_total REAL NOT NULL DEFAULT 0,
  active INTEGER NOT NULL DEFAULT 1, created_at TEXT NOT NULL);
CREATE UNIQUE INDEX sessions_active ON sessions(scope) WHERE active = 1;

CREATE TABLE turns(
  id TEXT PRIMARY KEY, session_id TEXT NOT NULL REFERENCES sessions(id),
  scope INTEGER NOT NULL,
  question TEXT NOT NULL,
  answer TEXT NOT NULL DEFAULT '', raw_answer TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL,                   -- running|grounded|partial|not_found|refused|error|cancelled
  citations TEXT NOT NULL DEFAULT '[]',   -- JSON []Citation, snapshot
  removed INTEGER NOT NULL DEFAULT 0, error TEXT NOT NULL DEFAULT '',
  input_tokens INTEGER NOT NULL DEFAULT 0, cache_read_tokens INTEGER NOT NULL DEFAULT 0,
  output_tokens INTEGER NOT NULL DEFAULT 0, cost_usd REAL NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL, finished_at TEXT NOT NULL DEFAULT '');
CREATE INDEX turns_scope ON turns(scope, created_at);

CREATE TABLE retrievals(                  -- what the agent was really shown
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  session_id TEXT NOT NULL, turn_id TEXT NOT NULL,
  project_id INTEGER NOT NULL, ref TEXT NOT NULL,        -- "c:12" | "r:34"
  text TEXT NOT NULL, created_at TEXT NOT NULL);
CREATE INDEX retrievals_session ON retrievals(session_id, ref);

CREATE TABLE settings(key TEXT PRIMARY KEY, value TEXT NOT NULL);
