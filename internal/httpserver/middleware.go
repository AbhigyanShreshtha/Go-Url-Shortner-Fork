package httpserver

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"url-shortner/internal/models"
	"url-shortner/internal/service"
	"url-shortner/internal/store"
)

type contextKey string

const requestIDKey contextKey = "request_id"

type statusResponseWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusResponseWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestID := r.Header.Get("X-Request-ID")
		if requestID == "" {
			requestID = newRequestID()
		}

		ctx := context.WithValue(r.Context(), requestIDKey, requestID)
		w.Header().Set("X-Request-ID", requestID)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func Recoverer(logger *zap.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if rec := recover(); rec != nil {
					logger.Error("panic recovered", zap.Any("panic", rec), zap.String("request_id", RequestIDFromContext(r.Context())))
					writeInternalError(w)
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

func AccessLog(logger *zap.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			srw := &statusResponseWriter{ResponseWriter: w, status: http.StatusOK}

			next.ServeHTTP(srw, r)

			logger.Info("http request",
				zap.String("request_id", RequestIDFromContext(r.Context())),
				zap.String("method", r.Method),
				zap.String("path", r.URL.Path),
				zap.Int("status", srw.status),
				zap.Duration("latency", time.Since(start)),
				zap.String("remote_addr", r.RemoteAddr),
			)
		})
	}
}

func GinPanicRecovery(logger *zap.Logger) gin.HandlerFunc {
	return gin.CustomRecovery(func(c *gin.Context, recovered any) {
		logger.Error(
			"gin panic recovered",
			zap.Any("panic", recovered),
			zap.String("request_id", RequestIDFromContext(c.Request.Context())),
		)
		c.AbortWithStatusJSON(http.StatusInternalServerError, models.APIResponse{
			Data: nil,
			Error: &models.APIError{
				Code:    "internal_error",
				Message: "internal server error",
			},
		})
	})
}

func JWTAuth(authService *service.AuthService, logger *zap.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			tokenString, err := extractBearerToken(r.Header.Get("Authorization"))
			if err != nil {
				writeUnauthorized(w, "missing or invalid bearer token")
				return
			}

			_, err = authService.ValidateToken(r.Context(), tokenString)
			if err != nil {
				if !errors.Is(err, store.ErrUnauthorized) {
					logger.Error("token validation failed", zap.Error(err), zap.String("request_id", RequestIDFromContext(r.Context())))
					writeInternalError(w)
					return
				}
				writeUnauthorized(w, "invalid or expired token")
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

func GinJWTAuth(authService *service.AuthService, logger *zap.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		tokenString, err := extractBearerToken(c.GetHeader("Authorization"))
		if err != nil {
			c.AbortWithStatusJSON(http.StatusUnauthorized, models.APIResponse{
				Data: nil,
				Error: &models.APIError{
					Code:    "unauthorized",
					Message: "missing or invalid bearer token",
				},
			})
			return
		}

		_, err = authService.ValidateToken(c.Request.Context(), tokenString)
		if err != nil {
			if !errors.Is(err, store.ErrUnauthorized) {
				logger.Error("token validation failed", zap.Error(err), zap.String("request_id", RequestIDFromContext(c.Request.Context())))
				c.AbortWithStatusJSON(http.StatusInternalServerError, models.APIResponse{
					Data: nil,
					Error: &models.APIError{
						Code:    "internal_error",
						Message: "internal server error",
					},
				})
				return
			}

			c.AbortWithStatusJSON(http.StatusUnauthorized, models.APIResponse{
				Data: nil,
				Error: &models.APIError{
					Code:    "unauthorized",
					Message: "invalid or expired token",
				},
			})
			return
		}

		c.Next()
	}
}

func RequestIDFromContext(ctx context.Context) string {
	if value, ok := ctx.Value(requestIDKey).(string); ok {
		return value
	}
	return ""
}

func newRequestID() string {
	buf := make([]byte, 12)
	if _, err := rand.Read(buf); err != nil {
		return time.Now().UTC().Format("20060102150405.000000000")
	}
	return hex.EncodeToString(buf)
}

func writeInternalError(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusInternalServerError)
	_ = json.NewEncoder(w).Encode(models.APIResponse{
		Data: nil,
		Error: &models.APIError{
			Code:    "internal_error",
			Message: "internal server error",
		},
	})
}

func writeUnauthorized(w http.ResponseWriter, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(models.APIResponse{
		Data: nil,
		Error: &models.APIError{
			Code:    "unauthorized",
			Message: message,
		},
	})
}

func extractBearerToken(authHeader string) (string, error) {
	if strings.TrimSpace(authHeader) == "" {
		return "", errors.New("authorization header is empty")
	}
	parts := strings.SplitN(strings.TrimSpace(authHeader), " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || strings.TrimSpace(parts[1]) == "" {
		return "", errors.New("invalid authorization header")
	}
	return strings.TrimSpace(parts[1]), nil
}
