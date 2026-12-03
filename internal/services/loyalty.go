package services

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/friznoliv/tableorder/internal/platform"
	"github.com/google/uuid"
)

type Review struct {
	ID     string    `json:"id"`
	DishID string    `json:"dish_id"`
	Order  string    `json:"order_id"`
	Author string    `json:"author"`
	Stars  int       `json:"stars"`
	Text   string    `json:"text"`
	Status string    `json:"status"`
	At     time.Time `json:"at"`
}

type loyaltyState struct {
	Points  map[string]int64
	Orders  map[string]OrderRecord
	Reviews map[string]Review
}

func Loyalty(ctx context.Context, cfg Config) (Service, error) {
	initial := loyaltyState{map[string]int64{}, map[string]OrderRecord{}, map[string]Review{}}
	svc, db, err := setup(ctx, cfg, initial)
	if err != nil {
		return svc, err
	}
	svc.Mux.HandleFunc("GET /v1/loyalty", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := cfg.Auth.Require(w, r)
		if !ok {
			return
		}
		state, err := db.Read(r.Context())
		respond(w, 200, map[string]int64{"points": state.Points[claims.Subject]}, err)
	})
	svc.Mux.HandleFunc("GET /v1/reviews", func(w http.ResponseWriter, r *http.Request) {
		state, err := db.Read(r.Context())
		query := r.URL.Query()
		admin := false
		if query.Get("all") == "true" {
			if _, ok := cfg.Auth.Require(w, r, "admin", "manager"); !ok {
				return
			}
			admin = true
		}
		list := make([]Review, 0)
		dishID := query.Get("dish_id")
		for _, review := range state.Reviews {
			if (admin || review.Status == "approved") && (dishID == "" || review.DishID == dishID) {
				if !admin {
					review.Author, review.Order = "", ""
				}
				list = append(list, review)
			}
		}
		sort.Slice(list, func(i, j int) bool { return list[i].At.After(list[j].At) })
		respond(w, 200, list, err)
	})
	svc.Mux.HandleFunc("POST /v1/reviews", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := cfg.Auth.Require(w, r)
		if !ok {
			return
		}
		var input struct {
			DishID string `json:"dish_id"`
			Order  string `json:"order_id"`
			Stars  int    `json:"stars"`
			Text   string `json:"text"`
		}
		if !platform.Decode(w, r, &input) {
			return
		}
		input.Text = strings.TrimSpace(input.Text)
		if input.Stars < 1 || input.Stars > 5 || len(input.Text) < 2 || len(input.Text) > 1500 {
			platform.Fail(w, platform.Problem(400, "Укажите оценку от 1 до 5 и текст отзыва"))
			return
		}
		id := uuid.NewString()
		review := Review{id, input.DishID, input.Order, claims.Subject, input.Stars, input.Text, "pending", time.Now().UTC()}
		err := db.Update(r.Context(), func(state *loyaltyState) ([]platform.Event, error) {
			order := state.Orders[input.Order]
			found := false
			for _, line := range order.Items {
				found = found || line.DishID == input.DishID
			}
			if !found || order.UserID != claims.Subject {
				return nil, platform.Problem(403, "Отзыв доступен после завершения заказа с этим блюдом")
			}
			for _, item := range state.Reviews {
				if item.Order == input.Order && item.DishID == input.DishID {
					return nil, platform.Problem(409, "Вы уже оставили отзыв о блюде в этом заказе")
				}
			}
			state.Reviews[id] = review
			return nil, nil
		})
		respond(w, 201, review, err)
	})
	svc.Mux.HandleFunc("PATCH /v1/reviews/{id}", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := cfg.Auth.Require(w, r, "admin", "manager"); !ok {
			return
		}
		var input struct {
			Status string `json:"status"`
		}
		if !platform.Decode(w, r, &input) {
			return
		}
		if input.Status != "approved" && input.Status != "rejected" {
			platform.Fail(w, platform.Problem(400, "Укажите решение по отзыву"))
			return
		}
		err := db.Update(r.Context(), func(state *loyaltyState) ([]platform.Event, error) {
			id := r.PathValue("id")
			review, found := state.Reviews[id]
			if !found {
				return nil, platform.Problem(404, "Отзыв не найден")
			}
			review.Status = input.Status
			state.Reviews[id] = review
			return nil, nil
		})
		respond(w, 204, nil, err)
	})
	svc.Topics = []string{ordersTopic}
	svc.Consume = func(ctx context.Context, event platform.Event) error {
		if event.Type != "order.completed" {
			return nil
		}
		var order OrderRecord
		if err := json.Unmarshal(event.Data, &order); err != nil {
			return err
		}
		return db.Consume(ctx, event, func(state *loyaltyState) ([]platform.Event, error) {
			if _, found := state.Orders[order.ID]; !found {
				state.Orders[order.ID] = order
				state.Points[order.UserID] += order.Total / 2000 // One point per twenty rubles.
			}
			return nil, nil
		})
	}
	return svc, nil
}
