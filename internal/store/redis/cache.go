package redis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	goredis "github.com/go-redis/redis/v8"
	"url-shortner/internal/models"
)

type Cache struct {
	client     *goredis.Client
	enabled    bool
	timeout    time.Duration
	defaultTTL time.Duration
	initErr    error
}

func NewCache(addr, password string, db int, timeout, defaultTTL time.Duration) (*Cache, error) {
	cache := &Cache{
		timeout:    timeout,
		defaultTTL: defaultTTL,
	}
	if addr == "" {
		cache.initErr = errors.New("redis addr is empty")
		return cache, cache.initErr
	}

	client := goredis.NewClient(&goredis.Options{
		Addr:     addr,
		Password: password,
		DB:       db,
	})

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	if err := client.Ping(ctx).Err(); err != nil {
		cache.client = client
		cache.initErr = err
		return cache, err
	}

	cache.client = client
	cache.enabled = true
	return cache, nil
}

func (c *Cache) Enabled() bool {
	return c != nil && c.enabled && c.client != nil
}

func (c *Cache) Ping(ctx context.Context) error {
	if c == nil {
		return errors.New("redis cache is nil")
	}
	if !c.Enabled() {
		if c.initErr != nil {
			return c.initErr
		}
		return errors.New("redis cache disabled")
	}

	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	return c.client.Ping(ctx).Err()
}

func (c *Cache) GetCode(ctx context.Context, code string) (*models.CachedLink, error) {
	if !c.Enabled() {
		return nil, nil
	}

	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	raw, err := c.client.Get(ctx, keyForCode(code)).Result()
	if err != nil {
		if errors.Is(err, goredis.Nil) {
			return nil, nil
		}
		return nil, fmt.Errorf("redis get code: %w", err)
	}

	var cached models.CachedLink
	if err := json.Unmarshal([]byte(raw), &cached); err != nil {
		return nil, fmt.Errorf("unmarshal cached link: %w", err)
	}
	return &cached, nil
}

func (c *Cache) SetCode(ctx context.Context, code string, value models.CachedLink, ttl time.Duration) error {
	if !c.Enabled() {
		return nil
	}
	if ttl <= 0 {
		ttl = c.defaultTTL
	}

	payload, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("marshal cached link: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	if err := c.client.Set(ctx, keyForCode(code), payload, ttl).Err(); err != nil {
		return fmt.Errorf("redis set code: %w", err)
	}
	return nil
}

func (c *Cache) DeleteCode(ctx context.Context, code string) error {
	if !c.Enabled() {
		return nil
	}

	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	if err := c.client.Del(ctx, keyForCode(code)).Err(); err != nil {
		return fmt.Errorf("redis delete code: %w", err)
	}
	return nil
}

func keyForCode(code string) string {
	return "link:code:" + code
}

func (c *Cache) Close() error {
	if c == nil || c.client == nil {
		return nil
	}
	return c.client.Close()
}
