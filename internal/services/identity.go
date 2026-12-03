package services

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/mail"
	"sort"
	"strings"
	"time"

	"github.com/friznoliv/tableorder/internal/platform"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"
)

type User struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Email string `json:"email"`
	Role  string `json:"role"`
}

type account struct {
	User
	Hash string `json:"hash"`
}

type refreshSession struct {
	UserID  string    `json:"user_id"`
	Expires time.Time `json:"expires"`
}

type identityState struct {
	Users   map[string]account
	Refresh map[string]refreshSession
}

type credentials struct {
	Name     string `json:"name,omitempty"`
	Email    string `json:"email"`
	Password string `json:"password"`
}

type session struct {
	User         User   `json:"user"`
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
}

func findEmail(data identityState, email string) (account, bool) {
	for _, user := range data.Users {
		if user.Email == email {
			return user, true
		}
	}
	return account{}, false
}

func Identity(ctx context.Context, cfg Config) (Service, error) {
	initial := identityState{Users: map[string]account{}, Refresh: map[string]refreshSession{}}
	for _, seed := range []struct{ name, email, password, role string }{
		{"Администратор", cfg.AdminEmail, cfg.AdminPass, "admin"},
		{"Повар", cfg.CookEmail, cfg.CookPass, "cook"},
	} {
		if seed.email == "" || seed.password == "" {
			continue
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(seed.password), bcrypt.DefaultCost)
		if err != nil {
			return Service{}, err
		}
		user := User{uuid.NewString(), seed.name, strings.ToLower(seed.email), seed.role}
		initial.Users[user.ID] = account{user, string(hash)}
	}
	svc, db, err := setup(ctx, cfg, initial)
	if err != nil {
		return svc, err
	}
	svc.Mux.HandleFunc("POST /v1/auth/register", func(w http.ResponseWriter, r *http.Request) {
		var input credentials
		if !platform.Decode(w, r, &input) {
			return
		}
		input.Email = strings.ToLower(strings.TrimSpace(input.Email))
		input.Name = strings.TrimSpace(input.Name)
		addr, err := mail.ParseAddress(input.Email)
		if err != nil || addr.Address != input.Email || len(input.Email) > 160 || len(input.Name) < 2 ||
			len(input.Name) > 120 || len(input.Password) < 8 || len(input.Password) > 72 {
			platform.Fail(w, platform.Problem(400, "Укажите имя, email и пароль от 8 символов"))
			return
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(input.Password), bcrypt.DefaultCost)
		if err != nil {
			platform.Fail(w, err)
			return
		}
		user := User{uuid.NewString(), input.Name, input.Email, "guest"}
		// Commit account and session together so retrying a failed registration is possible.
		token, key, err := newSession(cfg.Auth, user)
		if err != nil {
			platform.Fail(w, err)
			return
		}
		err = db.Update(r.Context(), func(data *identityState) ([]platform.Event, error) {
			if _, found := findEmail(*data, input.Email); found {
				return nil, platform.Problem(409, "Аккаунт с таким email уже существует")
			}
			data.Users[user.ID] = account{user, string(hash)}
			data.Refresh[key] = refreshSession{user.ID, time.Now().Add(7 * 24 * time.Hour)}
			return nil, nil
		})
		respond(w, 201, token, err)
	})
	svc.Mux.HandleFunc("POST /v1/auth/login", func(w http.ResponseWriter, r *http.Request) {
		var input credentials
		if !platform.Decode(w, r, &input) {
			return
		}
		data, err := db.Read(r.Context())
		if err != nil {
			platform.Fail(w, err)
			return
		}
		user, found := findEmail(data, strings.ToLower(strings.TrimSpace(input.Email)))
		hash := user.Hash
		if !found {
			hash = "$2a$10$RHJ/TYJvTqAAbUoTzqpTEuCd5VNtnxV7YcRN0M92uH1bGdtnI3M8a"
		}
		passwordErr := bcrypt.CompareHashAndPassword([]byte(hash), []byte(input.Password))
		if !found || passwordErr != nil {
			platform.Fail(w, platform.Problem(401, "Неверный email или пароль"))
			return
		}
		var token session
		err = db.Update(r.Context(), func(data *identityState) ([]platform.Event, error) {
			current := data.Users[user.ID].User
			next, key, err := newSession(cfg.Auth, current)
			if err != nil {
				return nil, err
			}
			token = next
			pruneSessions(data)
			data.Refresh[key] = refreshSession{current.ID, time.Now().Add(7 * 24 * time.Hour)}
			return nil, nil
		})
		respond(w, 200, token, err)
	})
	for _, action := range []string{"refresh", "logout"} {
		svc.Mux.HandleFunc("POST /v1/auth/"+action, func(w http.ResponseWriter, r *http.Request) {
			var input struct {
				RefreshToken string `json:"refresh_token"`
			}
			if !platform.Decode(w, r, &input) {
				return
			}
			key := tokenHash(input.RefreshToken)
			var token session
			err := db.Update(r.Context(), func(data *identityState) ([]platform.Event, error) {
				old, found := data.Refresh[key]
				delete(data.Refresh, key)
				if action == "logout" {
					return nil, nil
				}
				if !found || time.Now().After(old.Expires) {
					return nil, platform.Problem(401, "Сеанс истёк")
				}
				user := data.Users[old.UserID].User
				next, nextKey, err := newSession(cfg.Auth, user)
				if err != nil {
					return nil, err
				}
				data.Refresh[nextKey] = refreshSession{user.ID, time.Now().Add(7 * 24 * time.Hour)}
				token = next
				return nil, nil
			})
			if action == "logout" {
				respond(w, 204, nil, err)
				return
			}
			respond(w, 200, token, err)
		})
	}
	svc.Mux.HandleFunc("GET /v1/auth/me", func(w http.ResponseWriter, r *http.Request) {
		if claims, ok := cfg.Auth.Require(w, r); ok {
			data, err := db.Read(r.Context())
			respond(w, 200, data.Users[claims.Subject].User, err)
		}
	})
	svc.Mux.HandleFunc("GET /v1/identity/users", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := cfg.Auth.Require(w, r, "admin"); !ok {
			return
		}
		data, err := db.Read(r.Context())
		users := make([]User, 0, len(data.Users))
		for _, user := range data.Users {
			users = append(users, user.User)
		}
		sort.Slice(users, func(i, j int) bool { return users[i].Email < users[j].Email })
		respond(w, 200, users, err)
	})
	svc.Mux.HandleFunc("PATCH /v1/identity/users/{id}", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := cfg.Auth.Require(w, r, "admin")
		if !ok {
			return
		}
		var input struct {
			Role string `json:"role"`
		}
		if !platform.Decode(w, r, &input) {
			return
		}
		id := r.PathValue("id")
		if id == claims.Subject || !validRole(input.Role) {
			platform.Fail(w, platform.Problem(400, "Выберите допустимую роль для другого пользователя"))
			return
		}
		var result User
		err := db.Update(r.Context(), func(data *identityState) ([]platform.Event, error) {
			user, found := data.Users[id]
			if !found {
				return nil, noRecord("Пользователь")
			}
			user.Role = input.Role
			data.Users[id] = user
			for key, token := range data.Refresh {
				if token.UserID == id {
					delete(data.Refresh, key)
				}
			}
			result = user.User
			return nil, nil
		})
		respond(w, 200, result, err)
	})
	return svc, nil
}

func validRole(role string) bool {
	return role == "guest" || role == "manager" || role == "cook" || role == "admin"
}

func pruneSessions(data *identityState) {
	now := time.Now()
	for key, value := range data.Refresh {
		if now.After(value.Expires) {
			delete(data.Refresh, key)
		}
	}
}

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func newSession(auth platform.Auth, user User) (session, string, error) {
	access, err := auth.Issue(user.ID, user.Role)
	if err != nil {
		return session{}, "", err
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return session{}, "", err
	}
	token := hex.EncodeToString(raw)
	return session{user, access, token}, tokenHash(token), nil
}
