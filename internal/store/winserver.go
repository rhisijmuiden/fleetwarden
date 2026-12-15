package store

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

// Windows Server management: reports, role and feature changes and watched
// services.

// ServerReportUpdate is a report as the server stores it.
type ServerReportUpdate struct {
	DeviceID      string
	CollectedAt   time.Time
	Roles         []string
	Features      int
	PendingReboot bool
	Report        json.RawMessage
	// Services are the states of the watched services in the report.
	Services []WatchedState
}

// WatchedState is the state of one watched service.
type WatchedState struct {
	Name, DisplayName, State string
}

// SaveServerReport stores the report and the states of the watched
// services in it.
func (s *Store) SaveServerReport(ctx context.Context, u ServerReportUpdate) error {
	if u.Roles == nil {
		u.Roles = []string{}
	}
	return s.tx(ctx, func(tx txx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO server_reports (device_id, collected_at, roles, features, pending_reboot, report)
			VALUES ($1::uuid, $2, $3, $4, $5, $6)
			ON CONFLICT (device_id) DO UPDATE SET collected_at = EXCLUDED.collected_at, received_at = now(), roles = EXCLUDED.roles,
			features = EXCLUDED.features, pending_reboot = EXCLUDED.pending_reboot, report = EXCLUDED.report`,
			u.DeviceID, u.CollectedAt, u.Roles, u.Features, u.PendingReboot, u.Report); err != nil {
			return err
		}
		for _, w := range u.Services {
			// A service the watcher marked restart_failed stays so until it
			// runs again: a report only says "stopped".
			if _, err := tx.Exec(ctx, `UPDATE server_watched_services SET
				display_name = CASE WHEN $4 <> '' THEN $4 ELSE display_name END,
				state = CASE WHEN state = 'restart_failed' AND $3 IN ('stopped', 'failed') THEN state ELSE $3 END,
				changed_at = CASE WHEN state IS DISTINCT FROM $3 AND NOT (state = 'restart_failed' AND $3 IN ('stopped', 'failed'))
					THEN now() ELSE changed_at END
				WHERE device_id::text = $1 AND lower(name) = lower($2)`, u.DeviceID, w.Name, w.State, w.DisplayName); err != nil {
				return err
			}
		}
		return nil
	})
}

// DeviceServer is the stored report of one server.
type DeviceServer struct {
	CollectedAt   time.Time       `json:"collectedAt"`
	ReceivedAt    time.Time       `json:"receivedAt"`
	PendingReboot bool            `json:"pendingReboot"`
	Report        json.RawMessage `json:"report"`
}

// DeviceServer returns the last report of a server.
func (s *Store) DeviceServer(ctx context.Context, deviceID string) (DeviceServer, error) {
	var d DeviceServer
	err := s.pool.QueryRow(ctx, `SELECT collected_at, received_at, pending_reboot, report FROM server_reports WHERE device_id::text = $1`,
		deviceID).Scan(&d.CollectedAt, &d.ReceivedAt, &d.PendingReboot, &d.Report)
	return d, mapErr(err)
}

// ServerRow is one server in the overview.
type ServerRow struct {
	DeviceID      string     `json:"deviceId"`
	Hostname      string     `json:"hostname"`
	GroupID       int64      `json:"groupId"`
	GroupName     string     `json:"groupName"`
	OSName        string     `json:"osName"`
	OSVersion     string     `json:"osVersion"`
	OSBuild       string     `json:"osBuild"`
	Domain        string     `json:"domain"`
	LastSeenAt    *time.Time `json:"lastSeenAt"`
	BootTime      *time.Time `json:"bootTime"`
	CollectedAt   *time.Time `json:"collectedAt"`
	Roles         []string   `json:"roles"`
	Features      int        `json:"features"`
	PendingReboot bool       `json:"pendingReboot"`
	Watched       int        `json:"watched"`
	ServicesDown  int        `json:"servicesDown"`
}

// ServerQuery filters the overview.
type ServerQuery struct {
	Scope   Scope
	Search  string
	GroupID int64
	// Filter: reboot (restart pending), services (a watched service down),
	// unreported.
	Filter string
}

// serviceDown lists the states of a watched service that count as down.
const serviceDown = "('stopped', 'failed', 'restart_failed', 'missing')"

// ListServers returns the Windows Servers with their last report.
func (s *Store) ListServers(ctx context.Context, q ServerQuery) ([]ServerRow, error) {
	where := []string{"($1 OR d.group_id = ANY($2))", "d.platform = 'windows'", "d.kind = 'server'"}
	args := []any{q.Scope.All, q.Scope.groups()}
	add := func(cond string, v ...any) {
		for _, x := range v {
			args = append(args, x)
			cond = strings.Replace(cond, "?", "$"+itoa(len(args)), 1)
		}
		where = append(where, cond)
	}
	if q.Search != "" {
		like := "%" + likeEscape(q.Search) + "%"
		add("(d.hostname ILIKE ? OR d.domain ILIKE ? OR array_to_string(sr.roles, ' ') ILIKE ?)", like, like, like)
	}
	if q.GroupID != 0 {
		add("? = ANY(d.group_ids)", q.GroupID) // static or dynamic member
	}
	switch q.Filter {
	case "reboot":
		add("sr.pending_reboot")
	case "services":
		add("EXISTS (SELECT 1 FROM server_watched_services w WHERE w.device_id = d.id AND w.state IN " + serviceDown + ")")
	case "unreported":
		add("sr.device_id IS NULL")
	}
	rows, err := s.pool.Query(ctx, `SELECT d.id::text, d.hostname, d.group_id, g.name, d.os_name, d.os_version, d.os_build, d.domain,
		d.last_seen_at, d.boot_time, sr.collected_at, COALESCE(sr.roles, '{}'), COALESCE(sr.features, 0), COALESCE(sr.pending_reboot, false),
		(SELECT count(*) FROM server_watched_services w WHERE w.device_id = d.id)::int,
		(SELECT count(*) FROM server_watched_services w WHERE w.device_id = d.id AND w.state IN `+serviceDown+`)::int
		FROM devices d JOIN device_groups g ON g.id = d.group_id LEFT JOIN server_reports sr ON sr.device_id = d.id
		WHERE `+strings.Join(where, " AND ")+` ORDER BY lower(d.hostname), d.id LIMIT 5000`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ServerRow{}
	for rows.Next() {
		var r ServerRow
		if err := rows.Scan(&r.DeviceID, &r.Hostname, &r.GroupID, &r.GroupName, &r.OSName, &r.OSVersion, &r.OSBuild, &r.Domain,
			&r.LastSeenAt, &r.BootTime, &r.CollectedAt, &r.Roles, &r.Features, &r.PendingReboot, &r.Watched, &r.ServicesDown); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ---- actions ----

// ServerAction is a role or feature change.
type ServerAction struct {
	ID              int64      `json:"id"`
	DeviceID        string     `json:"deviceId"`
	Action          string     `json:"action"`
	Names           []string   `json:"names"`
	ManagementTools bool       `json:"managementTools"`
	Restart         bool       `json:"restart"`
	State           string     `json:"state"`
	Message         string     `json:"message"`
	RestartNeeded   bool       `json:"restartNeeded"`
	RequestedBy     string     `json:"requestedBy"`
	CreatedAt       time.Time  `json:"createdAt"`
	FinishedAt      *time.Time `json:"finishedAt"`
}

const serverActionCols = `id, device_id::text, action, names, management_tools, restart, state, message, restart_needed, requested_by,
	created_at, finished_at`

func scanServerAction(row interface{ Scan(...any) error }) (ServerAction, error) {
	var a ServerAction
	err := row.Scan(&a.ID, &a.DeviceID, &a.Action, &a.Names, &a.ManagementTools, &a.Restart, &a.State, &a.Message, &a.RestartNeeded,
		&a.RequestedBy, &a.CreatedAt, &a.FinishedAt)
	return a, err
}

// CreateServerAction queues a change. One change per server is open at a
// time (ErrConflict otherwise): Windows runs them one by one anyway.
func (s *Store) CreateServerAction(ctx context.Context, a ServerAction) (ServerAction, error) {
	var out ServerAction
	err := s.tx(ctx, func(tx txx) error {
		if _, err := tx.Exec(ctx, "SELECT 1 FROM devices WHERE id::text = $1 FOR UPDATE", a.DeviceID); err != nil {
			return err
		}
		var open int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM server_actions WHERE device_id::text = $1 AND state IN ('queued', 'running')`,
			a.DeviceID).Scan(&open); err != nil {
			return err
		}
		if open > 0 {
			return ErrConflict
		}
		var err error
		out, err = scanServerAction(tx.QueryRow(ctx, `INSERT INTO server_actions (device_id, action, names, management_tools, restart, requested_by)
			VALUES ($1::uuid, $2, $3, $4, $5, $6) RETURNING `+serverActionCols, a.DeviceID, a.Action, a.Names, a.ManagementTools, a.Restart,
			a.RequestedBy))
		return err
	})
	return out, mapErr(err)
}

