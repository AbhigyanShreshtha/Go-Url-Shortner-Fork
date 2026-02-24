package service

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/netip"
	"time"

	"go.uber.org/zap"
	"url-shortner/internal/models"
	"url-shortner/internal/store"
	"url-shortner/internal/store/postgres"
	rediscache "url-shortner/internal/store/redis"
)

const (
	defaultCodeLength = 8
	maxCodeRetries    = 8
	shortBasePrefix   = "/short"
)

var ErrExpired = errors.New("link expired")

type CreateLinkParams struct {
	Name        string
	LongURL     string
	Description string
	ExpiryUnix  int64
}

type ClickMeta struct {
	IP        *netip.Addr
	UserAgent string
	Referrer  string
}

type LinkService struct {
	repo            *postgres.Repository
	cache           *rediscache.Cache
	logger          *zap.Logger
	baseURL         string
	cacheDefaultTTL time.Duration
}

func NewLinkService(repo *postgres.Repository, cache *rediscache.Cache, logger *zap.Logger, baseURL string, cacheDefaultTTL time.Duration) *LinkService {
	return &LinkService{
		repo:            repo,
		cache:           cache,
		logger:          logger,
		baseURL:         baseURL,
		cacheDefaultTTL: cacheDefaultTTL,
	}
}

func (s *LinkService) CreateShortLink(ctx context.Context, params CreateLinkParams) (*models.Link, error) {
	var expiry *time.Time
	if params.ExpiryUnix > 0 {
		t := time.Unix(params.ExpiryUnix, 0).UTC()
		expiry = &t
	}

	var description *string
	if params.Description != "" {
		description = &params.Description
	}

	for attempt := 0; attempt < maxCodeRetries; attempt++ {
		code, err := generateCode(defaultCodeLength)
		if err != nil {
			return nil, fmt.Errorf("generate short code: %w", err)
		}

		link, err := s.repo.CreateLink(ctx, postgres.CreateLinkInput{
			Name:        params.Name,
			Code:        code,
			LongURL:     params.LongURL,
			ShortURL:    s.baseURL + shortBasePrefix + "/" + code,
			Description: description,
			Expiry:      expiry,
		})
		if err == nil {
			return link, nil
		}
		if errors.Is(err, store.ErrCodeConflict) {
			continue
		}
		return nil, err
	}

	return nil, errors.New("could not allocate unique short code after retries")
}

func (s *LinkService) GetByName(ctx context.Context, name string, page, pageSize int) (models.PaginatedLinks, error) {
	offset := (page - 1) * pageSize

	links, err := s.repo.GetLinksByName(ctx, name, pageSize, offset)
	if err != nil {
		return models.PaginatedLinks{}, err
	}
	total, err := s.repo.CountLinksByName(ctx, name)
	if err != nil {
		return models.PaginatedLinks{}, err
	}

	return models.PaginatedLinks{
		Page:     page,
		PageSize: pageSize,
		Total:    total,
		Items:    links,
	}, nil
}

func (s *LinkService) SearchByDescription(ctx context.Context, q string, page, pageSize int) (models.PaginatedLinks, error) {
	offset := (page - 1) * pageSize

	links, err := s.repo.SearchLinksByDescription(ctx, q, pageSize, offset)
	if err != nil {
		return models.PaginatedLinks{}, err
	}
	total, err := s.repo.CountSearchLinksByDescription(ctx, q)
	if err != nil {
		return models.PaginatedLinks{}, err
	}

	return models.PaginatedLinks{
		Page:     page,
		PageSize: pageSize,
		Total:    total,
		Items:    links,
	}, nil
}

