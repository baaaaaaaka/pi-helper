package store

import (
	"strings"
	"testing"
)

const historyRows = 100_000
const dimensionsRows = 10_000
const seriesSQL = `WITH RECURSIVE n(x) AS (SELECT 1 UNION ALL SELECT x+1 FROM n WHERE x<?1) `

func seedOutboxHistory(t testing.TB, s *Store, binding int64) {
	t.Helper()
	mustT(t, s.Update(func(tx *Tx) error {
		if _, err := tx.exec(seriesSQL+`INSERT INTO outbox(binding_id,delivery_key,seq,kind,state,created_at,
 mention,reply_to,append_to,attempt,attempt_token,transport_hash)
 SELECT ?2,'archive:'||x,x,'mirror',CASE x%2 WHEN 0 THEN 'sent' ELSE 'unknown' END,1,0,'','',1,'token:'||x,X'0102' FROM n`, historyRows, binding); err != nil {
			return err
		}
		_, err := tx.exec(`INSERT INTO outbox_parts(outbox_id,binding_id,part,parts,body,body_hash)
 SELECT id,binding_id,1,1,'archive',transport_hash FROM outbox WHERE binding_id=?`, binding)
		return err
	}))
}

func seedHistoricalRows(t *testing.T, s *Store, binding int64) {
	t.Helper()
	mustT(t, s.Update(func(tx *Tx) error {
		for _, q := range dimensionHistory() {
			if _, err := tx.exec(seriesSQL+q, dimensionsRows); err != nil {
				return err
			}
		}
		if _, err := tx.exec(seriesSQL+`INSERT INTO inbound(binding_id,external_id,message_at,sender,kind,body,state,created_at)
 SELECT ?2,'in:'||x,1,'owner','prompt','','done',1 FROM n`, dimensionsRows, binding); err != nil {
			return err
		}
		if _, err := tx.exec(seriesSQL+`INSERT INTO mirror_cursors(binding_id,session_id,byte_offset,line,entry_id,file_size,mtime,file_device,file_id,state)
 SELECT ?2,x,0,0,'',0,0,'','','ignored' FROM n`, dimensionsRows, binding); err != nil {
			return err
		}
		_, err := tx.exec(seriesSQL+`INSERT INTO notifications(notification_key,binding_id,dependency_prefix,kind,body,state,next_attempt_at,created_at)
 SELECT 'notice:'||x,?2,'','final','','sent',0,1 FROM n`, dimensionsRows, binding)
		return err
	}))
}

func dimensionHistory() []string {
	return []string{
		`INSERT INTO threads(label,kind,state,created_at) SELECT 'old:'||x,'work','closed',1 FROM n`,
		`INSERT INTO sessions(path,header_id) SELECT '/old/'||x,'old' FROM n`,
		`INSERT INTO bindings(account_id,thread_id,session_id,chat_id,state) SELECT 1,x,x,'old:'||x,'closed' FROM n`,
		`INSERT INTO inputs(input_key,session_id,source,state,created_at,updated_at) SELECT 'input:'||x,x,'teams','handled',1,1 FROM n`,
		`INSERT INTO runs(run_key,session_id,state,model,thinking_level,started_at,updated_at) SELECT 'run:'||x,x,'completed','','',1,1 FROM n`,
		`INSERT INTO gates(key,until,reason) SELECT 'gate:'||x,0,'old' FROM n`,
		`INSERT INTO questions(question_key,session_id,prompt,sensitive,state,next_attempt_at,created_at) SELECT 'question:'||x,x,'',0,'expired',0,1 FROM n`,
		`INSERT INTO tasks(task_key,kind,subject,state,next_attempt_at,created_at) SELECT 'task:'||x,'old','','done',0,1 FROM n`,
	}
}

type planCase struct {
	name, query string
	waitFor     []string
	args        []any
}

func TestHotQueriesUseIndexes(t *testing.T) {
	s, _ := openTest(t)
	binding := newWork(t, s, "history")
	seedOutboxHistory(t, s, binding)
	seedHistoricalRows(t, s, binding)
	mustT(t, s.Update(func(tx *Tx) error {
		if _, err := tx.Enqueue(binding, []OutMsg{out("next", OutFinal)}); err != nil {
			return err
		}
		_, err := tx.exec("ANALYZE")
		return err
	}))
	for _, p := range hotPlans(binding) {
		t.Run(p.name, func(t *testing.T) { assertPlan(t, s, p) })
	}
}

