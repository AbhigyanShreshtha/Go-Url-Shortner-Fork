package models

import "time"

// Link is the persisted URL mapping.
type Link struct {
	ID          int64      `json:"id"`
	Name        string     `json:"name"`
	Code        string     `json:"code"`
	LongURL     string     `json:"long_url"`
	ShortURL    string     `json:"short_url"`
	Description *string    `json:"description,omitempty"`
	Clicks      int64      `json:"clicks"`
	Expiry      *time.Time `json:"expiry,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	Score       *float64   `json:"score,omitempty"`
}

type ShortenRequest struct {
	LongURL     string `json:"long_url"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Expiry      int64  `json:"expiry,omitempty"`
}

type PaginatedLinks struct {
	Page     int    `json:"page"`
	PageSize int    `json:"page_size"`
	Total    int64  `json:"total"`
	Items    []Link `json:"items"`
}

type CachedLink struct {
	LinkID     int64  `json:"link_id"`
	LongURL    string `json:"long_url"`
	ExpiryUnix int64  `json:"expiry_unix"`
}

type HealthData struct {
	Status   string `json:"status"`
	Postgres string `json:"postgres"`
	Redis    string `json:"redis"`
}
