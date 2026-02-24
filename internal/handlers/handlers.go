package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/mail"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"
	"url-shortner/internal/models"
	"url-shortner/internal/service"
	"url-shortner/internal/store"
)

const maxRequestBodyBytes = 1 << 20 // 1MB

const minPasswordLength = 8

type Handler struct {
	linkService *service.LinkService
	authService *service.AuthService
	logger      *zap.Logger
}

func NewHandler(linkSvc *service.LinkService, authSvc *service.AuthService, logger *zap.Logger) *Handler {
	return &Handler{linkService: linkSvc, authService: authSvc, logger: logger}
}

func (h *Handler) Healthz(w http.ResponseWriter, r *http.Request) {
	data, status := h.linkService.Health(r.Context())
	writeSuccess(w, status, data)
}

func (h *Handler) CreateUser(w http.ResponseWriter, r *http.Request) {
	var req models.CreateUserRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON payload", err.Error())
		return
	}

	email, err := normalizeEmail(req.Email)
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "email must be valid", err.Error())
		return
	}
	if len(req.Password) < minPasswordLength {
		writeError(w, http.StatusBadRequest, "validation_error", "password must be at least 8 characters", nil)
		return
	}

	user, err := h.authService.Register(r.Context(), email, req.Password)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrUserExists):
			writeError(w, http.StatusConflict, "conflict", "user already exists", nil)
		default:
			h.logger.Error("failed to create user", zap.Error(err), zap.String("email", email))
			writeError(w, http.StatusInternalServerError, "internal_error", "failed to create user", nil)
		}
		return
	}

	writeSuccess(w, http.StatusCreated, user)
}

func (h *Handler) Login(w http.ResponseWriter, r *http.Request) {
	var req models.LoginRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON payload", err.Error())
		return
	}

	email, err := normalizeEmail(req.Email)
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "email must be valid", err.Error())
		return
	}
	if strings.TrimSpace(req.Password) == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "password is required", nil)
		return
	}

	result, err := h.authService.Login(r.Context(), email, req.Password)
	if err != nil {
		switch {
		case errors.Is(err, store.ErrUnauthorized):
			writeError(w, http.StatusUnauthorized, "unauthorized", "invalid credentials", nil)
		default:
			h.logger.Error("failed to login", zap.Error(err), zap.String("email", email))
			writeError(w, http.StatusInternalServerError, "internal_error", "failed to login", nil)
		}
		return
	}

	writeSuccess(w, http.StatusOK, result)
}

func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	token, err := extractBearerTokenFromHeader(r.Header.Get("Authorization"))
	if err != nil {
		writeError(w, http.StatusUnauthorized, "unauthorized", "missing or invalid bearer token", nil)
		return
	}

	if err := h.authService.Logout(r.Context(), token); err != nil {
		switch {
		case errors.Is(err, store.ErrUnauthorized):
			writeError(w, http.StatusUnauthorized, "unauthorized", "invalid token", nil)
		default:
			h.logger.Error("failed to logout", zap.Error(err))
			writeError(w, http.StatusInternalServerError, "internal_error", "failed to logout", nil)
		}
		return
	}

	writeSuccess(w, http.StatusOK, map[string]string{"message": "logged out"})
}

func (h *Handler) Shorten(w http.ResponseWriter, r *http.Request) {
	var req models.ShortenRequest
	if err := decodeJSONBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "invalid JSON payload", err.Error())
		return
	}

	req.Name = strings.TrimSpace(req.Name)
	req.LongURL = strings.TrimSpace(req.LongURL)
	req.Description = strings.TrimSpace(req.Description)

	if req.Name == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "name is required", nil)
		return
	}
	if err := validateLongURL(req.LongURL); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "long_url must be a valid http/https URL", err.Error())
		return
	}
	if req.Expiry < 0 {
		writeError(w, http.StatusBadRequest, "validation_error", "expiry must be >= 0", nil)
		return
	}
	if req.Expiry > 0 && req.Expiry <= time.Now().UTC().Unix() {
		writeError(w, http.StatusBadRequest, "validation_error", "expiry must be in the future", nil)
		return
	}

	link, err := h.linkService.CreateShortLink(r.Context(), service.CreateLinkParams{
		Name:        req.Name,
		LongURL:     req.LongURL,
		Description: req.Description,
		ExpiryUnix:  req.Expiry,
	})
	if err != nil {
		h.logger.Error("failed to create short link", zap.Error(err), zap.String("name", req.Name))
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to create short link", nil)
		return
	}

	writeSuccess(w, http.StatusCreated, link)
}

