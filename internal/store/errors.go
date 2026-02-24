package store

import "errors"

var (
	ErrNotFound     = errors.New("not found")
	ErrCodeConflict = errors.New("code conflict")
	ErrUserExists   = errors.New("user already exists")
	ErrUnauthorized = errors.New("unauthorized")
)
