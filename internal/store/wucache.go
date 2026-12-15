package store

// Windows Update server cache: download files per update and their state.

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// WU cache file states.
const (
	WUFileNew         = "new"
	WUFileQueued      = "queued"
	WUFileDownloading = "downloading"
	WUFileReady       = "ready"
	WUFileFailed      = "failed"
)

// WUUpdateFile is a reported download file of an update.
type WUUpdateFile struct {
	UpdateID string
	Leaf     string
	URL      string
	Name     string
	SHA1     string
}

// SaveWUUpdateFiles records the files of updates as an agent reported them.
func (s *Store) SaveWUUpdateFiles(ctx context.Context, files []WUUpdateFile) error {
	if len(files) == 0 {
		return nil
	}
	b := &pgx.Batch{}
	for _, f := range files {
		b.Queue(`INSERT INTO wu_files (url, name, sha1) VALUES ($1, $2, $3) ON CONFLICT (url) DO NOTHING`, f.URL, f.Name, f.SHA1)
		b.Queue(`INSERT INTO wu_update_files (update_id, leaf_id, url) VALUES ($1, $2, $3)
			ON CONFLICT (update_id, url) DO UPDATE SET leaf_id = $2, seen_at = now()`, f.UpdateID, f.Leaf, f.URL)
	}
	return s.pool.SendBatch(ctx, b).Close()
}

// MarkWUNeeded marks the files of these updates as needed now and queues
// the ones not held yet. Failed files are queued again after retryAfter.
func (s *Store) MarkWUNeeded(ctx context.Context, updateIDs []string, retryAfter time.Duration) (int, error) {
	if len(updateIDs) == 0 {
		return 0, nil
	}
	tag, err := s.pool.Exec(ctx, `UPDATE wu_files f SET needed_at = now(),
		state = CASE WHEN f.state = 'new' OR (f.state = 'failed' AND f.needed_at < now() - $2::interval) THEN 'queued' ELSE f.state END,
		attempts = CASE WHEN f.state = 'failed' AND f.needed_at < now() - $2::interval THEN 0 ELSE f.attempts END
		WHERE f.url IN (SELECT url FROM wu_update_files WHERE update_id = ANY($1))`, updateIDs, retryAfter.String())
	return int(tag.RowsAffected()), err
}

// WUNeedCandidate is a missing update on a Windows device with a patch policy.
type WUNeedCandidate struct {
	PolicyID int64
	Row      PatchRow
}

// WUNeedCandidates lists the missing Windows updates per patch policy that
// have reported download files, for working out which to cache.
func (s *Store) WUNeedCandidates(ctx context.Context) ([]WUNeedCandidate, error) {
	rows, err := s.pool.Query(ctx, `SELECT COALESCE(d.patch_policy_override, g.patch_policy_id), p.update_id, max(p.category), max(p.severity), max(p.released_at),
		min(p.first_seen_at), COALESCE(max(x.decision), '')
		FROM device_patches p JOIN devices d ON d.id = p.device_id JOIN device_groups g ON g.id = d.group_id
		LEFT JOIN patch_decisions x ON x.update_id = p.update_id
		WHERE d.platform = 'windows' AND COALESCE(d.patch_policy_override, g.patch_policy_id) IS NOT NULL
			AND EXISTS (SELECT 1 FROM wu_update_files u WHERE u.update_id = p.update_id)
		GROUP BY 1, p.update_id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (WUNeedCandidate, error) {
		var c WUNeedCandidate
		err := r.Scan(&c.PolicyID, &c.Row.UpdateID, &c.Row.Category, &c.Row.Severity, &c.Row.ReleasedAt, &c.Row.FirstSeenAt, &c.Row.Decision)
		return c, err
	})
}

// WUFile is one file in the cache.
type WUFile struct {
	URL         string     `json:"url"`
	Name        string     `json:"name"`
	SHA1        string     `json:"sha1"`
	SHA256      string     `json:"sha256"`
	Size        int64      `json:"size"`
	State       string     `json:"state"`
	Error       string     `json:"error"`
	Attempts    int        `json:"attempts"`
	FirstSeenAt time.Time  `json:"firstSeenAt"`
	NeededAt    *time.Time `json:"neededAt"`
	ReadyAt     *time.Time `json:"readyAt"`
	BytesServed int64      `json:"bytesServed"`
}

const wuFileCols = `f.url, f.name, f.sha1, f.sha256, f.size, f.state, f.error, f.attempts, f.first_seen_at, f.needed_at, f.ready_at, f.bytes_served`

func scanWUFile(row pgx.Row) (WUFile, error) {
	var f WUFile
	err := row.Scan(&f.URL, &f.Name, &f.SHA1, &f.SHA256, &f.Size, &f.State, &f.Error, &f.Attempts, &f.FirstSeenAt, &f.NeededAt, &f.ReadyAt, &f.BytesServed)
	return f, err
}

// NextWUDownload takes the next queued file and marks it downloading.
func (s *Store) NextWUDownload(ctx context.Context) (WUFile, error) {
	f, err := scanWUFile(s.pool.QueryRow(ctx, `UPDATE wu_files f SET state = 'downloading', attempts = f.attempts + 1
		WHERE f.url = (SELECT url FROM wu_files WHERE state = 'queued' ORDER BY needed_at DESC NULLS LAST, first_seen_at LIMIT 1
			FOR UPDATE SKIP LOCKED) RETURNING `+wuFileCols))
	if errors.Is(err, pgx.ErrNoRows) {
		return WUFile{}, ErrNotFound
	}
	return f, err
}

// FinishWUDownload records the outcome of a download.
func (s *Store) FinishWUDownload(ctx context.Context, url, state, sha256 string, size int64, msg string) error {
	_, err := s.pool.Exec(ctx, `UPDATE wu_files SET state = $2, sha256 = CASE WHEN $3 = '' THEN sha256 ELSE $3 END,
		size = CASE WHEN $4 > 0 THEN $4 ELSE size END, error = $5, ready_at = CASE WHEN $2 = 'ready' THEN now() ELSE ready_at END
		WHERE url = $1`, url, state, sha256, size, msg)
	return err
}

// ResetWUDownloads queues files that were downloading when the server stopped.
func (s *Store) ResetWUDownloads(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `UPDATE wu_files SET state = 'queued' WHERE state = 'downloading'`)
	return err
}

// RetryWUFailed queues every failed file again.
func (s *Store) RetryWUFailed(ctx context.Context) (int, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE wu_files SET state = 'queued', attempts = 0, error = '' WHERE state = 'failed'`)
	return int(tag.RowsAffected()), err
}

