package store

const (
	ApplicationID = 0x50494831 // PIH1
	SchemaVersion = 1
)

// Tables returns the business tables of the current schema.
func Tables() []string {
	return []string{"meta", "owner", "accounts", "threads", "bindings", "sessions", "inbound",
		"inputs", "runs", "outbox", "outbox_parts", "outbox_files", "mirror_cursors",
		"questions", "question_options", "notifications", "gates", "tasks", "dashboard_views",
		"unsupported_levels", "registry"}
}

// Each entry upgrades its zero-based user_version by one, in one transaction.
func migrations() [SchemaVersion]string {
	return [SchemaVersion]string{identitySchema + workSchema + outboxSchema + auxiliarySchema}
}

const identitySchema = `
CREATE TABLE meta (
 key TEXT PRIMARY KEY NOT NULL, value TEXT NOT NULL
) STRICT;
CREATE TABLE owner (
 id INTEGER PRIMARY KEY CHECK (id=1),
 generation INTEGER NOT NULL CHECK (generation>0),
 host TEXT NOT NULL, install_host TEXT NOT NULL, pid INTEGER NOT NULL, boot_id TEXT NOT NULL,
 heartbeat_at INTEGER
) STRICT;
CREATE TABLE accounts (
 id INTEGER PRIMARY KEY, channel TEXT NOT NULL CHECK (channel<>''), external_id TEXT NOT NULL CHECK (external_id<>''),
 display_name TEXT NOT NULL DEFAULT '', UNIQUE(channel, external_id)
) STRICT;
CREATE TABLE threads (
 id INTEGER PRIMARY KEY, label TEXT NOT NULL,
 kind TEXT NOT NULL CHECK (kind IN ('control','work')),
 state TEXT NOT NULL CHECK (state IN ('creating','active','parked','closed','hold')),
 model TEXT NOT NULL DEFAULT '', thinking_level TEXT NOT NULL DEFAULT '',
 goal_text TEXT, goal_status TEXT CHECK (goal_status IN ('active','paused','completed','cancelled')),
 goal_token_budget INTEGER CHECK (goal_token_budget>=0), goal_tokens_used INTEGER CHECK (goal_tokens_used>=0),
 created_at INTEGER NOT NULL
) STRICT;
CREATE INDEX threads_live ON threads(id) WHERE state IN ('creating','active','hold');
CREATE TABLE sessions (
 id INTEGER PRIMARY KEY, path TEXT NOT NULL CHECK (path<>''), header_id TEXT NOT NULL CHECK (header_id<>''),
 file_device TEXT NOT NULL DEFAULT '', file_id TEXT NOT NULL DEFAULT '',
 UNIQUE(path,header_id)
) STRICT;
CREATE TABLE bindings (
 id INTEGER PRIMARY KEY, account_id INTEGER NOT NULL REFERENCES accounts,
 thread_id INTEGER NOT NULL REFERENCES threads, session_id INTEGER REFERENCES sessions,
 chat_id TEXT NOT NULL CHECK (chat_id<>''), receive_cursor TEXT NOT NULL DEFAULT '',
 state TEXT NOT NULL CHECK (state IN ('active','closed'))
) STRICT;
CREATE UNIQUE INDEX bindings_chat ON bindings(account_id,chat_id) WHERE state='active';
CREATE INDEX bindings_session ON bindings(session_id,id) WHERE state='active' AND session_id IS NOT NULL;
`