func (s *LinkService) ResolveAndRegisterClick(ctx context.Context, code string, meta ClickMeta) (string, error) {
	now := time.Now().UTC()

	link, err := s.resolveByCode(ctx, code, now)
	if err != nil {
		return "", err
	}

	if err := s.repo.IncrementClicks(ctx, link.ID); err != nil {
		s.logger.Error("failed to increment click counter", zap.Error(err), zap.Int64("link_id", link.ID), zap.String("code", code))
	}

	if err := s.repo.InsertClickEvent(ctx, postgres.ClickEvent{
		LinkID:    link.ID,
		IP:        meta.IP,
		UserAgent: meta.UserAgent,
		Referrer:  meta.Referrer,
	}); err != nil {
		s.logger.Error("failed to insert click event", zap.Error(err), zap.Int64("link_id", link.ID), zap.String("code", code))
	}

	return link.LongURL, nil
}

func (s *LinkService) Health(ctx context.Context) (models.HealthData, int) {
	data := models.HealthData{Status: "ok", Postgres: "up", Redis: "up"}

	if err := s.repo.Ping(ctx); err != nil {
		data.Status = "down"
		data.Postgres = "down"
		data.Redis = "degraded"
		return data, 503
	}

	if s.cache == nil {
		data.Status = "degraded"
		data.Redis = "down"
		return data, 200
	}

	if err := s.cache.Ping(ctx); err != nil {
		data.Status = "degraded"
		data.Redis = "down"
		return data, 200
	}

	return data, 200
}

func (s *LinkService) resolveByCode(ctx context.Context, code string, now time.Time) (*models.Link, error) {
	if s.cache != nil && s.cache.Enabled() {
		cached, err := s.cache.GetCode(ctx, code)
		if err != nil {
			s.logger.Warn("redis lookup failed", zap.Error(err), zap.String("code", code))
		} else if cached != nil {
			if cached.ExpiryUnix > 0 && now.Unix() >= cached.ExpiryUnix {
				if delErr := s.cache.DeleteCode(ctx, code); delErr != nil {
					s.logger.Warn("redis delete expired key failed", zap.Error(delErr), zap.String("code", code))
				}
				return nil, ErrExpired
			}
			link := &models.Link{ID: cached.LinkID, Code: code, LongURL: cached.LongURL}
			if cached.ExpiryUnix > 0 {
				exp := time.Unix(cached.ExpiryUnix, 0).UTC()
				link.Expiry = &exp
			}
			return link, nil
		}
	}

	link, err := s.repo.GetLinkByCode(ctx, code)
	if err != nil {
		return nil, err
	}

	if link.Expiry != nil && !now.Before(*link.Expiry) {
		if s.cache != nil && s.cache.Enabled() {
			if delErr := s.cache.DeleteCode(ctx, code); delErr != nil {
				s.logger.Warn("redis delete expired key failed", zap.Error(delErr), zap.String("code", code))
			}
		}
		return nil, ErrExpired
	}

	if s.cache != nil && s.cache.Enabled() {
		expiryUnix := int64(0)
		if link.Expiry != nil {
			expiryUnix = link.Expiry.Unix()
		}
		cachePayload := models.CachedLink{
			LinkID:     link.ID,
			LongURL:    link.LongURL,
			ExpiryUnix: expiryUnix,
		}
		if err := s.cache.SetCode(ctx, code, cachePayload, s.computeCacheTTL(link.Expiry)); err != nil {
			s.logger.Warn("redis set failed", zap.Error(err), zap.String("code", code))
		}
	}

	return link, nil
}

func (s *LinkService) computeCacheTTL(expiry *time.Time) time.Duration {
	if expiry == nil {
		return s.cacheDefaultTTL
	}

	remaining := time.Until(*expiry)
	if remaining <= 0 {
		return 0
	}
	if remaining < s.cacheDefaultTTL {
		return remaining
	}
	return s.cacheDefaultTTL
}

func generateCode(length int) (string, error) {
	const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
	if length <= 0 {
		return "", errors.New("invalid code length")
	}

	randomBytes := make([]byte, length)
	if _, err := rand.Read(randomBytes); err != nil {
		return "", err
	}

	code := make([]byte, length)
	for i := range randomBytes {
		code[i] = alphabet[int(randomBytes[i])%len(alphabet)]
	}
	return string(code), nil
}