func hotPlans(b int64) []planCase {
	due := []any{100, 0, 0, maxPage}
	return []planCase{
		{"threads", liveThreadsSQL, []string{"threads_live"}, []any{0, maxPage}},
		{"binding by chat", chatBindingSQL, []string{"bindings_chat"}, []any{1, "history"}},
		{"binding by session", sessionBindingsSQL, []string{"bindings_session"}, []any{1, 0, maxPage}},
		{"inbound", inboundOpenSQL, []string{"inbound_open"}, []any{b, 0, maxPage}},
		{"inputs", inputsReconcileSQL, []string{"inputs_reconcile"}, []any{1, 0, maxPage}},
		{"runs", dueRunsSQL, []string{"runs_open"}, due},
		{"mirrors", mirrorTrackingSQL, []string{"mirror_tracking"}, []any{b, 0, maxPage}},
		{"outbox sender", dueOutboxSQL, []string{"outbox_active", "outbox_send_order"}, []any{0, 100, foreground, recoveryFairWaitMS, maxPage}},
		{"outbox begin", readyOutboxSQL, []string{"outbox_send_order"}, []any{b, 100, foreground, recoveryFairWaitMS}},
		{"outbox pending", pendingOutboxSQL, []string{"outbox_pending"}, []any{b, 0, maxPage}},
		{"outbox held", heldOutboxSQL, []string{"outbox_held"}, []any{b, 1, maxPage}},
		{"outbox unknown", reconcileOutboxSQL, []string{"outbox_unknown"}, []any{0, maxPage}},
		{"outbox sending", sendingOutboxSQL, []string{"outbox_one_send"}, []any{0, maxPage}},
		{"outbox count", pendingAtLeastSQL, []string{"outbox_active"}, []any{b, maxPage}},
		{"outbox progress", pendingProgressSQL, []string{"outbox_active"}, []any{b}},
		{"outbox token", outboxTokenSQL, []string{"outbox_token"}, []any{b, "token:1"}},
		{"outbox external id", byExtSQL, []string{"outbox_ext"}, []any{b, "external"}},
		{"outbox hash", outByHashSQL, []string{"outbox_transport_hash"}, []any{b, []byte{1, 2}, 99, maxPage}},
		{"questions", dueQuestionsSQL, []string{"questions_pending"}, due},
		{"gates", activeGatesSQL, []string{"gates_active"}, []any{100, 0, "", maxPage}},
		{"notifications", dueNotificationsSQL, []string{"notifications_due"}, due},
		{"notification reconciliation", reconcileNotificationsSQL, []string{"notifications_reconcile"}, []any{0, maxPage}},
		{"tasks", dueTasksSQL, []string{"tasks_due"}, due},
		{"task recovery", runningTasksSQL, []string{"tasks_recovery"}, []any{0, maxPage}},
	}
}

func assertPlan(t *testing.T, s *Store, p planCase) {
	t.Helper()
	rows, err := s.r.Query("EXPLAIN QUERY PLAN "+p.query, p.args...)
	mustT(t, err)
	details, err := list(func(sc scanner) (string, error) {
		var id, parent, unused int
		var detail string
		err := sc.Scan(&id, &parent, &unused, &detail)
		return detail, err
	}, rows, nil)
	mustT(t, err)
	for _, want := range p.waitFor {
		found := false
		for _, d := range details {
			found = found || strings.Contains(d, want)
		}
		if !found {
			t.Errorf("missing index %s in %v", want, details)
		}
	}
	for _, d := range details {
		if strings.HasPrefix(d, "SCAN ") && len(strings.Fields(d)) == 2 && d != "SCAN active" && d != "SCAN (subquery-1)" {
			t.Errorf("full scan: %s in %v", d, details)
		}
	}
}

func BenchmarkHotSenderQueue(b *testing.B) {
	s, _ := openTest(b)
	binding := newWork(b, s, "hot")
	seedOutboxHistory(b, s, binding)
	mustT(b, s.Update(func(tx *Tx) error { _, err := tx.Enqueue(binding, []OutMsg{out("due", OutFinal)}); return err }))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		mustT(b, s.Read(func(tx *Tx) error { _, err := tx.NextSendable(tx.Now()); return err }))
	}
}

func BenchmarkUnchangedPoll(b *testing.B) {
	s, _ := openTest(b)
	binding := newWork(b, s, "unchanged")
	msgs := []InboundMsg{{ExtMsgID: "m", Sender: "owner", Kind: "prompt"}}
	poll := func(tx *Tx) error { _, err := tx.AdmitWindow(binding, msgs, "cursor"); return err }
	mustT(b, s.Update(poll))
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		mustT(b, s.Update(poll))
	}
}