const workSchema = `
CREATE TABLE inbound (
 id INTEGER PRIMARY KEY, binding_id INTEGER NOT NULL REFERENCES bindings,
 external_id TEXT NOT NULL CHECK (external_id<>''), message_at INTEGER NOT NULL,
 sender TEXT NOT NULL CHECK (sender IN ('owner','self','peer','other')),
 kind TEXT NOT NULL CHECK (kind IN ('prompt','command','system','echo')), body TEXT NOT NULL,
 state TEXT NOT NULL CHECK (state IN ('queued','held','done','ignored')), created_at INTEGER NOT NULL,
 UNIQUE(binding_id,external_id)
) STRICT;
CREATE INDEX inbound_open ON inbound(binding_id,id) WHERE state IN ('queued','held');
CREATE TABLE inputs (
 id INTEGER PRIMARY KEY, input_key TEXT NOT NULL UNIQUE CHECK (input_key<>''),
 session_id INTEGER NOT NULL REFERENCES sessions, inbound_id INTEGER REFERENCES inbound,
 retry_of INTEGER, entry_id TEXT CHECK (entry_id<>''),
 source TEXT NOT NULL CHECK (source IN ('teams','tui')),
 state TEXT NOT NULL CHECK (state IN ('requested','handed','delivered','handled','unknown','cancelled','failed')),
 created_at INTEGER NOT NULL, updated_at INTEGER NOT NULL, note TEXT NOT NULL DEFAULT '',
 CHECK ((state='delivered')=(entry_id IS NOT NULL)),
 CHECK (retry_of IS NULL OR retry_of<>id),
 UNIQUE(id,session_id),
 FOREIGN KEY(retry_of,session_id) REFERENCES inputs(id,session_id)
) STRICT;
CREATE UNIQUE INDEX inputs_entry ON inputs(session_id,entry_id) WHERE entry_id IS NOT NULL;
CREATE INDEX inputs_reconcile ON inputs(session_id,id) WHERE state IN ('requested','handed','unknown');
CREATE UNIQUE INDEX inputs_initial_inbound ON inputs(inbound_id)
 WHERE inbound_id IS NOT NULL AND retry_of IS NULL;
CREATE UNIQUE INDEX inputs_retry ON inputs(retry_of) WHERE retry_of IS NOT NULL;
CREATE UNIQUE INDEX inputs_inflight_inbound ON inputs(inbound_id)
 WHERE inbound_id IS NOT NULL AND state IN ('requested','handed');
CREATE TABLE runs (
 id INTEGER PRIMARY KEY, run_key TEXT NOT NULL UNIQUE CHECK (run_key<>''),
 session_id INTEGER NOT NULL REFERENCES sessions, input_id INTEGER,
 state TEXT NOT NULL CHECK (state IN ('starting','running','completed','failed','interrupted','cancelled')),
 model TEXT NOT NULL, thinking_level TEXT NOT NULL, final_entry_id TEXT NOT NULL DEFAULT '',
 next_attempt_at INTEGER NOT NULL DEFAULT 0 CHECK (next_attempt_at>=0), started_at INTEGER NOT NULL, updated_at INTEGER NOT NULL,
 note TEXT NOT NULL DEFAULT '',
 UNIQUE(id,session_id),
 FOREIGN KEY(input_id,session_id) REFERENCES inputs(id,session_id)
) STRICT;
CREATE INDEX runs_open ON runs(next_attempt_at,id) WHERE state IN ('starting','running');
CREATE TABLE mirror_cursors (
 binding_id INTEGER NOT NULL REFERENCES bindings, session_id INTEGER NOT NULL REFERENCES sessions,
 byte_offset INTEGER NOT NULL CHECK (byte_offset>=0), line INTEGER NOT NULL CHECK (line>=0),
 entry_id TEXT NOT NULL, file_size INTEGER NOT NULL CHECK (file_size>=byte_offset),
 mtime INTEGER NOT NULL, file_device TEXT NOT NULL, file_id TEXT NOT NULL,
 state TEXT NOT NULL CHECK (state IN ('tracking','baseline','ignored','missing')),
 PRIMARY KEY(binding_id,session_id)
) STRICT;
CREATE INDEX mirror_tracking ON mirror_cursors(binding_id,session_id) WHERE state IN ('tracking','baseline','missing');
`

