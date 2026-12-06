package store

import (
	"context"
	"database/sql"
	"errors"
)

const dashboardUsersSchema = `
CREATE TABLE IF NOT EXISTS dashboard_users (
	username TEXT PRIMARY KEY,
	password_hash TEXT NOT NULL,
	role TEXT NOT NULL CHECK (role IN ('admin','consultant','viewer')),
	active BOOLEAN NOT NULL DEFAULT TRUE
)`

type DashboardUser struct {
	Username string `json:"username"`
	Role     string `json:"role"`
	Active   bool   `json:"active"`
}

func (s *Store) DashboardUser(ctx context.Context, username string) (DashboardUser, string, error) {
	var user DashboardUser
	var hash string
	err := s.db.QueryRowContext(ctx, `SELECT username, role, active, password_hash FROM dashboard_users WHERE username=$1`, username).
		Scan(&user.Username, &user.Role, &user.Active, &hash)
	return user, hash, err
}

func (s *Store) DashboardUsers(ctx context.Context) ([]DashboardUser, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT username, role, active FROM dashboard_users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	users := []DashboardUser{}
	for rows.Next() {
		var user DashboardUser
		if err := rows.Scan(&user.Username, &user.Role, &user.Active); err != nil {
			return nil, err
		}
		users = append(users, user)
	}
	return users, rows.Err()
}

func (s *Store) AddDashboardUser(ctx context.Context, username, hash, role string) (bool, error) {
	result, err := s.db.ExecContext(ctx, `INSERT INTO dashboard_users(username,password_hash,role) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, username, hash, role)
	if err != nil {
		return false, err
	}
	count, err := result.RowsAffected()
	return count == 1, err
}

func (s *Store) UpdateDashboardUser(ctx context.Context, user DashboardUser) error {
	err := s.db.QueryRowContext(ctx, `UPDATE dashboard_users SET role=$2, active=$3 WHERE username=$1 RETURNING username`,
		user.Username, user.Role, user.Active).Scan(&user.Username)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}
