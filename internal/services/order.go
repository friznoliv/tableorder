package services

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/friznoliv/tableorder/internal/platform"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

type LineInput struct {
	DishID   string `json:"dish_id"`
	Quantity int    `json:"quantity"`
}

type Line struct {
	LineInput
	Name    string `json:"name"`
	Price   int64  `json:"price"`
	Minutes int    `json:"minutes"`
}

type OrderRecord struct {
	ID            string         `json:"id"`
	UserID        string         `json:"user_id"`
	ReservationID string         `json:"reservation_id,omitempty"`
	Mode          string         `json:"mode"`
	Items         []Line         `json:"items"`
	Total         int64          `json:"total"`
	Status        string         `json:"status"`
	PaymentStatus string         `json:"payment_status"`
	History       []OrderHistory `json:"history"`
	CreatedAt     time.Time      `json:"created_at"`
}

type OrderHistory struct {
	Status string    `json:"status"`
	At     time.Time `json:"at"`
}

type orderState struct {
	Orders map[string]OrderRecord
	Carts  map[string][]LineInput
}

type orderInput struct {
	Items         []LineInput `json:"items"`
	Mode          string      `json:"mode"`
	ReservationID string      `json:"reservation_id"`
}

func validLines(items []LineInput, emptyOK bool) error {
	if (len(items) == 0 && !emptyOK) || len(items) > 24 {
		return platform.Problem(400, "Добавьте от 1 до 24 разных блюд")
	}
	seen := map[string]bool{}
	for _, item := range items {
		if _, err := uuid.Parse(item.DishID); err != nil || item.Quantity < 1 || item.Quantity > 20 || seen[item.DishID] {
			return platform.Problem(400, "Проверьте блюда и количество в корзине")
		}
		seen[item.DishID] = true
	}
	return nil
}

func makeLines(items []LineInput, dishes map[string]Dish) ([]Line, int64, error) {
	lines := make([]Line, 0, len(items))
	var total int64
	for _, item := range items {
		dish, found := dishes[item.DishID]
		if !found || !dish.Available {
			return nil, 0, platform.Problem(409, "Одно из блюд уже недоступно")
		}
		lines = append(lines, Line{item, dish.Name, dish.Price, dish.Minutes})
		total += dish.Price * int64(item.Quantity)
	}
	return lines, total, nil
}

var nextOrderStatus = map[string]string{
	"created": "paid", "paid": "confirmed", "confirmed": "cooking",
	"cooking": "ready", "ready": "served", "served": "closed",
}

func advanceOrder(order *OrderRecord, next string, now time.Time) error {
	valid := next != "" && nextOrderStatus[order.Status] == next
	if next == "cancelled" {
		valid = order.Status == "created" || order.Status == "paid" || order.Status == "confirmed"
	}
	if !valid {
		return platform.Problem(409, "Переход между статусами недоступен")
	}
	order.Status = next
	order.History = append(order.History, OrderHistory{next, now})
	return nil
}

func readOrder(state orderState, id, owner, role string) (OrderRecord, error) {
	order, found := state.Orders[id]
	if !found || (order.UserID != owner && !staff(role)) {
		return OrderRecord{}, noRecord("Заказ")
	}
	return order, nil
}