func (h *Handler) Info(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if name == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "name is required", nil)
		return
	}

	page, pageSize, err := parsePagination(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "invalid pagination", err.Error())
		return
	}

	result, err := h.linkService.GetByName(r.Context(), name, page, pageSize)
	if err != nil {
		h.logger.Error("failed to fetch links by name", zap.Error(err), zap.String("name", name))
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to fetch links", nil)
		return
	}

	writeSuccess(w, http.StatusOK, result)
}

func (h *Handler) Search(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "q is required", nil)
		return
	}

	page, pageSize, err := parsePagination(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "invalid pagination", err.Error())
		return
	}

	result, err := h.linkService.SearchByDescription(r.Context(), q, page, pageSize)
	if err != nil {
		h.logger.Error("failed to search links", zap.Error(err), zap.String("query", q))
		writeError(w, http.StatusInternalServerError, "internal_error", "failed to search links", nil)
		return
	}

	writeSuccess(w, http.StatusOK, result)
}

func (h *Handler) Redirect(w http.ResponseWriter, r *http.Request) {
	code := strings.TrimSpace(chi.URLParam(r, "code"))
	if code == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "code is required", nil)
		return
	}

	destination, err := h.linkService.ResolveAndRegisterClick(r.Context(), code, service.ClickMeta{
		IP:        extractIP(r),
		UserAgent: r.UserAgent(),
		Referrer:  r.Referer(),
	})
	if err != nil {
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, "not_found", "short code not found", nil)
		case errors.Is(err, service.ErrExpired):
			writeError(w, http.StatusGone, "expired", "short code expired", nil)
		default:
			h.logger.Error("failed to resolve short code", zap.Error(err), zap.String("code", code))
			writeError(w, http.StatusInternalServerError, "internal_error", "failed to resolve short code", nil)
		}
		return
	}

	http.Redirect(w, r, destination, http.StatusFound)
}

func parsePagination(r *http.Request) (int, int, error) {
	page := 1
	pageSize := 20

	if rawPage := strings.TrimSpace(r.URL.Query().Get("page")); rawPage != "" {
		parsedPage, err := strconv.Atoi(rawPage)
		if err != nil || parsedPage < 1 {
			return 0, 0, fmt.Errorf("page must be an integer >= 1")
		}
		page = parsedPage
	}

	if rawPageSize := strings.TrimSpace(r.URL.Query().Get("page_size")); rawPageSize != "" {
		parsedPageSize, err := strconv.Atoi(rawPageSize)
		if err != nil || parsedPageSize < 1 {
			return 0, 0, fmt.Errorf("page_size must be an integer >= 1")
		}
		if parsedPageSize > 200 {
			parsedPageSize = 200
		}
		pageSize = parsedPageSize
	}

	return page, pageSize, nil
}

func validateLongURL(raw string) error {
	parsed, err := url.ParseRequestURI(raw)
	if err != nil {
		return err
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return errors.New("unsupported scheme")
	}
	if parsed.Host == "" {
		return errors.New("missing host")
	}
	return nil
}

func normalizeEmail(raw string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(raw))
	if normalized == "" {
		return "", errors.New("email is required")
	}
	addr, err := mail.ParseAddress(normalized)
	if err != nil {
		return "", err
	}
	if addr.Address == "" {
		return "", errors.New("invalid email")
	}
	return addr.Address, nil
}

func decodeJSONBody(r *http.Request, dst any) error {
	defer r.Body.Close()

	decoder := json.NewDecoder(io.LimitReader(r.Body, maxRequestBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		return err
	}

	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return errors.New("payload must contain a single JSON object")
	}
	return nil
}

func extractIP(r *http.Request) *netip.Addr {
	candidate := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-For"), ",")[0])
	if candidate == "" {
		candidate = strings.TrimSpace(r.Header.Get("X-Real-IP"))
	}
	if candidate == "" {
		host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
		if err == nil {
			candidate = host
		} else {
			candidate = strings.TrimSpace(r.RemoteAddr)
		}
	}

	if candidate == "" {
		return nil
	}

	ip, err := netip.ParseAddr(candidate)
	if err != nil {
		return nil
	}
	return &ip
}

func extractBearerTokenFromHeader(authHeader string) (string, error) {
	if strings.TrimSpace(authHeader) == "" {
		return "", errors.New("authorization header is empty")
	}
	parts := strings.SplitN(strings.TrimSpace(authHeader), " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || strings.TrimSpace(parts[1]) == "" {
		return "", errors.New("invalid authorization header")
	}
	return strings.TrimSpace(parts[1]), nil
}
