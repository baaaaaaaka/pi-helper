-- Schema from v0.0.1-rc.3; all data below are synthetic.
CREATE TABLE requests(
	id TEXT PRIMARY KEY CHECK(id<>''),op TEXT NOT NULL,selector TEXT NOT NULL,chat_id TEXT NOT NULL,
	history INTEGER NOT NULL,activate INTEGER NOT NULL,force INTEGER NOT NULL,file TEXT NOT NULL,message TEXT NOT NULL,
	host TEXT NOT NULL DEFAULT '',session_path TEXT NOT NULL DEFAULT '',session_id TEXT NOT NULL DEFAULT '',
	handoff_state TEXT NOT NULL DEFAULT 'pending' CHECK(handoff_state IN ('pending','started'))
);
CREATE INDEX request_host ON requests(host,id);
CREATE TABLE results(
	id TEXT PRIMARY KEY,error TEXT NOT NULL,completed_at INTEGER NOT NULL,lines_present INTEGER NOT NULL,
	handoff_state TEXT NOT NULL CHECK(handoff_state IN ('','acknowledged','unknown'))
);
CREATE INDEX result_expiry ON results(completed_at,id);
CREATE TABLE result_lines(request_id TEXT NOT NULL REFERENCES results(id) ON DELETE CASCADE,position INTEGER NOT NULL,text TEXT NOT NULL,PRIMARY KEY(request_id,position));
CREATE TABLE workflow(id INTEGER PRIMARY KEY CHECK(id=1),revision TEXT NOT NULL,enabled INTEGER NOT NULL,file TEXT NOT NULL);
INSERT INTO requests(id,op,selector,chat_id,history,activate,force,file,message,host,session_path,session_id)
VALUES('queued','send-file','','chat',0,0,0,'/old/mount/cli-requests/queued.d/photo.png','','','',''),
      ('remote','','','',0,0,0,'','old request','peer','/sessions/work.jsonl','work');
INSERT INTO results VALUES('accepted','',123,1,'acknowledged');
INSERT INTO result_lines VALUES('accepted',0,'rc.3 receipt');
PRAGMA user_version=1;
