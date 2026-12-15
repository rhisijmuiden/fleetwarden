package store

import (
	"context"
	"errors"
	"slices"

	"github.com/rhisijmuiden/fleetwarden/internal/grouprules"
)

// ErrGroupNotEmpty is returned when a static group with devices (or usable
// enrollment tokens) would become a dynamic group.
var ErrGroupNotEmpty = errors.New("group not empty")

// DynamicGroup is a dynamic group as the membership evaluator needs it.
type DynamicGroup struct {
	ID           int64
	Name         string
	Rules        grouprules.Rules
	RulePriority int
	PatchPolicy  *int64
}

// DynamicGroups returns all groups with rules, by id.
func (s *Store) DynamicGroups(ctx context.Context) ([]DynamicGroup, error) {
	rows, err := s.pool.Query(ctx, "SELECT id, name, rules, rule_priority, patch_policy_id FROM device_groups WHERE rules IS NOT NULL ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DynamicGroup{}
	for rows.Next() {
		var g DynamicGroup
		if err := rows.Scan(&g.ID, &g.Name, &g.Rules, &g.RulePriority, &g.PatchPolicy); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// GroupFacts is a device with the values group rules test.
type GroupFacts struct {
	ID       string
	GroupID  int64
	GroupIDs []int64
	// PatchOverride is the stored patch policy from dynamic groups.
	PatchOverride *int64
	Hostname      string
	OSName        string
	OSBuild       string
	IP            string
	Facts         grouprules.DeviceFacts
}

// DeviceGroupFacts returns the rule facts of the given devices, or of all
// devices when ids is nil, limited to a scope.
func (s *Store) DeviceGroupFacts(ctx context.Context, sc Scope, ids []string) ([]GroupFacts, error) {
	rows, err := s.pool.Query(ctx, `SELECT d.id::text, d.group_id, d.group_ids, d.patch_policy_override, d.platform, d.kind, d.os_name, d.os_version, d.os_build,
		d.hostname, d.domain, d.domain_joined, d.ou, d.manufacturer, d.model, d.logged_in_user, d.agent_version, d.remote_ip, d.local_ips
		FROM devices d WHERE ($1 OR d.group_id = ANY($2)) AND ($3::text[] IS NULL OR d.id::text = ANY($3))
		ORDER BY lower(d.hostname), d.id`, sc.All, sc.groups(), ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []GroupFacts{}
	for rows.Next() {
		var g GroupFacts
		f := &g.Facts
		if err := rows.Scan(&g.ID, &g.GroupID, &g.GroupIDs, &g.PatchOverride, &f.Platform, &f.Kind, &f.OSName, &f.OSVersion, &f.OSBuild, &f.Hostname,
			&f.Domain, &f.DomainJoined, &f.OU, &f.Manufacturer, &f.Model, &f.LoggedInUser, &f.AgentVersion, &f.RemoteIP, &f.LocalIPs); err != nil {
			return nil, err
		}
		g.Hostname, g.OSName, g.OSBuild = f.Hostname, f.OSName, f.OSBuild
		g.IP = f.RemoteIP
		if len(f.LocalIPs) > 0 && f.LocalIPs[0] != "" {
			g.IP = f.LocalIPs[0]
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// Membership is the outcome of the rules for one device: the dynamic groups
// it matches and the patch policy those give it (nil: the static group's).
type Membership struct {
	DeviceID      string  `json:"id"`
	Dynamic       []int64 `json:"groups"`
	PatchOverride *int64  `json:"patch"`
}

// MembershipChange is a device whose group_ids or patch policy changed.
type MembershipChange struct {
	DeviceID string
	Hostname string
	Old, New []int64
}

// SetDynamicMemberships stores the dynamic memberships of devices:
// group_ids becomes the static group plus the given dynamic groups (sorted).
// Only rows that change are written; those are returned.
func (s *Store) SetDynamicMemberships(ctx context.Context, ms []Membership) ([]MembershipChange, error) {
	out := []MembershipChange{}
	if len(ms) == 0 {
		return out, nil
	}
	for i := range ms {
		if ms[i].Dynamic == nil {
			ms[i].Dynamic = []int64{}
		}
	}
	rows, err := s.pool.Query(ctx, `WITH x AS (
			SELECT * FROM jsonb_to_recordset($1::jsonb) AS x(id uuid, groups bigint[], patch bigint)
		), cur AS (
			SELECT d.id, d.hostname, ARRAY(SELECT v FROM unnest(d.group_ids) v ORDER BY v) AS old_ids, d.patch_policy_override AS old_patch,
				ARRAY(SELECT DISTINCT v FROM unnest(array_append(x.groups, d.group_id)) v ORDER BY v) AS new_ids, x.patch
			FROM devices d JOIN x ON x.id = d.id FOR UPDATE OF d
		), upd AS (
			UPDATE devices d SET group_ids = cur.new_ids, patch_policy_override = cur.patch FROM cur
			WHERE d.id = cur.id AND (cur.old_ids IS DISTINCT FROM cur.new_ids OR cur.old_patch IS DISTINCT FROM cur.patch)
			RETURNING d.id, cur.hostname, cur.old_ids, cur.new_ids
		)
		SELECT id::text, hostname, old_ids, new_ids FROM upd`, ms)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var c MembershipChange
		if err := rows.Scan(&c.DeviceID, &c.Hostname, &c.Old, &c.New); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// FacetValue is a value of a device property with the number of devices.
type FacetValue struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

// FacetOSValue is an OS build or version with its OS name.
type FacetOSValue struct {
	Value  string `json:"value"`
	OSName string `json:"osName"`
	Count  int    `json:"count"`
}

// DeviceFacets are the values the endpoint list can filter on.
type DeviceFacets struct {
	OSNames       []FacetValue   `json:"osNames"`
	OSBuilds      []FacetOSValue `json:"osBuilds"`
	OSVersions    []FacetOSValue `json:"osVersions"`
	Kinds         []FacetValue   `json:"kinds"`
	Manufacturers []FacetValue   `json:"manufacturers"`
	Models        []FacetValue   `json:"models"`
	Subnets       []FacetValue   `json:"subnets"` // local IPv4 /24 networks, top 50
}

const facetLimit = 200

// Facets counts the property values of the devices in a scope.
func (s *Store) Facets(ctx context.Context, sc Scope) (DeviceFacets, error) {
	f := DeviceFacets{}
	scope := " FROM devices d WHERE ($1 OR d.group_id = ANY($2)) "
	simple := func(col string) ([]FacetValue, error) {
		rows, err := s.pool.Query(ctx, "SELECT "+col+", count(*)::int"+scope+"AND "+col+" <> '' GROUP BY 1 ORDER BY 2 DESC, 1 LIMIT "+itoa(facetLimit),
			sc.All, sc.groups())
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []FacetValue{}
		for rows.Next() {
			var v FacetValue
			if err := rows.Scan(&v.Value, &v.Count); err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, rows.Err()
	}
	osValues := func(col string) ([]FacetOSValue, error) {
		rows, err := s.pool.Query(ctx, "SELECT "+col+", d.os_name, count(*)::int"+scope+"AND "+col+" <> '' GROUP BY 1, 2 ORDER BY 2, fw_version_key("+col+") DESC, 1 LIMIT "+itoa(facetLimit),
			sc.All, sc.groups())
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		out := []FacetOSValue{}
		for rows.Next() {
			var v FacetOSValue
			if err := rows.Scan(&v.Value, &v.OSName, &v.Count); err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, rows.Err()
	}
	var err error
	if f.OSNames, err = simple("d.os_name"); err != nil {
		return f, err
	}
	if f.OSBuilds, err = osValues("d.os_build"); err != nil {
		return f, err
	}
	if f.OSVersions, err = osValues("d.os_version"); err != nil {
		return f, err
	}
	if f.Kinds, err = simple("d.kind"); err != nil {
		return f, err
	}
	if f.Manufacturers, err = simple("d.manufacturer"); err != nil {
		return f, err
	}
	if f.Models, err = simple("d.model"); err != nil {
		return f, err
	}
	f.Subnets, err = s.subnetFacets(ctx, sc)
	return f, err
}

func (s *Store) subnetFacets(ctx context.Context, sc Scope) ([]FacetValue, error) {
	rows, err := s.pool.Query(ctx, `SELECT network(set_masklen(a, 24))::text, count(DISTINCT d.id)::int
		FROM devices d, unnest(d.local_ips) ip, fw_try_inet(ip) a
		WHERE ($1 OR d.group_id = ANY($2)) AND family(a) = 4 AND NOT a <<= '127.0.0.0/8' AND NOT a <<= '169.254.0.0/16'
		GROUP BY 1 ORDER BY 2 DESC, 1 LIMIT 50`, sc.All, sc.groups())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FacetValue{}
	for rows.Next() {
		var v FacetValue
		if err := rows.Scan(&v.Value, &v.Count); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// SameGroups reports whether two group id lists hold the same ids.
func SameGroups(a, b []int64) bool {
	x, y := slices.Clone(a), slices.Clone(b)
	slices.Sort(x)
	slices.Sort(y)
	return slices.Equal(slices.Compact(x), slices.Compact(y))
}

// GroupMemberIDs returns the devices that are in a group (static or
// dynamic member).
func (s *Store) GroupMemberIDs(ctx context.Context, groupID int64) ([]string, error) {
	rows, err := s.pool.Query(ctx, "SELECT id::text FROM devices WHERE group_ids @> ARRAY[$1::bigint] ORDER BY id", groupID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// CountGroupMembers counts the devices in a scope that are in any of the
// groups, and how many of those are not in selected.
func (s *Store) CountGroupMembers(ctx context.Context, sc Scope, groupIDs []int64, selected []string) (total, extra int, err error) {
	if selected == nil {
		selected = []string{}
	}
	err = s.pool.QueryRow(ctx, `SELECT count(*)::int, (count(*) FILTER (WHERE NOT d.id::text = ANY($4)))::int FROM devices d
		WHERE ($1 OR d.group_id = ANY($2)) AND d.group_ids && $3::bigint[]`, sc.All, sc.groups(), groupIDs, selected).Scan(&total, &extra)
	return total, extra, err
}