func Order(ctx context.Context, cfg Config) (Service, error) {
	initial := orderState{Orders: map[string]OrderRecord{}, Carts: map[string][]LineInput{}}
	svc, db, err := setup(ctx, cfg, initial)
	if err != nil {
		return svc, err
	}
	svc.Mux.HandleFunc("GET /v1/cart", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := cfg.Auth.Require(w, r)
		if !ok {
			return
		}
		items := []LineInput{}
		if cfg.Redis != nil {
			data, err := cfg.Redis.Get(r.Context(), "tableorder:cart:"+claims.Subject).Bytes()
			if err == nil {
				err = json.Unmarshal(data, &items)
			}
			if err == redis.Nil {
				err = nil
			}
			respond(w, 200, items, err)
			return
		}
		state, err := db.Read(r.Context())
		items = append(items, state.Carts[claims.Subject]...)
		respond(w, 200, items, err)
	})
	svc.Mux.HandleFunc("PUT /v1/cart", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := cfg.Auth.Require(w, r)
		if !ok {
			return
		}
		var items []LineInput
		if !platform.Decode(w, r, &items) {
			return
		}
		if err := validLines(items, true); err != nil {
			platform.Fail(w, err)
			return
		}
		if cfg.Redis != nil {
			raw, _ := json.Marshal(items)
			respond(w, 200, items, cfg.Redis.Set(r.Context(), "tableorder:cart:"+claims.Subject, raw, 24*time.Hour).Err())
			return
		}
		err := db.Update(r.Context(), func(state *orderState) ([]platform.Event, error) {
			state.Carts[claims.Subject] = items
			return nil, nil
		})
		respond(w, 200, items, err)
	})
	svc.Mux.HandleFunc("POST /v1/orders", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := cfg.Auth.Require(w, r)
		if !ok {
			return
		}
		var input orderInput
		if !platform.Decode(w, r, &input) {
			return
		}
		if err := validLines(input.Items, false); err != nil {
			platform.Fail(w, err)
			return
		}
		lookupCtx, stop := context.WithTimeout(r.Context(), 3*time.Second)
		defer stop()
		if input.Mode == "dine_in" {
			if _, err := uuid.Parse(input.ReservationID); err != nil {
				platform.Fail(w, platform.Problem(400, "Выберите подтверждённую бронь"))
				return
			}
			err := cfg.RPC.Invoke(lookupCtx, "Booking", "AttachReservation",
				map[string]string{"id": input.ReservationID, "user": claims.Subject}, nil)
			if err != nil {
				platform.Fail(w, err)
				return
			}
		} else if input.Mode != "pickup" || input.ReservationID != "" {
			platform.Fail(w, platform.Problem(400, "Выберите самовывоз или заказ к столику"))
			return
		}
		ids := make([]string, 0, len(input.Items))
		for _, line := range input.Items {
			ids = append(ids, line.DishID)
		}
		var dishes map[string]Dish
		err := cfg.RPC.Invoke(lookupCtx, "Menu", "GetDishes", map[string][]string{"ids": ids}, &dishes)
		if err != nil {
			platform.Fail(w, err)
			return
		}
		lines, total, err := makeLines(input.Items, dishes)
		if err != nil {
			platform.Fail(w, err)
			return
		}
		now := time.Now().UTC()
		order := OrderRecord{
			ID: uuid.NewString(), UserID: claims.Subject, ReservationID: input.ReservationID, Mode: input.Mode,
			Items: lines, Total: total, Status: "created", PaymentStatus: "pending",
			History: []OrderHistory{{"created", now}}, CreatedAt: now,
		}
		err = db.Update(r.Context(), func(state *orderState) ([]platform.Event, error) {
			state.Orders[order.ID] = order
			delete(state.Carts, claims.Subject)
			return []platform.Event{platform.NewEvent(ordersTopic, "order.created", order.ID, order)}, nil
		})
		if err == nil && cfg.Redis != nil {
			_ = cfg.Redis.Del(r.Context(), "tableorder:cart:"+claims.Subject).Err()
		}
		respond(w, 201, order, err)
	})
	svc.Mux.HandleFunc("GET /v1/orders", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := cfg.Auth.Require(w, r)
		if !ok {
			return
		}
		state, err := db.Read(r.Context())
		list := make([]OrderRecord, 0)
		for _, order := range state.Orders {
			if order.UserID == claims.Subject || staff(claims.Role) {
				list = append(list, order)
			}
		}
		sort.Slice(list, func(i, j int) bool { return list[i].CreatedAt.After(list[j].CreatedAt) })
		respond(w, 200, list, err)
	})
	svc.Mux.HandleFunc("GET /v1/orders/{id}", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := cfg.Auth.Require(w, r)
		if !ok {
			return
		}
		state, err := db.Read(r.Context())
		if err != nil {
			platform.Fail(w, err)
			return
		}
		order, err := readOrder(state, r.PathValue("id"), claims.Subject, claims.Role)
		respond(w, 200, order, err)
	})
	svc.Mux.HandleFunc("GET /internal/order/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !cfg.Auth.Trusted(w, r) {
			return
		}
		data, err := db.Read(r.Context())
		if err != nil {
			platform.Fail(w, err)
			return
		}
		record, err := readOrder(data, r.PathValue("id"), r.URL.Query().Get("user"), "guest")
		respond(w, 200, record, err)
	})
	svc.Mux.HandleFunc("PATCH /v1/orders/{id}", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := cfg.Auth.Require(w, r)
		if !ok {
			return
		}
		var input struct {
			Status string `json:"status"`
		}
		if !platform.Decode(w, r, &input) {
			return
		}
		if input.Status != "cancelled" && (!staff(claims.Role) || (input.Status != "served" && input.Status != "closed")) {
			platform.Fail(w, platform.Problem(403, "Этот статус устанавливается автоматически или сотрудником"))
			return
		}
		var order OrderRecord
		err := db.Update(r.Context(), func(state *orderState) ([]platform.Event, error) {
			var err error
			order, err = readOrder(*state, r.PathValue("id"), claims.Subject, claims.Role)
			if err != nil || order.Status == input.Status {
				return nil, err
			}
			if err := advanceOrder(&order, input.Status, time.Now().UTC()); err != nil {
				return nil, err
			}
			kind := "order." + input.Status
			if input.Status == "closed" {
				kind = "order.completed"
			}
			state.Orders[order.ID] = order
			return []platform.Event{platform.NewEvent(ordersTopic, kind, order.ID, order)}, nil
		})
		respond(w, 200, order, err)
	})
	svc.Mux.HandleFunc("GET /v1/ws/orders/{id}", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := cfg.Auth.Require(w, r)
		if !ok {
			return
		}
		state, err := db.Read(r.Context())
		if err != nil {
			platform.Fail(w, err)
			return
		}
		id := r.PathValue("id")
		first, err := readOrder(state, id, claims.Subject, claims.Role)
		if err != nil {
			platform.Fail(w, err)
			return
		}
		streamOrder(w, r, claims, cfg, db, first)
	})
	svc.Topics = []string{paymentsTopic, kitchenTopic}
	svc.Consume = func(ctx context.Context, event platform.Event) error {
		if event.Type != "payment.succeeded" && event.Type != "payment.failed" && event.Type != "refund.completed" &&
			event.Type != "order.cooking" && event.Type != "order.ready" {
			return nil
		}
		return db.Consume(ctx, event, func(state *orderState) ([]platform.Event, error) {
			return orderEvent(state, event)
		})
	}
	return svc, nil
}