const outboxSchema = `
CREATE TABLE outbox (
 id INTEGER PRIMARY KEY, binding_id INTEGER NOT NULL REFERENCES bindings,
 delivery_key TEXT NOT NULL UNIQUE CHECK (delivery_key<>''), seq INTEGER NOT NULL,
 kind TEXT NOT NULL CHECK (kind IN ('ack','progress','final','mirror','notice','title','control')),
 state TEXT NOT NULL CHECK (state IN ('queued','sending','sent','unknown','dropped')),
 created_at INTEGER NOT NULL, next_attempt_at INTEGER NOT NULL DEFAULT 0 CHECK (next_attempt_at>=0),
 sent_at INTEGER, ext_msg_id TEXT, note TEXT NOT NULL DEFAULT '',
 attempt INTEGER NOT NULL DEFAULT 0 CHECK (attempt>=0), attempt_token TEXT,
 progress_group TEXT NOT NULL DEFAULT '', hold_run INTEGER REFERENCES runs,
 batch_head INTEGER, batch_body TEXT, transport_hash BLOB,
 mention INTEGER NOT NULL CHECK (mention IN (0,1)), reply_to TEXT NOT NULL, append_to TEXT NOT NULL,
 CHECK (state NOT IN ('sending','unknown','sent') OR attempt_token IS NOT NULL),
 CHECK (hold_run IS NULL OR state IN ('queued','dropped')),
 CHECK (batch_body IS NULL OR (batch_head IS NOT NULL AND batch_head=id)),
 UNIQUE(binding_id,seq), UNIQUE(id,binding_id),
 FOREIGN KEY(batch_head,binding_id) REFERENCES outbox(id,binding_id),
 FOREIGN KEY(id) REFERENCES outbox_parts(outbox_id) DEFERRABLE INITIALLY DEFERRED
) STRICT;
CREATE INDEX outbox_active ON outbox(binding_id,seq) WHERE state IN ('queued','sending') AND hold_run IS NULL;
CREATE INDEX outbox_send_order ON outbox(binding_id,` + activeSendOrder + `,seq) WHERE ` + activeOutbox + `;
CREATE INDEX outbox_pending ON outbox(binding_id,seq) WHERE state IN ('queued','sending','unknown');
CREATE INDEX outbox_unknown ON outbox(id) WHERE state='unknown' AND (batch_head IS NULL OR batch_head=id);
CREATE UNIQUE INDEX outbox_one_send ON outbox(binding_id) WHERE state='sending' AND (batch_head IS NULL OR batch_head=id);
CREATE UNIQUE INDEX outbox_token ON outbox(binding_id,attempt_token) WHERE attempt_token IS NOT NULL AND (batch_head IS NULL OR batch_head=id);
CREATE INDEX outbox_pending_key ON outbox(delivery_key) WHERE state IN ('queued','sending');
CREATE INDEX outbox_unconfirmed_key ON outbox(delivery_key) WHERE state IN ('unknown','dropped');
CREATE INDEX outbox_ext ON outbox(binding_id,ext_msg_id) WHERE ext_msg_id IS NOT NULL;
CREATE INDEX outbox_held ON outbox(binding_id,hold_run,seq) WHERE state='queued' AND hold_run IS NOT NULL;
CREATE INDEX outbox_batch ON outbox(batch_head) WHERE batch_head IS NOT NULL;
CREATE INDEX outbox_transport_hash ON outbox(binding_id,transport_hash,created_at)
 WHERE state IN ('sending','sent','unknown') AND transport_hash IS NOT NULL AND (batch_head IS NULL OR batch_head=id);
CREATE TABLE outbox_parts (
 outbox_id INTEGER PRIMARY KEY, binding_id INTEGER NOT NULL,
 part INTEGER NOT NULL CHECK (part>0), parts INTEGER NOT NULL CHECK (parts>=part),
 body TEXT NOT NULL, body_hash BLOB,
 FOREIGN KEY(outbox_id,binding_id) REFERENCES outbox(id,binding_id)
) STRICT;
CREATE TABLE outbox_files (
 outbox_id INTEGER PRIMARY KEY REFERENCES outbox,
 local_path TEXT NOT NULL, size INTEGER NOT NULL CHECK (size>=0),
 upload_url TEXT NOT NULL, upload_expires_at INTEGER NOT NULL,
 uploaded_bytes INTEGER NOT NULL CHECK (uploaded_bytes>=0 AND uploaded_bytes<=size),
 ref TEXT NOT NULL, ref_kind TEXT NOT NULL, ref_name TEXT NOT NULL,
 ref_size INTEGER NOT NULL, ref_content_type TEXT NOT NULL,
 ref_attachment_id TEXT NOT NULL, ref_url TEXT NOT NULL
) STRICT;
`

