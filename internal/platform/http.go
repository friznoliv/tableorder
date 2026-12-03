package platform

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

type Error struct {
	Status  int
	Message string
}

func (e *Error) Error() string { return e.Message }

func Problem(status int, message string) error { return &Error{status, message} }

func Fail(w http.ResponseWriter, err error) {
	var problem *Error
	if errors.As(err, &problem) {
		JSON(w, problem.Status, map[string]string{"error": problem.Message})
		return
	}
	JSON(w, http.StatusInternalServerError, map[string]string{"error": "Внутренняя ошибка сервиса"})
}

func JSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if value != nil {
		_ = json.NewEncoder(w).Encode(value)
	}
}

func Decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		Fail(w, Problem(400, "Проверьте данные запроса"))
		return false
	}
	if err := d.Decode(new(any)); err != io.EOF {
		Fail(w, Problem(400, "Ожидается один JSON-объект"))
		return false
	}
	return true
}

type Claims struct {
	Role string `json:"role"`
	jwt.RegisteredClaims
}

type Auth struct {
	Secret   []byte
	Internal string
}

func (a Auth) Issue(user, role string) (string, error) {
	claims := Claims{
		Role: role,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer: "tableorder", Audience: jwt.ClaimStrings{"tableorder"},
			Subject: user, IssuedAt: jwt.NewNumericDate(time.Now()),
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(20 * time.Minute)),
		},
	}
	return jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(a.Secret)
}

func (a Auth) Claims(r *http.Request) (Claims, error) {
	var claims Claims
	header := r.Header.Get("Authorization")
	value, bearer := strings.CutPrefix(header, "Bearer ")
	if !bearer && header == "" && strings.HasPrefix(r.URL.Path, "/v1/ws/") &&
		strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		if cookie, err := r.Cookie("tableorder_session"); err == nil {
			value = cookie.Value
		}
	}
	_, err := jwt.ParseWithClaims(value, &claims, func(*jwt.Token) (any, error) {
		return a.Secret, nil
	}, jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer("tableorder"),
		jwt.WithAudience("tableorder"), jwt.WithExpirationRequired())
	if err != nil || claims.Subject == "" {
		return Claims{}, Problem(401, "Войдите в аккаунт")
	}
	return claims, nil
}

func (a Auth) Require(w http.ResponseWriter, r *http.Request, roles ...string) (Claims, bool) {
	claims, err := a.Claims(r)
	if err != nil {
		Fail(w, err)
		return Claims{}, false
	}
	if len(roles) == 0 {
		return claims, true
	}
	for _, role := range roles {
		if role == claims.Role {
			return claims, true
		}
	}
	Fail(w, Problem(403, "У вашей роли нет доступа"))
	return Claims{}, false
}

func (a Auth) Trusted(w http.ResponseWriter, r *http.Request) bool {
	if a.Internal != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Internal-Key")), []byte(a.Internal)) == 1 {
		return true
	}
	Fail(w, Problem(403, "Закрытый интерфейс сервиса"))
	return false
}

func Until(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
