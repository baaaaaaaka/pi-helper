package engine

import (
	"github.com/baaaaaaaka/pi-helper/internal/core/engine/transcript"
	"github.com/baaaaaaaka/pi-helper/internal/core/store"
)

type mirrorEffects struct {
	posted                            int
	liveThrough                       int64
	woke, created, released, activity bool
}

type mirrorOutbox struct {
	mirrorEffects
	msgs               []store.OutMsg
	firstLive, anyLive bool
}

func (e *Engine) commitMirrorBatch(f *mirrorFile, thread string, records []mirrorDelivery, info transcript.FileInfo, cursor mirrorCursor) (mirrorEffects, error) {
	e.mu.Lock()
	var label string
	var creating bool
	if cs := e.convs[f.src.ConvID]; cs != nil {
		label, creating = cs.label, cs.state == store.ConvCreating
	}
	e.mu.Unlock()
	var batch mirrorOutbox
	err := e.update(func(tx *store.Tx) error {
		batch = mirrorOutbox{}
		if err := e.enqueueMirrorBatch(tx, f, thread, records, &batch); err != nil {
			return err
		}
		if batch.posted > 0 && creating {
			created, err := e.announceMirrorChat(tx, f.src.ConvID, label, &batch)
			if err != nil {
				return err
			}
			batch.created = created
		}
		if batch.activity || info.Size > f.src.Size {
			woke, err := wakeMirrorChat(tx, f.src.ConvID)
			if err != nil {
				return err
			}
			batch.woke = woke
		}
		if err := saveMirrorCursor(tx, f, info, cursor, batch.msgs); err != nil {
			return err
		}
		if batch.anyLive {
			var err error
			if batch.liveThrough, err = tx.LastSeq(f.src.ConvID); err != nil {
				return err
			}
		}
		return e.importProgress(tx, f, batch.posted)
	})
	return batch.mirrorEffects, err
}

func (e *Engine) enqueueMirrorBatch(tx *store.Tx, f *mirrorFile, thread string, records []mirrorDelivery, batch *mirrorOutbox) error {
	for _, r := range records {
		if r.o.Kind == transcript.OutputEnd {
			if _, err := tx.Enqueue(f.src.ConvID, batch.msgs); err != nil {
				return err
			}
			batch.msgs = nil
			local, err := e.progressOwner("", r.o.TurnID, tx.TranscriptProgressTurn)
			if err != nil {
				return err
			}
			if err := tx.CompleteTranscriptProgress(local, r.o.TurnID); err != nil {
				return err
			}
			batch.released = true
			continue
		}
		keep, err := e.unrecordedMirrorDelivery(tx, r)
		if err != nil {
			return err
		}
		if !keep {
			continue
		}
		live := !f.catchingUp(r.o)
		if batch.posted == 0 {
			batch.firstLive = live
		}
		batch.anyLive = batch.anyLive || (live && len(r.msgs) > 0)
		batch.activity = batch.activity || len(r.msgs) > 0
		batch.msgs = append(batch.msgs, r.msgs...)
		batch.posted++
		if live && r.o.Kind == transcript.OutputFinal {
			if err := e.addNotify(tx, pendingNotify{Conv: f.src.ConvID, Key: transcript.MirrorKeyPrefix(thread, r.o.RecordID),
				Text: clipText(r.o.Text, 400)}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (e *Engine) unrecordedMirrorDelivery(tx *store.Tx, r mirrorDelivery) (bool, error) {
	if r.o.Kind == transcript.OutputStatus || r.o.Kind == transcript.OutputCompact {
		local, err := e.progressOwner("", r.o.TurnID, tx.TranscriptProgressTurn)
		if err != nil {
			return false, err
		}
		if local != 0 {
			gap, err := tx.TranscriptProgressGap(local)
			if err != nil || gap {
				return false, err
			}
		}
	}
	seen, err := tx.RecordedParts(r.msgs)
	return !seen, err
}

func (e *Engine) announceMirrorChat(tx *store.Tx, id int64, label string, batch *mirrorOutbox) (bool, error) {
	v, _, err := tx.Meta(discoveredKey(id))
	if err != nil || v != discoveredPending {
		return false, err
	}
	if err := e.enqueueNotice(tx, id, "ready:"+label, textLocalDetected(label)); err != nil {
		return false, err
	}
	if err := tx.SetMeta(discoveredKey(id), discoveredReady); err != nil {
		return false, err
	}
	if batch.firstLive {
		// The startup summary announces catch-up chats.
		if err := e.addNotify(tx, pendingNotify{Conv: id, Key: "ready:" + label + ":", Kind: notifyLocal}); err != nil {
			return false, err
		}
		if err := markAnnounced(tx, id); err != nil {
			return false, err
		}
	}
	return true, nil
}

func wakeMirrorChat(tx *store.Tx, id int64) (bool, error) {
	c, ok, err := tx.Conversation(id)
	if err != nil || !ok || c.State != store.ConvParked {
		return false, err
	}
	return true, tx.Wake(id)
}

func saveMirrorCursor(tx *store.Tx, f *mirrorFile, info transcript.FileInfo, cursor mirrorCursor, msgs []store.OutMsg) error {
	if err := tx.AdvanceSource(f.src.ID, cursor.off, cursor.line, info.Size, ms(info.MTime), info.Inode, msgs); err != nil {
		return err
	}
	if cursor.proof != nil {
		if err := tx.SetMirrorCheckpoint(f.src.ID, *cursor.proof); err != nil {
			return err
		}
	}
	if cursor.saved != f.infoSaved && f.src.ID != 0 {
		return tx.SetSourceInfo(f.src.ID, cursor.saved)
	}
	return nil
}
