package services

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"time"

	"github.com/friznoliv/tableorder/internal/platform"
)

type TicketLine struct {
	Line
	Ready bool `json:"ready"`
}

type Ticket struct {
	ID        string       `json:"id"`
	Status    string       `json:"status"`
	Mode      string       `json:"mode"`
	Items     []TicketLine `json:"items"`
	Minutes   int          `json:"minutes"`
	CreatedAt time.Time    `json:"created_at"`
}

type kitchenState struct{ Tickets map[string]Ticket }

func newTicket(order OrderRecord, created time.Time) Ticket {
	ticket := Ticket{ID: order.ID, Status: "queued", Mode: order.Mode, CreatedAt: created}
	for _, item := range order.Items {
		ticket.Items = append(ticket.Items, TicketLine{item, false})
		if item.Minutes > ticket.Minutes {
			ticket.Minutes = item.Minutes
		}
	}
	sort.SliceStable(ticket.Items, func(i, j int) bool { return ticket.Items[i].Minutes > ticket.Items[j].Minutes })
	return ticket
}

func progressTicket(ticket *Ticket, action, dishID string) ([]platform.Event, error) {
	switch action {
	case "start":
		if ticket.Status != "queued" {
			return nil, platform.Problem(409, "Заказ уже взят в работу")
		}
		ticket.Status = "cooking"
		return []platform.Event{platform.NewEvent(kitchenTopic, "order.cooking", ticket.ID, ticket)}, nil
	case "prepare":
		if ticket.Status != "cooking" {
			return nil, platform.Problem(409, "Сначала возьмите заказ в работу")
		}
		found, all := false, true
		for i, line := range ticket.Items {
			if line.DishID == dishID && !line.Ready {
				ticket.Items[i].Ready, found = true, true
			}
			all = all && ticket.Items[i].Ready
		}
		if !found {
			return nil, platform.Problem(409, "Позиция уже готова или отсутствует")
		}
		events := []platform.Event{platform.NewEvent(kitchenTopic, "dish.prepared", ticket.ID,
			map[string]string{"order_id": ticket.ID, "dish_id": dishID})}
		if all {
			ticket.Status = "ready"
			events = append(events, platform.NewEvent(kitchenTopic, "order.ready", ticket.ID, ticket))
		}
		return events, nil
	}
	return nil, platform.Problem(400, "Неизвестное действие кухни")
}

func Kitchen(ctx context.Context, cfg Config) (Service, error) {
	svc, db, err := setup(ctx, cfg, kitchenState{map[string]Ticket{}})
	if err != nil {
		return svc, err
	}
	svc.Mux.HandleFunc("GET /v1/kitchen/tickets", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := cfg.Auth.Require(w, r, "cook", "manager", "admin"); !ok {
			return
		}
		data, err := db.Read(r.Context())
		tickets := make([]Ticket, 0)
		for _, ticket := range data.Tickets {
			if ticket.Status != "cancelled" && ticket.Status != "closed" {
				tickets = append(tickets, ticket)
			}
		}
		stage := map[string]int{"cooking": 0, "queued": 1, "ready": 2}
		sort.Slice(tickets, func(i, j int) bool {
			a, b := tickets[i], tickets[j]
			if a.Status != b.Status {
				return stage[a.Status] < stage[b.Status]
			}
			deadlineA := a.CreatedAt.Add(-time.Duration(a.Minutes) * time.Minute)
			deadlineB := b.CreatedAt.Add(-time.Duration(b.Minutes) * time.Minute)
			if deadlineA.Equal(deadlineB) {
				return a.ID < b.ID
			}
			return deadlineA.Before(deadlineB)
		})
		respond(w, 200, tickets, err)
	})
	svc.Mux.HandleFunc("PATCH /v1/kitchen/tickets/{id}", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := cfg.Auth.Require(w, r, "cook", "manager", "admin"); !ok {
			return
		}
		var input struct {
			Action string `json:"action"`
			DishID string `json:"dish_id"`
		}
		if !platform.Decode(w, r, &input) {
			return
		}
		var result Ticket
		err := db.Update(r.Context(), func(state *kitchenState) ([]platform.Event, error) {
			ticket, found := state.Tickets[r.PathValue("id")]
			if !found {
				return nil, noRecord("Тикет")
			}
			events, err := progressTicket(&ticket, input.Action, input.DishID)
			if err == nil {
				state.Tickets[ticket.ID], result = ticket, ticket
			}
			return events, err
		})
		respond(w, 200, result, err)
	})
	svc.Topics = []string{ordersTopic}
	svc.Consume = func(ctx context.Context, event platform.Event) error {
		if event.Type != "order.confirmed" && event.Type != "order.cancelled" && event.Type != "order.completed" {
			return nil
		}
		return db.Consume(ctx, event, func(state *kitchenState) ([]platform.Event, error) {
			ticket, found := state.Tickets[event.Key]
			if event.Type == "order.confirmed" && !found {
				var order OrderRecord
				if err := json.Unmarshal(event.Data, &order); err != nil {
					return nil, err
				}
				state.Tickets[event.Key] = newTicket(order, event.At)
			}
			if found {
				switch event.Type {
				case "order.cancelled":
					ticket.Status = "cancelled"
				case "order.completed":
					ticket.Status = "closed"
				}
				state.Tickets[event.Key] = ticket
			}
			return nil, nil
		})
	}
	return svc, nil
}
