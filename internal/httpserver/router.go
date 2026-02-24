package httpserver

import (
	"encoding/json"
	"net/http"

	"url-shortner/internal/handlers"
	"url-shortner/internal/models"
	"url-shortner/internal/service"

	"github.com/gin-gonic/gin"
	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"
)

const (
	shortBasePrefix = "/short"
	apiV1Prefix     = shortBasePrefix + "/api/v1"
)

func NewRouter(
	h *handlers.Handler,
	loggerMiddleware func(http.Handler) http.Handler,
	recoverMiddleware func(http.Handler) http.Handler,
	authService *service.AuthService,
	logger *zap.Logger,
) http.Handler {
	r := chi.NewRouter()
	r.Use(RequestID)
	r.Use(loggerMiddleware)
	r.Use(recoverMiddleware)

	apiHandler := buildGinAPIHandler(h, authService, logger)
	r.Handle(apiV1Prefix, apiHandler)
	r.Handle(apiV1Prefix+"/*", apiHandler)

	r.Get(shortBasePrefix+"/healthz", h.Healthz)
	r.Get(shortBasePrefix+"/{code:[A-Za-z0-9]{7,10}}", h.Redirect)
	r.NotFound(notFoundHandler)
	r.MethodNotAllowed(methodNotAllowedHandler)

	return r
}

func buildGinAPIHandler(h *handlers.Handler, authService *service.AuthService, logger *zap.Logger) http.Handler {
	gin.SetMode(gin.ReleaseMode)
	api := gin.New()
	api.Use(GinPanicRecovery(logger))
	api.NoRoute(func(c *gin.Context) {
		c.JSON(http.StatusNotFound, models.APIResponse{
			Data:  nil,
			Error: &models.APIError{Code: "not_found", Message: "resource not found"},
		})
	})
	api.NoMethod(func(c *gin.Context) {
		c.JSON(http.StatusMethodNotAllowed, models.APIResponse{
			Data:  nil,
			Error: &models.APIError{Code: "method_not_allowed", Message: "method not allowed"},
		})
	})

	api.POST("/auth/create", gin.WrapF(h.CreateUser))
	api.POST("/auth/login", gin.WrapF(h.Login))

	protected := api.Group("/")
	protected.Use(GinJWTAuth(authService, logger))
	protected.POST("/auth/logout", gin.WrapF(h.Logout))
	protected.POST("/shorten", gin.WrapF(h.Shorten))
	protected.GET("/info", gin.WrapF(h.Info))
	protected.GET("/search", gin.WrapF(h.Search))

	return http.StripPrefix(apiV1Prefix, api)
}

func notFoundHandler(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusNotFound)
	_ = json.NewEncoder(w).Encode(models.APIResponse{
		Data:  nil,
		Error: &models.APIError{Code: "not_found", Message: "resource not found"},
	})
}

func methodNotAllowedHandler(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusMethodNotAllowed)
	_ = json.NewEncoder(w).Encode(models.APIResponse{
		Data:  nil,
		Error: &models.APIError{Code: "method_not_allowed", Message: "method not allowed"},
	})
}