// WUReadyFiles returns the cached files of updates; complete reports per
// update whether every reported file is ready (an update without reported
// files is not complete).
func (s *Store) WUReadyFiles(ctx context.Context, updateIDs []string) (map[string][]WUCachedFile, map[string]bool, error) {
	files := map[string][]WUCachedFile{}
	complete := map[string]bool{}
	if len(updateIDs) == 0 {
		return files, complete, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT u.update_id, u.leaf_id, f.name, f.sha256, f.size, f.state
		FROM wu_update_files u JOIN wu_files f ON f.url = u.url WHERE u.update_id = ANY($1) ORDER BY u.update_id, u.leaf_id, f.name`, updateIDs)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var f WUCachedFile
		var state string
		if err := rows.Scan(&f.UpdateID, &f.Leaf, &f.Name, &f.SHA256, &f.Size, &state); err != nil {
			return nil, nil, err
		}
		if _, seen := complete[f.UpdateID]; !seen {
			complete[f.UpdateID] = true
		}
		if state != WUFileReady || f.SHA256 == "" {
			complete[f.UpdateID] = false
			continue
		}
		files[f.UpdateID] = append(files[f.UpdateID], f)
	}
	return files, complete, rows.Err()
}

// WUCachedFile is a ready file of an update.
type WUCachedFile struct {
	UpdateID string
	Leaf     string
	Name     string
	SHA256   string
	Size     int64
}

// WUFileBySHA returns a ready file by its SHA-256.
func (s *Store) WUFileBySHA(ctx context.Context, sum string) (WUFile, error) {
	f, err := scanWUFile(s.pool.QueryRow(ctx, `SELECT `+wuFileCols+` FROM wu_files f WHERE f.sha256 = $1 AND f.state = 'ready' LIMIT 1`, sum))
	if errors.Is(err, pgx.ErrNoRows) {
		return WUFile{}, ErrNotFound
	}
	return f, err
}

// AddWUServed counts bytes sent to agents (traffic not fetched from Microsoft).
func (s *Store) AddWUServed(ctx context.Context, sum string, n int64) error {
	_, err := s.pool.Exec(ctx, `UPDATE wu_files SET bytes_served = bytes_served + $2 WHERE sha256 = $1 AND state = 'ready'`, sum, n)
	return err
}

// WUReadyHashes lists the SHA-256 of the ready files (for distribution servers).
func (s *Store) WUReadyHashes(ctx context.Context) ([]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT DISTINCT sha256 FROM wu_files WHERE state = 'ready' AND sha256 <> ''`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// WUCleanupCandidates returns ready files not needed since before, least
// recently needed first.
func (s *Store) WUCleanupCandidates(ctx context.Context, before time.Time) ([]WUFile, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+wuFileCols+` FROM wu_files f WHERE f.state = 'ready'
		AND COALESCE(f.needed_at, f.ready_at, f.first_seen_at) < $1 ORDER BY COALESCE(f.needed_at, f.ready_at, f.first_seen_at)`, before)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (WUFile, error) { return scanWUFile(r) })
}

