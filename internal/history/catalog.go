package history

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
)

const baseColumns = "path, id, cwd, parent, name, prompt, messages, created_ns, modified_ns, size"
const columns = baseColumns + ", title_proof"

type catalogRow struct {
	Session
	size       int64
	titleProof string
}

type rowsQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func readRows(ctx context.Context, db rowsQueryer, suffix string, args ...any) (result []catalogRow, err error) {
	return readCatalogRows(ctx, db, columns, suffix, args...)
}

func readCatalogRows(ctx context.Context, db rowsQueryer, projection, suffix string, args ...any) (result []catalogRow, err error) {
	rows, err := db.QueryContext(ctx, "SELECT "+projection+" FROM catalog "+suffix, args...)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() && len(result) < maxSessions {
		var s catalogRow
		var created, modified int64
		err := rows.Scan(&s.FilePath, &s.SessionID, &s.ProjectPath, &s.ParentPath,
			&s.ThreadName, &s.FirstPrompt, &s.MessageCount, &created, &modified, &s.size, &s.titleProof)
		if err != nil {
			return nil, err
		}
		s.CreatedAt, s.ModifiedAt = fromNS(created), fromNS(modified)
		s.FileSize = s.size
		result = append(result, s)
	}
	return result, rows.Err()
}

// Recent reads a bounded startup view. A missing cache is a cold start.
func (c *Catalog) Recent(ctx context.Context, cwd string) (_ []Project, err error) {
	if _, err := os.Stat(c.config.CachePath); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	db, err := c.open("ro")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	v, err := version(ctx, tx)
	if err != nil || v == 0 {
		return nil, err
	}
	return recentRows(ctx, tx, v, c.config.Root, cwd)
}

func recentRows(ctx context.Context, db rowsQueryer, v int, root, cwd string) ([]Project, error) {
	projection := columns
	switch v {
	case legacyCacheVersion:
		projection = baseColumns + ", ''"
	case cacheVersion:
	default:
		return nil, errSchema
	}
	const scope = "WHERE id<>'' AND EXISTS (SELECT 1 FROM meta WHERE root=?) "
	const order = "ORDER BY modified_ns DESC, path LIMIT ?"
	rows, err := readCatalogRows(ctx, db, projection, scope+order, root, RecentLimit)
	if err != nil || cwd == "" {
		return group(rows), err
	}
	current, err := readCatalogRows(ctx, db, projection, scope+"AND cwd=? "+order, root, cwd, RecentLimit)
	seen := make(map[string]struct{}, len(rows))
	for _, r := range rows {
		seen[r.FilePath] = struct{}{}
	}
	for _, r := range current {
		if _, ok := seen[r.FilePath]; !ok {
			rows = append(rows, r)
		}
	}
	return group(rows), err
}

const MaxForkDepth = 32

func group(rows []catalogRow) []Project {
	byPath := make(map[string]int, len(rows))
	for i, s := range rows {
		if s.SessionID != "" {
			byPath[s.FilePath] = i
		}
	}
	children := make(map[int][]int)
	var roots []int
	for i := range rows {
		s := &rows[i]
		if s.SessionID == "" {
			continue
		}
		if parent, ok := byPath[s.ParentPath]; ok && i != parent {
			s.ParentSessionID = rows[parent].SessionID
			children[parent] = append(children[parent], i)
		} else {
			roots = append(roots, i)
		}
	}
	seen := make([]bool, len(rows))
	indexes := make(map[string]int)
	var projects []Project
	for _, i := range roots {
		addProject(&projects, indexes, buildBranch(rows, children, seen, i, 0))
	}
	for i := range rows {
		if !seen[i] && rows[i].SessionID != "" {
			addProject(&projects, indexes, buildBranch(rows, children, seen, i, 0))
		}
	}
	return projects
}

func buildBranch(rows []catalogRow, children map[int][]int, seen []bool, index, depth int) Session {
	seen[index] = true
	s := rows[index].Session
	if depth == MaxForkDepth {
		return s
	}
	for _, child := range children[index] {
		if !seen[child] {
			s.Children = append(s.Children, ChildSession(buildBranch(rows, children, seen, child, depth+1)))
		}
	}
	return s
}

func addProject(projects *[]Project, indexes map[string]int, s Session) {
	i, exists := indexes[s.ProjectPath]
	if !exists {
		i = len(*projects)
		indexes[s.ProjectPath] = i
		*projects = append(*projects, Project{Key: s.ProjectPath, Path: s.ProjectPath})
	}
	(*projects)[i].Sessions = append((*projects)[i].Sessions, s)
}

func (c *Catalog) writeRows(ctx context.Context, db *sql.DB, updates []catalogRow, deleted []string) error {
	if len(updates) == 0 && len(deleted) == 0 {
		return nil
	}
	return c.write(ctx, db, func(tx *sql.Tx) error {
		for _, path := range deleted {
			if _, err := tx.ExecContext(ctx, "DELETE FROM catalog WHERE path=?", path); err != nil {
				return err
			}
		}
		stmt, err := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO catalog(`+columns+`) VALUES(?,?,?,?,?,?,?,?,?,?,?)`)
		if err != nil {
			return err
		}
		for _, s := range updates {
			_, err := stmt.ExecContext(ctx, s.FilePath, s.SessionID, s.ProjectPath, s.ParentPath,
				s.ThreadName, s.FirstPrompt, s.MessageCount, timeNS(s.CreatedAt), timeNS(s.ModifiedAt), s.size, s.titleProof)
			if err != nil {
				return errors.Join(err, stmt.Close())
			}
		}
		return stmt.Close()
	})
}
