package store

import (
	"database/sql"
	"errors"
	"fmt"
)

type QuestionState string

const (
	QuestionPending      QuestionState = "pending"
	QuestionAnswered     QuestionState = "answered"
	QuestionSkipped      QuestionState = "skipped"
	QuestionExpired      QuestionState = "expired"
	QuestionCancelled    QuestionState = "cancelled"
	QuestionDisconnected QuestionState = "disconnected"
)

func questionExits(s QuestionState) []QuestionState {
	if s == QuestionPending {
		return []QuestionState{QuestionAnswered, QuestionSkipped, QuestionExpired, QuestionCancelled, QuestionDisconnected}
	}
	return nil
}

type AnswerSource string

const (
	AnswerTeams AnswerSource = "teams"
	AnswerTUI   AnswerSource = "tui"
)

type Question struct {
	ID, SessionID, RunID, NextAttemptAt, CreatedAt int64
	Key, Prompt, Answer                            string
	State                                          QuestionState
	AnsweredBy                                     AnswerSource
	Sensitive                                      bool
}

type QuestionOption struct{ Label, Description string }

const questionColumns = `id,question_key,session_id,COALESCE(run_id,0),prompt,sensitive,state,
 COALESCE(answer,''),answered_by,next_attempt_at,created_at`
const dueQuestionsSQL = `SELECT ` + questionColumns + ` FROM questions WHERE state='pending'
 AND next_attempt_at<=? AND (next_attempt_at,id)>(?,?) ORDER BY next_attempt_at,id LIMIT ?`

func scanQuestion(sc scanner) (Question, error) {
	var v Question
	err := sc.Scan(&v.ID, &v.Key, &v.SessionID, &v.RunID, &v.Prompt, &v.Sensitive, &v.State, &v.Answer, &v.AnsweredBy, &v.NextAttemptAt, &v.CreatedAt)
	return v, err
}

func (t *Tx) AddQuestion(v Question, options []QuestionOption) (int64, error) {
	if len(options) > maxBatch {
		return 0, ErrLimit
	}
	id, err := t.insert(`INSERT INTO questions(question_key,session_id,run_id,prompt,sensitive,state,next_attempt_at,created_at)
 VALUES(?,?,?,?,?,'pending',?,?) ON CONFLICT(question_key) DO NOTHING RETURNING id`,
		v.Key, v.SessionID, nullInt(v.RunID), v.Prompt, v.Sensitive, v.NextAttemptAt, t.now)
	if errors.Is(err, sql.ErrNoRows) {
		return value[int64](t.row(`SELECT id FROM questions WHERE question_key=? AND session_id=? AND run_id IS ?`,
			v.Key, v.SessionID, nullInt(v.RunID)))
	}
	if err != nil {
		return 0, err
	}
	for i, opt := range options {
		if _, err := t.exec(`INSERT INTO question_options(question_id,position,label,description) VALUES(?,?,?,?)`,
			id, i+1, opt.Label, opt.Description); err != nil {
			return 0, err
		}
	}
	return id, nil
}

func (t *Tx) Question(id int64) (Question, bool, error) {
	return one(t.row(`SELECT `+questionColumns+` FROM questions WHERE id=?`, id), scanQuestion)
}

func (t *Tx) QuestionOptions(id int64) ([]QuestionOption, error) {
	rows, err := t.rows(`SELECT label,description FROM question_options WHERE question_id=? ORDER BY position LIMIT ?`, id, maxBatch+1)
	return list(func(sc scanner) (QuestionOption, error) {
		var o QuestionOption
		err := sc.Scan(&o.Label, &o.Description)
		return o, err
	}, rows, err)
}

func (t *Tx) DueQuestions(now int64, after DueCursor) ([]Question, error) {
	rows, err := t.rows(dueQuestionsSQL, now, after.At, after.ID, maxPage)
	return list(scanQuestion, rows, err)
}

// AnswerQuestion claims the same durable row for either endpoint. The caller
// delivers a sensitive answer directly to the waiting TUI tool.
func (t *Tx) AnswerQuestion(id int64, source AnswerSource, answer string) error {
	q, ok, err := t.Question(id)
	if err != nil {
		return err
	}
	if !ok {
		return missing("question", id)
	}
	if (source != AnswerTeams && source != AnswerTUI) || (q.Sensitive && source != AnswerTUI) {
		return fmt.Errorf("%w: question %d cannot be answered by %q", ErrState, id, source)
	}
	var stored any = answer
	if q.Sensitive {
		stored = nil
	}
	return move(t, "questions", id, QuestionAnswered, questionExits, `state='answered',answer=?,answered_by=?`, stored, source)
}

func (t *Tx) CloseQuestion(id int64, to QuestionState) error {
	if to == QuestionAnswered {
		return fmt.Errorf("%w: use AnswerQuestion", ErrState)
	}
	return move(t, "questions", id, to, questionExits, `state=?`, to)
}
