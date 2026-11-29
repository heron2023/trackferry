package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

// ErrGroupNotFound is returned when a group id is not known.
var ErrGroupNotFound = errors.New("没有这个设备组")

// Group is a set of speakers driven as one playback target.
// Members are device IDs; the first one is not special, any member may start a song.
type Group struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Members   []string  `json:"members"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func scanGroup(r scanner) (Group, error) {
	var g Group
	var members, created, updated string
	if err := r.Scan(&g.ID, &g.Name, &members, &created, &updated); err != nil {
		return g, err
	}
	if err := json.Unmarshal([]byte(members), &g.Members); err != nil {
		return g, err
	}
	if g.Members == nil {
		g.Members = []string{}
	}
	g.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	g.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return g, nil
}

func encodeMembers(members []string) (string, error) {
	b, err := json.Marshal(members)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// validateMembers checks that every member can actually be taken over. A device may
// belong to only one group; that is enforced when groups are created or changed.
func (s *Store) validateMembers(ctx context.Context, tx *sql.Tx, members []string) error {
	if len(members) < 2 {
		return errors.New("一个设备组至少要两台音箱")
	}
	seen := map[string]bool{}
	for _, id := range members {
		if strings.TrimSpace(id) == "" || seen[id] {
			return errors.New("设备组成员不能重复")
		}
		seen[id] = true
		var mode string
		var in int
		err := tx.QueryRowContext(ctx, "SELECT mode, in_account FROM devices WHERE device_id = ?", id).Scan(&mode, &in)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("没有这台音箱：%s", id)
		}
		if err != nil {
			return err
		}
		if in != 1 {
			return fmt.Errorf("音箱 %s 已不在账号中", id)
		}
		if mode != ModeTakeover {
			return fmt.Errorf("音箱 %s 还没设为接管，不能加入设备组", id)
		}
	}
	return nil
}

// dropFromOtherGroups removes the given devices from every group except keepID.
func (s *Store) dropFromOtherGroups(ctx context.Context, tx *sql.Tx, members []string, keepID string) error {
	rows, err := tx.QueryContext(ctx, "SELECT id, members FROM device_groups WHERE id != ?", keepID)
	if err != nil {
		return err
	}
	type change struct {
		id      string
		members string
	}
	var changes []change
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			rows.Close()
			return err
		}
		var old []string
		if err := json.Unmarshal([]byte(raw), &old); err != nil {
			rows.Close()
			return err
		}
		kept := []string{}
		changed := false
		for _, m := range old {
			if slices.Contains(members, m) {
				changed = true
				continue
			}
			kept = append(kept, m)
		}
		if changed {
			if len(kept) == 1 { // one speaker left: no group any more
				if _, err := tx.ExecContext(ctx, "DELETE FROM device_groups WHERE id = ?", id); err != nil {
					rows.Close()
					return err
				}
			} else {
				v, err := encodeMembers(kept)
				if err != nil {
					rows.Close()
					return err
				}
				changes = append(changes, change{id, v})
			}
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, c := range changes {
		if _, err := tx.ExecContext(ctx, "UPDATE device_groups SET members = ?, updated_at = ? WHERE id = ?", c.members, ts(time.Now()), c.id); err != nil {
			return err
		}
	}
	return nil
}

// CreateGroup stores a new group. Members of an existing group are moved over.
func (s *Store) CreateGroup(ctx context.Context, name string, members []string) (Group, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return Group{}, errors.New("分组名称不能为空")
	}
	members = slices.Clone(members)
	for i := range members {
		members[i] = strings.TrimSpace(members[i])
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Group{}, err
	}
	defer tx.Rollback()
	if err := s.validateMembers(ctx, tx, members); err != nil {
		return Group{}, err
	}
	raw, err := encodeMembers(members)
	if err != nil {
		return Group{}, err
	}
	if err := s.dropFromOtherGroups(ctx, tx, members, ""); err != nil {
		return Group{}, err
	}
	now := time.Now()
	g := Group{ID: fmt.Sprintf("grp_%d", now.UnixNano()), Name: name, Members: members, CreatedAt: now, UpdatedAt: now}
	if _, err := tx.ExecContext(ctx, `INSERT INTO device_groups(id, name, members, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
		g.ID, g.Name, raw, ts(now), ts(now)); err != nil {
		return Group{}, err
	}
	return g, tx.Commit()
}

// UpdateGroup renames a group or replaces its members.
func (s *Store) UpdateGroup(ctx context.Context, id, name string, members []string) (Group, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Group{}, err
	}
	defer tx.Rollback()
	g, err := scanGroup(tx.QueryRowContext(ctx, "SELECT id, name, members, created_at, updated_at FROM device_groups WHERE id = ?", id))
	if errors.Is(err, sql.ErrNoRows) {
		return Group{}, ErrGroupNotFound
	}
	if err != nil {
		return Group{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return Group{}, errors.New("分组名称不能为空")
	}
	members = slices.Clone(members)
	for i := range members {
		members[i] = strings.TrimSpace(members[i])
	}
	if err := s.validateMembers(ctx, tx, members); err != nil {
		return Group{}, err
	}
	raw, err := encodeMembers(members)
	if err != nil {
		return Group{}, err
	}
	if err := s.dropFromOtherGroups(ctx, tx, members, id); err != nil {
		return Group{}, err
	}
	g.Name, g.Members, g.UpdatedAt = name, members, time.Now()
	if _, err := tx.ExecContext(ctx, "UPDATE device_groups SET name = ?, members = ?, updated_at = ? WHERE id = ?", g.Name, raw, ts(g.UpdatedAt), id); err != nil {
		return Group{}, err
	}
	return g, tx.Commit()
}

// DeleteGroup removes a group. Its speakers become independent again.
func (s *Store) DeleteGroup(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM device_groups WHERE id = ?", id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrGroupNotFound
	}
	return nil
}

// Groups lists all groups, newest name first.
func (s *Store) Groups(ctx context.Context) ([]Group, error) {
	rows, err := s.rd.QueryContext(ctx, "SELECT id, name, members, created_at, updated_at FROM device_groups ORDER BY name, id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Group{}
	for rows.Next() {
		g, err := scanGroup(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// GroupOf finds the group a speaker belongs to.
func (s *Store) GroupOf(ctx context.Context, deviceID string) (Group, bool) {
	g, err := scanGroup(s.rd.QueryRowContext(ctx, "SELECT id, name, members, created_at, updated_at FROM device_groups WHERE members LIKE ?", `%"`+deviceID+`"%`))
	if err != nil {
		return Group{}, false
	}
	return g, slices.Contains(g.Members, deviceID)
}
