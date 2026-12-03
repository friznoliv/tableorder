package services

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"

	"github.com/friznoliv/tableorder/internal/platform"
)

type analyticsState struct {
	Finished     map[string]OrderRecord
	Reservations map[string]Reservation
}

type PopularDish struct {
	Name     string `json:"name"`
	Quantity int    `json:"quantity"`
}

type Report struct {
	Orders       int           `json:"orders"`
	Revenue      int64         `json:"revenue"`
	Reservations int           `json:"reservations"`
	Popular      []PopularDish `json:"popular"`
}

func summarize(data analyticsState) Report {
	report := Report{Orders: len(data.Finished), Popular: []PopularDish{}}
	popular := map[string]PopularDish{}
	for _, order := range data.Finished {
		report.Revenue += order.Total
		for _, line := range order.Items {
			dish := popular[line.DishID]
			dish.Name = line.Name
			dish.Quantity += line.Quantity
			popular[line.DishID] = dish
		}
	}
	for _, res := range data.Reservations {
		if res.Status == "confirmed" {
			report.Reservations++
		}
	}
	for _, item := range popular {
		report.Popular = append(report.Popular, item)
	}
	sort.Slice(report.Popular, func(i, j int) bool {
		if report.Popular[i].Quantity == report.Popular[j].Quantity {
			return report.Popular[i].Name < report.Popular[j].Name
		}
		return report.Popular[i].Quantity > report.Popular[j].Quantity
	})
	return report
}

func Analytics(ctx context.Context, cfg Config) (Service, error) {
	initial := analyticsState{map[string]OrderRecord{}, map[string]Reservation{}}
	svc, db, err := setup(ctx, cfg, initial)
	if err != nil {
		return svc, err
	}
	svc.Mux.HandleFunc("GET /v1/analytics/summary", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := cfg.Auth.Require(w, r, "admin", "manager"); !ok {
			return
		}
		state, err := db.Read(r.Context())
		respond(w, 200, summarize(state), err)
	})
	svc.Topics = []string{ordersTopic, reservationsTopic}
	svc.Consume = func(ctx context.Context, event platform.Event) error {
		if event.Type != "order.completed" && event.Topic != reservationsTopic {
			return nil
		}
		return db.Consume(ctx, event, func(state *analyticsState) ([]platform.Event, error) {
			if event.Topic == reservationsTopic {
				var res Reservation
				if err := json.Unmarshal(event.Data, &res); err != nil {
					return nil, err
				}
				state.Reservations[event.Key] = res
			} else {
				var order OrderRecord
				if err := json.Unmarshal(event.Data, &order); err != nil {
					return nil, err
				}
				state.Finished[event.Key] = order
			}
			return nil, nil
		})
	}
	return svc, nil
}
