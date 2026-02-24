# URL Shortener (Go + Postgres + Redis)

Production-oriented URL shortener service with PostgreSQL as source of truth and Redis as optional cache-aside acceleration for redirects.

## Features

- `POST /short/api/v1/auth/create` creates a user account (public).
- `POST /short/api/v1/auth/login` returns a JWT access token (public).
- `POST /short/api/v1/auth/logout` revokes the current JWT token (auth required).
- `POST /short/api/v1/shorten` creates short links.
- `GET /short/api/v1/info` lists links by `name` with pagination.
- `GET /short/api/v1/search` fuzzy-searches `description` using `pg_trgm` ranking.
- `GET /short/{code}` resolves redirects publicly, increments clicks, and records click events.
- `GET /short/healthz` checks service/postgres health and reports redis degradation.
- Startup schema management (extension, tables, indexes) embedded in code.
- Structured logging via Uber Zap with request id, status, and latency.
- APIs under `/short/api/v1` run on Gin with panic recovery middleware.

## Requirements

- Go 1.19+
- PostgreSQL 13+
- Redis 6+ (optional at runtime; service still runs if Redis is down)

## Configuration

Copy `.env.example` to `.env` and adjust values.

Required keys:

- `PORT`
- `BASE_URL`
- `POSTGRES_DSN`
- `REDIS_ADDR`
- `REDIS_PASSWORD`
- `REDIS_DB`
- `JWT_SECRET` (HMAC signing secret used to generate/verify JWTs)
- `JWT_TTL_MINUTES` (default 60 if missing or invalid)

## Build

```bash
go build -o urlshort ./cmd/server
```

## Run

```bash
./urlshort
```

On startup, the service:

- retries PostgreSQL connection with exponential backoff + jitter,
- fails fast if PostgreSQL cannot be reached,
- applies schema creation (`pg_trgm`, tables, indexes),
- pings Redis and disables cache if unavailable.

## API examples

### Health

```bash
curl -s http://localhost:8080/short/healthz
```

### Create user (public)

```bash
curl -s -X POST http://localhost:8080/short/api/v1/auth/create \
  -H 'Content-Type: application/json' \
  -d '{"email":"owner@example.com","password":"StrongPass123"}'
```

### Login (public)

```bash
curl -s -X POST http://localhost:8080/short/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"email":"owner@example.com","password":"StrongPass123"}'
```

### Logout (auth required)

```bash
curl -s -X POST http://localhost:8080/short/api/v1/auth/logout \
  -H "Authorization: Bearer $TOKEN"
```

### Create short link (auth required)

```bash
curl -s -X POST http://localhost:8080/short/api/v1/shorten \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{
    "long_url":"https://example.com/landing?utm_source=ads",
    "name":"campaign-alpha",
    "description":"ReferralLink:9CD12:Diwali:Shubh10",
    "expiry": 1893456000
  }'
```

### List links by name (auth required)

```bash
curl -s -H "Authorization: Bearer $TOKEN" \
  "http://localhost:8080/short/api/v1/info?name=campaign-alpha&page=1&page_size=20"
```

### Fuzzy search description (auth required)

```bash
curl -s -H "Authorization: Bearer $TOKEN" \
  "http://localhost:8080/short/api/v1/search?q=Shubh10&page=1&page_size=20"
```

### Redirect (public)

```bash
curl -i http://localhost:8080/short/abc123XY
```

## Response envelope

Success:

```json
{"data": {...}, "error": null}
```

Failure:

```json
{"data": null, "error": {"code": "...", "message": "...", "details": ...}}
```

## Project layout

```text
cmd/server/main.go
internal/config/
internal/logger/
internal/httpserver/
internal/handlers/
internal/service/
internal/store/postgres/
internal/store/redis/
internal/models/
internal/migrate/
README.md
.env.example
```
