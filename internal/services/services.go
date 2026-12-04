package services

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/friznoliv/tableorder/internal/platform"
	"github.com/redis/go-redis/v9"
)

type Config struct {
	Auth       platform.Auth
	Client     platform.Client
	RPC        *platform.RPC
	DSN        string
	Redis      *redis.Client
	Demo       bool
	AdminEmail string
	AdminPass  string
	CookEmail  string
	CookPass   string
	WebhookKey string
	Origins    []string
	Location   *time.Location
}

type Service struct {
	Mux     *http.ServeMux
	Handler http.Handler
	Topics  []string
	Consume platform.Consumer
	Flush   func(context.Context, func(context.Context, platform.Event) error) error
	Close   func()
}

type Builder func(context.Context, Config) (Service, error)

var Builders = map[string]Builder{
	"identity": Identity, "menu": Menu, "booking": Booking,
	"order": Order, "payment": Payment, "kitchen": Kitchen,
	"notification": Notification, "loyalty": Loyalty, "analytics": Analytics,
}

func setup[T any](ctx context.Context, cfg Config, data T) (Service, *platform.Store[T], error) {
	db, err := platform.OpenStore(ctx, cfg.DSN, data)
	if err != nil {
		return Service{}, nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		platform.JSON(w, 200, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if _, err := db.Read(r.Context()); err != nil {
			platform.Fail(w, platform.Problem(503, "Хранилище недоступно"))
			return
		}
		platform.JSON(w, 200, map[string]string{"status": "ready"})
	})
	return Service{Mux: mux, Handler: mux, Flush: db.Flush, Close: db.Close}, db, nil
}

func respond(w http.ResponseWriter, status int, value any, err error) {
	if err != nil {
		platform.Fail(w, err)
		return
	}
	platform.JSON(w, status, value)
}

const (
	reservationsTopic = "reservations.events"
	ordersTopic       = "orders.events"
	paymentsTopic     = "payments.events"
	kitchenTopic      = "kitchen.events"
)

func staff(role string) bool { return role == "admin" || role == "manager" }

func location(location *time.Location) *time.Location {
	if location == nil {
		return time.UTC
	}
	return location
}

func noRecord(name string) error {
	return platform.Problem(404, fmt.Sprintf("%s не найден", name))
}
