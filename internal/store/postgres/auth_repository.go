package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"url-shortner/internal/models"
	"url-shortner/internal/store"
)

func (r *Repository) CreateUser(ctx context.Context, email, passwordHash string) (*models.User, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	query := `
		INSERT INTO users_login (email, password_hash)
		VALUES ($1, $2)
		RETURNING id, email, created_at, updated_at
	`

	var user models.User
	if err := r.db.QueryRowContext(ctx, query, email, passwordHash).Scan(
		&user.ID,
		&user.Email,
		&user.CreatedAt,
		&user.UpdatedAt,
	); err != nil {
		if isUniqueViolation(err) {
			return nil, store.ErrUserExists
		}
		return nil, fmt.Errorf("create user: %w", err)
	}

	return &user, nil
}

func (r *Repository) GetUserByEmail(ctx context.Context, email string) (*models.UserWithPassword, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	query := `
		SELECT id, email, password_hash, created_at, updated_at
		FROM users_login
		WHERE email = $1
	`

	var user models.UserWithPassword
	if err := r.db.QueryRowContext(ctx, query, email).Scan(
		&user.ID,
		&user.Email,
		&user.PasswordHash,
		&user.CreatedAt,
		&user.UpdatedAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, store.ErrNotFound
		}
		return nil, fmt.Errorf("get user by email: %w", err)
	}

	return &user, nil
}

func (r *Repository) InsertAuthToken(ctx context.Context, userID int64, jti string, expiresAt time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	query := `
		INSERT INTO auth_tokens (jti, user_id, expires_at)
		VALUES ($1, $2, $3)
	`
	if _, err := r.db.ExecContext(ctx, query, jti, userID, expiresAt.UTC()); err != nil {
		return fmt.Errorf("insert auth token: %w", err)
	}
	return nil
}

func (r *Repository) IsAuthTokenActive(ctx context.Context, jti string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	query := `
		SELECT expires_at, revoked_at
		FROM auth_tokens
		WHERE jti = $1
	`

	var expiresAt time.Time
	var revokedAt sql.NullTime
	if err := r.db.QueryRowContext(ctx, query, jti).Scan(&expiresAt, &revokedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, fmt.Errorf("check auth token active: %w", err)
	}

	if revokedAt.Valid {
		return false, nil
	}
	if !time.Now().UTC().Before(expiresAt.UTC()) {
		return false, nil
	}
	return true, nil
}

func (r *Repository) RevokeAuthToken(ctx context.Context, jti string) error {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	query := `
		UPDATE auth_tokens
		SET revoked_at = COALESCE(revoked_at, now())
		WHERE jti = $1
	`
	result, err := r.db.ExecContext(ctx, query, jti)
	if err != nil {
		return fmt.Errorf("revoke auth token: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected revoke auth token: %w", err)
	}
	if rows == 0 {
		return store.ErrNotFound
	}
	return nil
}
