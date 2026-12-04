package services

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/friznoliv/tableorder/internal/platform"
)

func expectStatus(t *testing.T, err error, code int) {
	t.Helper()
	var got *platform.Error
	if !errors.As(err, &got) || got.Status != code {
		t.Fatalf("error %v, want HTTP %d", err, code)
	}
}

func TestBookingRules(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	tables := map[string]Table{"a": {ID: "a", Capacity: 2, Active: true}, "b": {ID: "b", Capacity: 4, Active: true}}
	for _, tt := range []struct {
		name, table, date, slot string
		guests, errorStatus     int
		wantTable               string
	}{
		{"smallest fitting table", "", "2026-12-03", "12:00", 2, 0, "a"},
		{"large group", "", "2026-12-03", "12:00", 4, 0, "b"},
		{"requested table", "b", "2026-12-03", "12:00", 1, 0, "b"},
		{"requested table too small", "a", "2026-12-03", "12:00", 4, 409, ""},
		{"invalid start", "", "2026-12-03", "12:01", 2, 400, ""},
		{"past date", "", "2026-12-02", "12:00", 2, 400, ""},
		{"too far in advance", "", "2027-03-04", "12:00", 2, 400, ""},
		{"no guests", "", "2026-12-03", "12:00", 0, 400, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			state := bookingState{tables, map[string]Reservation{}}
			res, err := Book(&state, Reservation{ID: "r", TableID: tt.table, Date: tt.date, Time: tt.slot, Guests: tt.guests}, now)
			if tt.errorStatus > 0 {
				expectStatus(t, err, tt.errorStatus)
				if len(state.Reservations) != 0 {
					t.Fatal("invalid booking persisted")
				}
			} else if err != nil || res.TableID != tt.wantTable || res.Status != "confirmed" {
				t.Fatalf("booking = %+v, %v", res, err)
			}
		})
	}
}

func TestBookingCollisionEditAndCancel(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	state := bookingState{map[string]Table{"a": {ID: "a", Active: true, Capacity: 6}}, map[string]Reservation{}}
	candidate := Reservation{ID: "r1", Date: "2026-12-03", Time: "12:00", Guests: 2}
	res, err := Book(&state, candidate, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Book(&state, candidate, now); err != nil {
		t.Fatalf("editing own booking: %v", err)
	}
	candidate.ID = "r2"
	_, err = Book(&state, candidate, now)
	expectStatus(t, err, 409)
	res.Status = "cancelled"
	state.Reservations[res.ID] = res
	if _, err := Book(&state, candidate, now); err != nil {
		t.Fatalf("slot did not reopen: %v", err)
	}
}

func TestOrderStatuses(t *testing.T) {
	for _, tt := range []struct {
		from, to string
		allowed  bool
	}{
		{"created", "paid", true}, {"paid", "confirmed", true}, {"confirmed", "cooking", true},
		{"cooking", "ready", true}, {"ready", "served", true}, {"served", "closed", true},
		{"created", "cancelled", true}, {"confirmed", "cancelled", true},
		{"created", "confirmed", false}, {"cooking", "cancelled", false}, {"ready", "paid", false},
		{"closed", "cooking", false}, {"paid", "paid", false}, {"created", "unknown", false},
	} {
		t.Run(tt.from+"/"+tt.to, func(t *testing.T) {
			order := OrderRecord{Status: tt.from}
			err := advanceOrder(&order, tt.to, time.Unix(1, 0))
			if !tt.allowed {
				expectStatus(t, err, 409)
				if order.Status != tt.from || len(order.History) != 0 {
					t.Fatal("invalid transition changed history or status")
				}
				return
			}
			if err != nil || order.Status != tt.to || len(order.History) != 1 || order.History[0].Status != tt.to {
				t.Fatalf("advance = %+v, %v", order, err)
			}
		})
	}
}

func TestOrderPriceSnapshot(t *testing.T) {
	items := []LineInput{{"first", 2}, {"second", 1}}
	menu := map[string]Dish{
		"first":  {Name: "Паста", Price: 50001, Available: true},
		"second": {Name: "Тарт", Price: 34999, Available: true},
	}
	lines, total, err := makeLines(items, menu)
	if err != nil || total != 135001 || lines[0].Name != "Паста" || lines[0].Price != 50001 {
		t.Fatalf("snapshot = %v / %d / %v", lines, total, err)
	}
	delete(menu, "second")
	_, _, err = makeLines(items, menu)
	expectStatus(t, err, 409)
}

func TestWebhookSignature(t *testing.T) {
	now := time.Unix(1700000000, 0)
	data := []byte(`{"amount":7000}`)
	signature := fmt.Sprintf("t=%d,v1=%s", now.Unix(), webhookSignature("secret", now.Unix(), data))
	if !verifyWebhook("secret", signature, data, now) {
		t.Fatal("valid signed webhook rejected")
	}
	if verifyWebhook("secret", signature, []byte(`{"amount":1}`), now) ||
		verifyWebhook("secret", signature, data, now.Add(6*time.Minute)) ||
		verifyWebhook("secret", "x", data, now) {
		t.Fatal("modified, stale, or malformed webhook accepted")
	}
}

func TestWebhookAppliesOnce(t *testing.T) {
	state := paymentState{Payments: map[string]PaymentRecord{"p": {ID: "p", OrderID: "o", Amount: 500, Status: "pending"}}}
	event := paymentWebhook{ID: "cat-1", PaymentID: "p", Amount: 501, Result: "succeeded"}
	_, err := applyPaymentWebhook(&state, event)
	expectStatus(t, err, 400)
	event.Amount = 500
	events, err := applyPaymentWebhook(&state, event)
	if err != nil || len(events) != 1 || events[0].Key != "o" || state.Payments["p"].Status != "succeeded" {
		t.Fatalf("apply webhook produced %v, %v", events, err)
	}
	events, err = applyPaymentWebhook(&state, event)
	if err != nil || len(events) != 0 {
		t.Fatalf("duplicate webhook produced %v, %v", events, err)
	}
}

func TestTicketReadyAfterEveryDish(t *testing.T) {
	order := OrderRecord{ID: "order", Items: []Line{
		{LineInput: LineInput{DishID: "fast", Quantity: 1}, Minutes: 5},
		{LineInput: LineInput{DishID: "slow", Quantity: 2}, Minutes: 30},
	}}
	ticket := newTicket(order, time.Now())
	if ticket.Minutes != 30 || ticket.Items[0].DishID != "slow" {
		t.Fatalf("incorrect priority: %v", ticket)
	}
	_, err := progressTicket(&ticket, "prepare", "fast")
	expectStatus(t, err, 409)
	events, err := progressTicket(&ticket, "start", "")
	if err != nil || len(events) != 1 || events[0].Type != "order.cooking" {
		t.Fatalf("start: %v, %v", events, err)
	}
	events, err = progressTicket(&ticket, "prepare", "fast")
	if err != nil || len(events) != 1 || ticket.Status != "cooking" {
		t.Fatalf("early finish: %v, %v", events, err)
	}
	events, err = progressTicket(&ticket, "prepare", "slow")
	if err != nil || len(events) != 2 || events[1].Type != "order.ready" || ticket.Status != "ready" {
		t.Fatalf("final finish: %v, %v", events, err)
	}
}