const auxiliarySchema = `
CREATE TABLE questions (
 id INTEGER PRIMARY KEY, question_key TEXT NOT NULL UNIQUE CHECK (question_key<>''),
 session_id INTEGER NOT NULL REFERENCES sessions, run_id INTEGER,
 prompt TEXT NOT NULL, sensitive INTEGER NOT NULL CHECK (sensitive IN (0,1)),
 state TEXT NOT NULL CHECK (state IN ('pending','answered','skipped','expired','cancelled','disconnected')),
 answer TEXT, answered_by TEXT NOT NULL DEFAULT '' CHECK (answered_by IN ('','tui','teams')), next_attempt_at INTEGER NOT NULL CHECK (next_attempt_at>=0), created_at INTEGER NOT NULL,
 CHECK (sensitive=0 OR (answer IS NULL AND answered_by<>'teams')),
 CHECK ((state='answered')=(answered_by<>'')),
 CHECK (state='answered' OR answer IS NULL),
 FOREIGN KEY(run_id,session_id) REFERENCES runs(id,session_id)
) STRICT;
CREATE INDEX questions_pending ON questions(next_attempt_at,id) WHERE state='pending';
CREATE TABLE question_options (
 question_id INTEGER NOT NULL REFERENCES questions, position INTEGER NOT NULL CHECK (position>0),
 label TEXT NOT NULL, description TEXT NOT NULL, PRIMARY KEY(question_id,position)
) STRICT;
CREATE TABLE notifications (
 id INTEGER PRIMARY KEY, notification_key TEXT NOT NULL UNIQUE CHECK (notification_key<>''),
 binding_id INTEGER NOT NULL REFERENCES bindings,
 dependency_prefix TEXT NOT NULL, kind TEXT NOT NULL, body TEXT NOT NULL,
 state TEXT NOT NULL CHECK (state IN ('queued','sending','sent','unknown','dropped')),
 next_attempt_at INTEGER NOT NULL CHECK (next_attempt_at>=0), created_at INTEGER NOT NULL, note TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE INDEX notifications_due ON notifications(next_attempt_at,id) WHERE state='queued';
CREATE INDEX notifications_reconcile ON notifications(id) WHERE state IN ('sending','unknown');
CREATE TABLE gates (
 key TEXT PRIMARY KEY NOT NULL, until INTEGER NOT NULL, reason TEXT NOT NULL
) STRICT;
CREATE INDEX gates_active ON gates(until,key) WHERE until>0;
CREATE TABLE tasks (
 id INTEGER PRIMARY KEY, task_key TEXT NOT NULL UNIQUE CHECK (task_key<>''),
 kind TEXT NOT NULL, subject TEXT NOT NULL,
 state TEXT NOT NULL CHECK (state IN ('queued','running','done','failed','cancelled')),
 next_attempt_at INTEGER NOT NULL CHECK (next_attempt_at>=0), created_at INTEGER NOT NULL, note TEXT NOT NULL DEFAULT ''
) STRICT;
CREATE INDEX tasks_due ON tasks(next_attempt_at,id) WHERE state='queued';
CREATE INDEX tasks_recovery ON tasks(id) WHERE state='running';
CREATE TABLE dashboard_views (
 binding_id INTEGER NOT NULL REFERENCES bindings, view_key TEXT NOT NULL,
 external_id TEXT NOT NULL, digest BLOB, updated_at INTEGER NOT NULL,
 PRIMARY KEY(binding_id,view_key)
) STRICT;
CREATE TABLE unsupported_levels (
 model TEXT NOT NULL, package_version TEXT NOT NULL, level TEXT NOT NULL, observed_at INTEGER NOT NULL,
 PRIMARY KEY(model,package_version,level)
) STRICT;
CREATE TABLE registry (
 machine_id TEXT PRIMARY KEY NOT NULL, label TEXT NOT NULL, host TEXT NOT NULL,
 updated_at INTEGER NOT NULL
) STRICT;
`
