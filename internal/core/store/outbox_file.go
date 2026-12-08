package store

import "fmt"

type FileRef struct {
	Ref, Kind, Name, ContentType, AttachmentID, URL string
	Size                                            int64
}

type OutFile struct {
	LocalPath, UploadURL                 string
	Size, UploadExpiresAt, UploadedBytes int64
	Ref                                  FileRef
}

const outFileColumns = `local_path,size,upload_url,upload_expires_at,uploaded_bytes,ref,ref_kind,ref_name,
 ref_size,ref_content_type,ref_attachment_id,ref_url`

func (t *Tx) insertOutboxFile(id int64, f OutFile) error {
	_, err := t.exec(`INSERT INTO outbox_files(outbox_id,`+outFileColumns+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		id, f.LocalPath, f.Size, f.UploadURL, f.UploadExpiresAt, f.UploadedBytes, f.Ref.Ref, f.Ref.Kind, f.Ref.Name,
		f.Ref.Size, f.Ref.ContentType, f.Ref.AttachmentID, f.Ref.URL)
	return err
}

func scanOutFile(sc scanner) (OutFile, error) {
	var f OutFile
	err := sc.Scan(&f.LocalPath, &f.Size, &f.UploadURL, &f.UploadExpiresAt, &f.UploadedBytes, &f.Ref.Ref,
		&f.Ref.Kind, &f.Ref.Name, &f.Ref.Size, &f.Ref.ContentType, &f.Ref.AttachmentID, &f.Ref.URL)
	return f, err
}

func (t *Tx) OutboxFile(id int64) (OutFile, bool, error) {
	return one(t.row(`SELECT `+outFileColumns+` FROM outbox_files WHERE outbox_id=?`, id), scanOutFile)
}

func (t *Tx) SetUpload(id int64, url string, expiresAt, uploaded int64, itemID string) error {
	f, ok, err := t.OutboxFile(id)
	if err != nil {
		return err
	}
	if !ok {
		return missing("outbox file", id)
	}
	if itemID == "" {
		itemID = f.Ref.Ref
	}
	if f.UploadURL == url && f.UploadExpiresAt == expiresAt && f.UploadedBytes == uploaded && f.Ref.Ref == itemID {
		return nil
	}
	o, err := t.outHead(id)
	if err != nil {
		return err
	}
	if o.State != OutSending {
		return fmt.Errorf("%w: outbox %d is %s", ErrState, id, o.State)
	}
	_, err = t.exec(`UPDATE outbox_files SET upload_url=?,upload_expires_at=?,uploaded_bytes=?,ref=? WHERE outbox_id=?`,
		url, expiresAt, uploaded, itemID, id)
	return err
}
