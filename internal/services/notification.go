package services

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"time"

	"github.com/friznoliv/tableorder/internal/platform"
)

type Notice struct {
	ID     string    `json:"id"`
	UserID string    `json:"-"`
	Text   string    `json:"text"`
	Read   bool      `json:"read"`
	At     time.Time `json:"at"`
}

type notificationState struct{ Notices map[string][]Notice }

var noticeText = map[string]string{
	"reservation.created":   "Столик забронирован",
	"reservation.updated":   "Бронь обновлена",
	"reservation.cancelled": "Бронь отменена",
	"order.confirmed":       "Оплата принята. Заказ передан на кухню",
	"order.cooking":         "Кухня начала готовить заказ",
	"order.ready":           "Ваш заказ готов",
	"order.cancelled":       "Заказ отменён",
	"payment.failed":        "Оплата отклонена. Можно попробовать ещё раз",
	"refund.completed":      "Возврат по заказу оформлен",
}

func Notification(ctx context.Context, cfg Config) (Service, error) {
	svc, db, err := setup(ctx, cfg, notificationState{map[string][]Notice{}})
	if err != nil {
		return svc, err
	}
	svc.Mux.HandleFunc("GET /v1/notifications", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := cfg.Auth.Require(w, r)
		if !ok {
			return
		}
		state, err := db.Read(r.Context())
		list := append([]Notice{}, state.Notices[claims.Subject]...)
		sort.Slice(list, func(i, j int) bool { return list[i].At.After(list[j].At) })
		respond(w, 200, list, err)
	})
	svc.Mux.HandleFunc("PATCH /v1/notifications/{id}", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := cfg.Auth.Require(w, r)
		if !ok {
			return
		}
		err := db.Update(r.Context(), func(state *notificationState) ([]platform.Event, error) {
			items := state.Notices[claims.Subject]
			for i := range items {
				if items[i].ID == r.PathValue("id") {
					items[i].Read = true
					return nil, nil
				}
			}
			return nil, noRecord("Запись уведомления")
		})
		respond(w, 204, nil, err)
	})
	svc.Topics = []string{ordersTopic, reservationsTopic, paymentsTopic}
	svc.Consume = func(ctx context.Context, event platform.Event) error {
		text, found := noticeText[event.Type]
		if !found {
			return nil
		}
		var user struct {
			ID string `json:"user_id"`
		}
		if err := json.Unmarshal(event.Data, &user); err != nil {
			return err
		}
		if user.ID == "" {
			return nil
		}
		return db.Consume(ctx, event, func(state *notificationState) ([]platform.Event, error) {
			list := append(state.Notices[user.ID], Notice{event.ID, user.ID, text, false, event.At})
			if len(list) > 200 {
				list = list[len(list)-200:]
			}
			state.Notices[user.ID] = list
			return nil, nil
		})
	}
	return svc, nil
}