func streamOrder(w http.ResponseWriter, r *http.Request, claims platform.Claims, cfg Config, db *platform.Store[orderState], current OrderRecord) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{OriginPatterns: cfg.Origins})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	ctx, cancel := context.WithDeadline(conn.CloseRead(r.Context()), claims.ExpiresAt.Time)
	defer cancel()
	if err := wsjson.Write(ctx, conn, current); err != nil {
		return
	}
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			state, err := db.Read(ctx)
			if err != nil {
				continue
			}
			next := state.Orders[current.ID]
			if next.Status == current.Status && next.PaymentStatus == current.PaymentStatus {
				continue
			}
			writeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			err = wsjson.Write(writeCtx, conn, next)
			cancel()
			if err != nil {
				return
			}
			current = next
		}
	}
}

func orderEvent(state *orderState, event platform.Event) ([]platform.Event, error) {
	order, found := state.Orders[event.Key]
	if !found {
		return nil, nil
	}
	var next []platform.Event
	switch event.Type {
	case "payment.succeeded":
		if order.Status != "created" {
			return nil, nil
		}
		order.PaymentStatus = "paid"
		if err := advanceOrder(&order, "paid", event.At); err != nil {
			return nil, err
		}
		next = append(next, platform.NewEvent(ordersTopic, "order.paid", order.ID, order))
		if err := advanceOrder(&order, "confirmed", event.At); err != nil {
			return nil, err
		}
	case "payment.failed":
		if order.Status == "created" {
			order.PaymentStatus = "failed"
		}
	case "refund.completed":
		order.PaymentStatus = "refunded"
	case "order.cooking", "order.ready":
		target := map[string]string{"order.cooking": "cooking", "order.ready": "ready"}[event.Type]
		if order.Status == "cancelled" || order.Status == target {
			return nil, nil
		}
		if err := advanceOrder(&order, target, event.At); err != nil {
			return nil, err
		}
	}
	state.Orders[order.ID] = order
	if event.Type == "payment.succeeded" || event.Topic == kitchenTopic {
		next = append(next, platform.NewEvent(ordersTopic, "order."+order.Status, order.ID, order))
	}
	return next, nil
}
