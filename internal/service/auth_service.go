package service

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v4"
	"go.uber.org/zap"
	"golang.org/x/crypto/bcrypt"
	"url-shortner/internal/models"
	"url-shortner/internal/store"
	"url-shortner/internal/store/postgres"
)

type AuthService struct {
	repo      *postgres.Repository
	logger    *zap.Logger
	jwtSecret []byte
	jwtTTL    time.Duration
}

type accessTokenClaims struct {
	Email string `json:"email"`
	jwt.RegisteredClaims
}

func NewAuthService(repo *postgres.Repository, logger *zap.Logger, jwtSecret string, jwtTTL time.Duration) (*AuthService, error) {
	if strings.TrimSpace(jwtSecret) == "" {
		return nil, errors.New("jwt secret is required")
	}
	if jwtTTL <= 0 {
		return nil, errors.New("jwt ttl must be positive")
	}

	return &AuthService{
		repo:      repo,
		logger:    logger,
		jwtSecret: []byte(jwtSecret),
		jwtTTL:    jwtTTL,
	}, nil
}

func (s *AuthService) Register(ctx context.Context, email, password string) (*models.User, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, fmt.Errorf("hash password: %w", err)
	}

	user, err := s.repo.CreateUser(ctx, email, string(hash))
	if err != nil {
		return nil, err
	}

	return user, nil
}

func (s *AuthService) Login(ctx context.Context, email, password string) (*models.LoginResponse, error) {
	user, err := s.repo.GetUserByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, store.ErrUnauthorized
		}
		return nil, err
	}

	if compareErr := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); compareErr != nil {
		return nil, store.ErrUnauthorized
	}

	now := time.Now().UTC()
	expiresAt := now.Add(s.jwtTTL)
	jti, err := generateJTI()
	if err != nil {
		return nil, fmt.Errorf("generate token id: %w", err)
	}

	claims := accessTokenClaims{
		Email: user.Email,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   strconv.FormatInt(user.ID, 10),
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expiresAt),
			ID:        jti,
		},
	}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)
	signed, err := token.SignedString(s.jwtSecret)
	if err != nil {
		return nil, fmt.Errorf("sign token: %w", err)
	}

	if err := s.repo.InsertAuthToken(ctx, user.ID, jti, expiresAt); err != nil {
		return nil, err
	}

	return &models.LoginResponse{
		AccessToken: signed,
		TokenType:   "Bearer",
		ExpiresAt:   expiresAt.Unix(),
		User: models.User{
			ID:        user.ID,
			Email:     user.Email,
			CreatedAt: user.CreatedAt,
			UpdatedAt: user.UpdatedAt,
		},
	}, nil
}

func (s *AuthService) ValidateToken(ctx context.Context, tokenString string) (*models.AuthClaims, error) {
	claims, err := s.parseToken(tokenString)
	if err != nil {
		return nil, store.ErrUnauthorized
	}

	active, err := s.repo.IsAuthTokenActive(ctx, claims.ID)
	if err != nil {
		return nil, err
	}
	if !active {
		return nil, store.ErrUnauthorized
	}

	userID, err := strconv.ParseInt(claims.Subject, 10, 64)
	if err != nil {
		return nil, store.ErrUnauthorized
	}

	return &models.AuthClaims{
		UserID:    userID,
		Email:     claims.Email,
		JTI:       claims.ID,
		ExpiresAt: claims.ExpiresAt.Time,
	}, nil
}

func (s *AuthService) Logout(ctx context.Context, tokenString string) error {
	claims, err := s.parseToken(tokenString)
	if err != nil {
		return store.ErrUnauthorized
	}

	if err := s.repo.RevokeAuthToken(ctx, claims.ID); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return store.ErrUnauthorized
		}
		return err
	}

	return nil
}

func (s *AuthService) parseToken(tokenString string) (*accessTokenClaims, error) {
	claims := &accessTokenClaims{}
	token, err := jwt.ParseWithClaims(tokenString, claims, func(token *jwt.Token) (any, error) {
		if _, ok := token.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, errors.New("unexpected signing method")
		}
		return s.jwtSecret, nil
	})
	if err != nil {
		s.logger.Debug("token parse failed", zap.Error(err))
		return nil, err
	}
	if !token.Valid {
		return nil, errors.New("invalid token")
	}
	if claims.Subject == "" || claims.ID == "" || claims.ExpiresAt == nil {
		return nil, errors.New("missing required claims")
	}
	return claims, nil
}

func generateJTI() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}
