package store

import (
	"context"
	"time"
)

// SoftwareTemplateRow is an own software template, stored as JSON (the
// swtemplates package owns its shape).
type SoftwareTemplateRow struct {
	Key       string
	Body      []byte
	CreatedBy string
	UpdatedAt time.Time
}

// ListSoftwareTemplates returns the own templates.
func (s *Store) ListSoftwareTemplates(ctx context.Context) ([]SoftwareTemplateRow, error) {
	rows, err := s.pool.Query(ctx, "SELECT key, body, created_by, updated_at FROM software_templates ORDER BY key")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SoftwareTemplateRow{}
	for rows.Next() {
		var r SoftwareTemplateRow
		if err := rows.Scan(&r.Key, &r.Body, &r.CreatedBy, &r.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SoftwareTemplateByKey returns an own template.
func (s *Store) SoftwareTemplateByKey(ctx context.Context, key string) (SoftwareTemplateRow, error) {
	var r SoftwareTemplateRow
	err := s.pool.QueryRow(ctx, "SELECT key, body, created_by, updated_at FROM software_templates WHERE key = $1", key).
		Scan(&r.Key, &r.Body, &r.CreatedBy, &r.UpdatedAt)
	return r, mapErr(err)
}

// PutSoftwareTemplate adds or replaces an own template.
func (s *Store) PutSoftwareTemplate(ctx context.Context, key string, body []byte, by string) error {
	_, err := s.pool.Exec(ctx, `INSERT INTO software_templates (key, body, created_by) VALUES ($1, $2, $3)
		ON CONFLICT (key) DO UPDATE SET body = EXCLUDED.body, updated_at = now()`, key, body, by)
	return err
}

// DeleteSoftwareTemplate removes an own template.
func (s *Store) DeleteSoftwareTemplate(ctx context.Context, key string) error {
	tag, err := s.pool.Exec(ctx, "DELETE FROM software_templates WHERE key = $1", key)
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}