// DropWUFile forgets that a file is held: it becomes new again.
func (s *Store) DropWUFile(ctx context.Context, url string) error {
	_, err := s.pool.Exec(ctx, `UPDATE wu_files SET state = 'new', sha256 = '', ready_at = NULL, error = '' WHERE url = $1`, url)
	return err
}

// ForgetWUFiles removes files and updates nobody reported for a long time.
func (s *Store) ForgetWUFiles(ctx context.Context, before time.Time) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM wu_update_files WHERE seen_at < $1`, before); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM wu_files f WHERE f.state <> 'ready'
		AND NOT EXISTS (SELECT 1 FROM wu_update_files u WHERE u.url = f.url)`)
	return err
}

// WUCacheStats sums up the cache.
type WUCacheStats struct {
	Files       int   `json:"files"`
	Ready       int   `json:"ready"`
	Queued      int   `json:"queued"`
	Downloading int   `json:"downloading"`
	Failed      int   `json:"failed"`
	Bytes       int64 `json:"bytes"`
	BytesServed int64 `json:"bytesServed"`
}

// WUCacheStats counts the files per state.
func (s *Store) WUCacheStats(ctx context.Context) (WUCacheStats, error) {
	var st WUCacheStats
	err := s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE state <> 'new')::int, count(*) FILTER (WHERE state = 'ready')::int,
		count(*) FILTER (WHERE state = 'queued')::int, count(*) FILTER (WHERE state = 'downloading')::int,
		count(*) FILTER (WHERE state = 'failed')::int, COALESCE(sum(size) FILTER (WHERE state = 'ready'), 0)::bigint,
		COALESCE(sum(bytes_served), 0)::bigint FROM wu_files`).Scan(&st.Files, &st.Ready, &st.Queued, &st.Downloading, &st.Failed, &st.Bytes, &st.BytesServed)
	return st, err
}

// WUCacheUpdate is one update with the state of its files, for the UI.
type WUCacheUpdate struct {
	UpdateID string     `json:"updateId"`
	Title    string     `json:"title"`
	KB       string     `json:"kb"`
	Category string     `json:"category"`
	Devices  int        `json:"devices"`
	Files    int        `json:"files"`
	Ready    int        `json:"ready"`
	Failed   int        `json:"failed"`
	Pending  int        `json:"pending"` // queued or downloading
	Bytes    int64      `json:"bytes"`
	Error    string     `json:"error"`
	NeededAt *time.Time `json:"neededAt"`
}

// ListWUCacheUpdates returns the updates whose files the cache holds or wants.
func (s *Store) ListWUCacheUpdates(ctx context.Context) ([]WUCacheUpdate, error) {
	rows, err := s.pool.Query(ctx, `SELECT u.update_id, COALESCE(max(p.title), u.update_id), COALESCE(max(p.kb), ''), COALESCE(max(p.category), ''),
		count(DISTINCT p.device_id)::int, count(DISTINCT f.url)::int,
		count(DISTINCT f.url) FILTER (WHERE f.state = 'ready')::int, count(DISTINCT f.url) FILTER (WHERE f.state = 'failed')::int,
		count(DISTINCT f.url) FILTER (WHERE f.state IN ('queued', 'downloading'))::int,
		COALESCE((SELECT sum(f2.size) FROM wu_files f2 WHERE f2.state = 'ready'
			AND f2.url IN (SELECT x.url FROM wu_update_files x WHERE x.update_id = u.update_id)), 0)::bigint,
		COALESCE(max(f.error), ''), max(f.needed_at)
		FROM wu_update_files u JOIN wu_files f ON f.url = u.url LEFT JOIN device_patches p ON p.update_id = u.update_id
		GROUP BY u.update_id HAVING bool_or(f.state <> 'new')
		ORDER BY max(f.needed_at) DESC NULLS LAST, 2 LIMIT 1000`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (WUCacheUpdate, error) {
		var u WUCacheUpdate
		err := r.Scan(&u.UpdateID, &u.Title, &u.KB, &u.Category, &u.Devices, &u.Files, &u.Ready, &u.Failed, &u.Pending, &u.Bytes, &u.Error, &u.NeededAt)
		return u, err
	})
}
