package data

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/files/app"
	"github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store/query"
)

const entryCols = `owner, path, object_id, size, hash, md5, media_type, modified_at`

func scanEntry(sc scanner) (domain.EntryView, error) {
	var owner, p, obj, hash, md, mt string
	var size, modified int64
	if err := sc.Scan(&owner, &p, &obj, &size, &hash, &md, &mt, &modified); err != nil {
		return domain.EntryView{}, soft(err)
	}
	h, err := domain.ParseContentHash(hash)
	if err != nil {
		return domain.EntryView{}, fmt.Errorf("files: entry %s: %w", p, err)
	}
	m, err := domain.ParseMD5(md)
	if err != nil {
		return domain.EntryView{}, fmt.Errorf("files: entry %s: %w", p, err)
	}
	path, err := domain.ParsePath(p)
	if err != nil {
		return domain.EntryView{}, fmt.Errorf("files: entry %s: %w", p, err)
	}
	v := domain.EntryView{Owner: kernel.OwnerID(owner), Path: path, Token: domain.EntryToken(obj),
		Size: size, Hash: h, MD5: m, MediaType: mt}
	if modified > 0 {
		v.Modified = time.UnixMilli(modified).UTC()
	}
	return v, nil
}

// millis is t as the modified_at column keeps it, 0 for the zero time.
func millis(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.UnixMilli()
}

func (s txStore) Entry(owner kernel.OwnerID, p domain.Path) (domain.SpaceEntry, error) {
	v, err := scanEntry(query.Of(s.tx).QueryRow(`SELECT `+entryCols+` FROM files_entries WHERE owner = ? AND path = ?`,
		string(owner), p.String()))
	if err != nil {
		return domain.SpaceEntry{}, err
	}
	return domain.RestoreEntry(v), nil
}

func (s txStore) Entries(owner kernel.OwnerID, ps []domain.Path) (map[domain.Path]domain.EntryView, error) {
	out := map[domain.Path]domain.EntryView{}
	if len(ps) == 0 {
		return out, nil
	}
	args := []any{string(owner)}
	for _, p := range ps {
		args = append(args, p.String())
	}
	rows, err := query.Of(s.tx).Query(`SELECT `+entryCols+` FROM files_entries WHERE owner = ? AND path IN (`+
		strings.TrimSuffix(strings.Repeat("?, ", len(ps)), ", ")+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		v, err := scanEntry(rows)
		if err != nil {
			return nil, err
		}
		out[v.Path] = v
	}
	return out, rows.Err()
}

// ListEntries pages the entries at or below dir by path; the cursor is the
// last path of the previous page. Paths compare bytewise on both engines
// (COLLATE "C" on PG), and '0' is the byte after '/', so [dir/, dir0) is
// exactly the subtree. Subdirectories are those of the entries on the page.
func (s txStore) ListEntries(owner kernel.OwnerID, dir domain.Path, cursor string, limit int) ([]domain.EntryView, []domain.Path, string, error) {
	if cursor != "" {
		if _, err := domain.ParsePath(cursor); err != nil {
			return nil, nil, "", fmt.Errorf("%w: cursor", domain.ErrInvalidPath)
		}
	}
	q := `SELECT ` + entryCols + ` FROM files_entries WHERE owner = ? AND path > ?`
	args := []any{string(owner), cursor}
	if !dir.IsRoot() {
		q += ` AND (path = ? OR (path >= ? AND path < ?))`
		args = append(args, dir.String(), dir.String()+"/", dir.String()+"0")
	}
	rows, err := query.Of(s.tx).Query(q+` ORDER BY path LIMIT ?`, append(args, int64(limit)+1)...)
	if err != nil {
		return nil, nil, "", err
	}
	defer rows.Close()
	var es []domain.EntryView
	for rows.Next() {
		v, err := scanEntry(rows)
		if err != nil {
			return nil, nil, "", err
		}
		es = append(es, v)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, "", err
	}
	var next string
	if len(es) > limit {
		es = es[:limit]
		next = es[limit-1].Path.String()
	}
	dirs, err := subdirs(dir, es)
	return es, dirs, next, err
}

func subdirs(dir domain.Path, es []domain.EntryView) ([]domain.Path, error) {
	var out []domain.Path
	seen := map[string]bool{}
	for _, e := range es {
		rest := strings.TrimPrefix(strings.TrimPrefix(e.Path.String(), dir.String()), "/")
		seg, _, ok := strings.Cut(rest, "/")
		if !ok || seen[seg] {
			continue
		}
		seen[seg] = true
		p, err := domain.ParsePath(strings.TrimPrefix(dir.String()+"/"+seg, "/"))
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// writeEntry applies one entry CAS on the token.
func (s txStore) writeEntry(w app.EntryWrite) error {
	var r query.Result
	var err error
	v := w.Entry
	switch {
	case w.Expected == "" && w.Delete:
		return s.expectNoEntry(w.Owner, w.Path)
	case w.Expected == "":
		r, err = query.Of(s.tx).Exec(`INSERT INTO files_entries (`+entryCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
			string(w.Owner), w.Path.String(), string(v.Token), v.Size, v.Hash.String(), v.MD5.String(), v.MediaType, millis(v.Modified))
	case w.Delete:
		r, err = query.Of(s.tx).Exec(`DELETE FROM files_entries WHERE owner = ? AND path = ? AND object_id = ?`,
			string(w.Owner), w.Path.String(), string(w.Expected))
	default:
		r, err = query.Of(s.tx).Exec(`UPDATE files_entries SET object_id = ?, size = ?, hash = ?, md5 = ?, media_type = ?, modified_at = ?
			WHERE owner = ? AND path = ? AND object_id = ?`,
			string(v.Token), v.Size, v.Hash.String(), v.MD5.String(), v.MediaType, millis(v.Modified),
			string(w.Owner), w.Path.String(), string(w.Expected))
	}
	if err != nil {
		return err
	}
	return soft(query.ExpectOne(r))
}

func (s txStore) expectNoEntry(owner kernel.OwnerID, p domain.Path) error {
	_, err := s.Entry(owner, p)
	if errors.Is(err, domain.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("%w: entry %s exists", domain.ErrVersionConflict, p)
}