// UpdateServerAction records a status from the agent; false when the action
// is unknown or already finished.
func (s *Store) UpdateServerAction(ctx context.Context, deviceID string, id int64, state, msg string, restartNeeded bool) (ServerAction, bool, error) {
	a, err := scanServerAction(s.pool.QueryRow(ctx, `UPDATE server_actions SET state = $3, message = $4, restart_needed = $5,
		finished_at = CASE WHEN $3 IN ('completed', 'failed') THEN now() END
		WHERE id = $1 AND device_id::text = $2 AND state IN ('queued', 'running') RETURNING `+serverActionCols,
		id, deviceID, state, msg, restartNeeded))
	if err != nil {
		if mapErr(err) == ErrNotFound {
			return a, false, nil
		}
		return a, false, err
	}
	return a, true, nil
}

func (s *Store) serverActions(ctx context.Context, query string, args ...any) ([]ServerAction, error) {
	rows, err := s.pool.Query(ctx, "SELECT "+serverActionCols+" FROM server_actions WHERE "+query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ServerAction{}
	for rows.Next() {
		a, err := scanServerAction(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ListServerActions returns the latest changes of a server.
func (s *Store) ListServerActions(ctx context.Context, deviceID string, limit int) ([]ServerAction, error) {
	return s.serverActions(ctx, "device_id::text = $1 ORDER BY created_at DESC, id DESC LIMIT $2", deviceID, limit)
}

// OpenServerActions returns the changes the agent still has to run.
func (s *Store) OpenServerActions(ctx context.Context, deviceID string) ([]ServerAction, error) {
	return s.serverActions(ctx, "device_id::text = $1 AND state IN ('queued', 'running') ORDER BY id", deviceID)
}

// ExpireServerActions fails changes that waited a day for the server or
// ran for more than three hours.
func (s *Store) ExpireServerActions(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `UPDATE server_actions SET state = 'failed', message = 'no answer from the server', finished_at = now()
		WHERE (state = 'queued' AND created_at < now() - interval '1 day') OR (state = 'running' AND created_at < now() - interval '3 hours')`)
	return err
}

// ---- watched services ----

// WatchedService is a service the agent watches on a server.
type WatchedService struct {
	Name        string     `json:"name"`
	Restart     bool       `json:"restart"`
	DisplayName string     `json:"displayName"`
	State       string     `json:"state"`
	LastEvent   string     `json:"lastEvent"`
	LastMessage string     `json:"lastMessage"`
	ChangedAt   *time.Time `json:"changedAt"`
}

// ListWatched returns the watched services of a server.
func (s *Store) ListWatched(ctx context.Context, deviceID string) ([]WatchedService, error) {
	rows, err := s.pool.Query(ctx, `SELECT name, restart, display_name, state, last_event, last_message, changed_at
		FROM server_watched_services WHERE device_id::text = $1 ORDER BY lower(name)`, deviceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WatchedService{}
	for rows.Next() {
		var w WatchedService
		if err := rows.Scan(&w.Name, &w.Restart, &w.DisplayName, &w.State, &w.LastEvent, &w.LastMessage, &w.ChangedAt); err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

// SetWatched replaces the watched services of a server; services that stay
// keep their state.
func (s *Store) SetWatched(ctx context.Context, deviceID string, list []WatchedService) error {
	names := make([]string, len(list))
	for i, w := range list {
		names[i] = strings.ToLower(w.Name)
	}
	return s.tx(ctx, func(tx txx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM server_watched_services WHERE device_id::text = $1 AND NOT (lower(name) = ANY($2))`,
			deviceID, names); err != nil {
			return err
		}
		for _, w := range list {
			if _, err := tx.Exec(ctx, `INSERT INTO server_watched_services (device_id, name, restart) VALUES ($1::uuid, $2, $3)
				ON CONFLICT (device_id, name) DO UPDATE SET restart = EXCLUDED.restart`, deviceID, w.Name, w.Restart); err != nil {
				return err
			}
		}
		return nil
	})
}

// ServiceEvent records an event of a watched service. state is the state it
// leaves the service in.
func (s *Store) ServiceEvent(ctx context.Context, deviceID, name, event, state, msg string, at time.Time) (bool, error) {
	tag, err := s.pool.Exec(ctx, `UPDATE server_watched_services SET last_event = $3, last_message = $4, state = $5, changed_at = $6
		WHERE device_id::text = $1 AND lower(name) = lower($2)`, deviceID, name, event, msg, state, at)
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() > 0, nil
}

// ServicesDown returns, per device, the watched services that are down.
func (s *Store) ServicesDown(ctx context.Context) (map[string][]WatchedService, error) {
	rows, err := s.pool.Query(ctx, `SELECT device_id::text, name, restart, display_name, state, last_event, last_message, changed_at
		FROM server_watched_services WHERE state IN `+serviceDown)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]WatchedService{}
	for rows.Next() {
		var id string
		var w WatchedService
		if err := rows.Scan(&id, &w.Name, &w.Restart, &w.DisplayName, &w.State, &w.LastEvent, &w.LastMessage, &w.ChangedAt); err != nil {
			return nil, err
		}
		out[id] = append(out[id], w)
	}
	return out, rows.Err()
}
