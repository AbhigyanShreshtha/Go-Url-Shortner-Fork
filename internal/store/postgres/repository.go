package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"github.com/lib/pq"
	"url-shortner/internal/models"
	"url-shortner/internal/store"
)

type Repository struct {
	db      *sql.DB
	timeout time.Duration
}

type CreateLinkInput struct {
	Name        string
	Code        string
	LongURL     string
	ShortURL    string
	Description *string
	Expiry      *time.Time
}

type ClickEvent struct {
	LinkID    int64
	IP        *netip.Addr
	UserAgent string
	Referrer  string
}

func NewRepository(db *sql.DB, timeout time.Duration) *Repository {
	return &Repository{db: db, timeout: timeout}
}

func (r *Repository) Ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	return r.db.PingContext(ctx)
}

func (r *Repository) CreateLink(ctx context.Context, in CreateLinkInput) (*models.Link, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	query := `
		INSERT INTO links (name, code, long_url, short_url, description, expiry)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, name, code, long_url, short_url, description, clicks, expiry, created_at, updated_at
	`

	var link models.Link
	var description sql.NullString
	var expiry sql.NullTime

	err := r.db.QueryRowContext(
		ctx,
		query,
		in.Name,
		in.Code,
		in.LongURL,
		in.ShortURL,
		in.Description,
		in.Expiry,
	).Scan(
		&link.ID,
		&link.Name,
		&link.Code,
		&link.LongURL,
		&link.ShortURL,
		&description,
		&link.Clicks,
		&expiry,
		&link.CreatedAt,
		&link.UpdatedAt,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return nil, store.ErrCodeConflict
		}
		return nil, fmt.Errorf("insert link: %w", err)
	}

	if description.Valid {
		link.Description = &description.String
	}
	if expiry.Valid {
		link.Expiry = &expiry.Time
	}

	return &link, nil
}

func (r *Repository) GetLinkByCode(ctx context.Context, code string) (*models.Link, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	query := `
		SELECT id, name, code, long_url, short_url, description, clicks, expiry, created_at, updated_at
		FROM links
		WHERE code = $1
	`

	var link models.Link
	var description sql.NullString
	var expiry sql.NullTime
	if err := r.db.QueryRowContext(ctx, query, code).Scan(
		&link.ID,
		&link.Name,
		&link.Code,
		&link.LongURL,
		&link.ShortURL,
		&description,
		&link.Clicks,
		&expiry,
		&link.CreatedAt,
		&link.UpdatedAt,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, store.ErrNotFound
		}
		return nil, fmt.Errorf("get link by code: %w", err)
	}

	if description.Valid {
		link.Description = &description.String
	}
	if expiry.Valid {
		link.Expiry = &expiry.Time
	}

	return &link, nil
}

func (r *Repository) GetLinksByName(ctx context.Context, name string, limit, offset int) ([]models.Link, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	query := `
		SELECT id, name, code, long_url, short_url, description, clicks, expiry, created_at, updated_at
		FROM links
		WHERE name = $1
		ORDER BY created_at DESC, id DESC
		LIMIT $2 OFFSET $3
	`

	rows, err := r.db.QueryContext(ctx, query, name, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("get links by name: %w", err)
	}
	defer rows.Close()

	links := make([]models.Link, 0, limit)
	for rows.Next() {
		link, scanErr := scanLink(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		links = append(links, link)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate links by name rows: %w", err)
	}

	return links, nil
}

func (r *Repository) CountLinksByName(ctx context.Context, name string) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	query := `SELECT COUNT(*) FROM links WHERE name = $1`
	var total int64
	if err := r.db.QueryRowContext(ctx, query, name).Scan(&total); err != nil {
		return 0, fmt.Errorf("count links by name: %w", err)
	}
	return total, nil
}

func (r *Repository) SearchLinksByDescription(ctx context.Context, q string, limit, offset int) ([]models.Link, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	query := `
		SELECT
			id,
			name,
			code,
			long_url,
			short_url,
			description,
			clicks,
			expiry,
			created_at,
			updated_at,
			GREATEST(similarity(COALESCE(description, ''), $1), word_similarity($1, COALESCE(description, ''))) AS score
		FROM links
		WHERE COALESCE(description, '') % $1 OR COALESCE(description, '') ILIKE '%' || $1 || '%'
		ORDER BY score DESC, created_at DESC, id DESC
		LIMIT $2 OFFSET $3
	`

	rows, err := r.db.QueryContext(ctx, query, q, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("search links by description: %w", err)
	}
	defer rows.Close()

	links := make([]models.Link, 0, limit)
	for rows.Next() {
		var link models.Link
		var description sql.NullString
		var expiry sql.NullTime
		var score sql.NullFloat64

		if err := rows.Scan(
			&link.ID,
			&link.Name,
			&link.Code,
			&link.LongURL,
			&link.ShortURL,
			&description,
			&link.Clicks,
			&expiry,
			&link.CreatedAt,
			&link.UpdatedAt,
			&score,
		); err != nil {
			return nil, fmt.Errorf("scan search link: %w", err)
		}

		if description.Valid {
			link.Description = &description.String
		}
		if expiry.Valid {
			link.Expiry = &expiry.Time
		}
		if score.Valid {
			link.Score = &score.Float64
		}

		links = append(links, link)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate search rows: %w", err)
	}

	return links, nil
}

func (r *Repository) CountSearchLinksByDescription(ctx context.Context, q string) (int64, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	query := `
		SELECT COUNT(*)
		FROM links
		WHERE COALESCE(description, '') % $1 OR COALESCE(description, '') ILIKE '%' || $1 || '%'
	`
	var total int64
	if err := r.db.QueryRowContext(ctx, query, q).Scan(&total); err != nil {
		return 0, fmt.Errorf("count search links: %w", err)
	}
	return total, nil
}

func (r *Repository) IncrementClicks(ctx context.Context, linkID int64) error {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	query := `UPDATE links SET clicks = clicks + 1, updated_at = now() WHERE id = $1`
	result, err := r.db.ExecContext(ctx, query, linkID)
	if err != nil {
		return fmt.Errorf("increment clicks: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("rows affected increment clicks: %w", err)
	}
	if rows == 0 {
		return store.ErrNotFound
	}
	return nil
}

func (r *Repository) InsertClickEvent(ctx context.Context, event ClickEvent) error {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	var ip any
	if event.IP != nil {
		ip = event.IP.String()
	}

	query := `
		INSERT INTO click_events (link_id, ip, user_agent, referrer)
		VALUES ($1, $2, $3, $4)
	`
	if _, err := r.db.ExecContext(ctx, query, event.LinkID, ip, event.UserAgent, event.Referrer); err != nil {
		return fmt.Errorf("insert click event: %w", err)
	}
	return nil
}

func scanLink(rows *sql.Rows) (models.Link, error) {
	var link models.Link
	var description sql.NullString
	var expiry sql.NullTime
	if err := rows.Scan(
		&link.ID,
		&link.Name,
		&link.Code,
		&link.LongURL,
		&link.ShortURL,
		&description,
		&link.Clicks,
		&expiry,
		&link.CreatedAt,
		&link.UpdatedAt,
	); err != nil {
		return models.Link{}, fmt.Errorf("scan link: %w", err)
	}
	if description.Valid {
		link.Description = &description.String
	}
	if expiry.Valid {
		link.Expiry = &expiry.Time
	}
	return link, nil
}

func isUniqueViolation(err error) bool {
	var pgErr *pq.Error
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505"
	}
	return false
}
