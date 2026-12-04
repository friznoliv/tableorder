package platform

import (
	"context"
	"errors"
	"testing"
)

func TestStateAndOutboxCommitTogether(t *testing.T) {
	ctx := context.Background()
	db, err := OpenStore(ctx, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	input := NewEvent("orders.events", "order.created", "id", "data")
	rejected := errors.New("validation")
	err = db.Update(ctx, func(value *int) ([]Event, error) {
		*value++
		return []Event{input}, rejected
	})
	if !errors.Is(err, rejected) {
		t.Fatal(err)
	}
	if value, _ := db.Read(ctx); value != 0 {
		t.Fatal("state was partially committed")
	}
	err = db.Flush(ctx, func(_ context.Context, _ Event) error {
		t.Fatal("event was partially committed")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Update(ctx, func(value *int) ([]Event, error) {
		*value++
		return []Event{input}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Flush(ctx, func(_ context.Context, item Event) error { return rejected }); !errors.Is(err, rejected) {
		t.Fatal(err)
	}
	if err := db.Flush(ctx, func(_ context.Context, item Event) error {
		if item.ID != input.ID {
			t.Fatalf("wrong pending event: %v", item)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(db.pending) != 0 {
		t.Fatal("outbox entry was not acknowledged")
	}
}

func TestDuplicateConsumerIsIdempotent(t *testing.T) {
	ctx := context.Background()
	db, err := OpenStore(ctx, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	event := NewEvent("payments.events", "payment.succeeded", "id", "data")
	for i := 0; i < 2; i++ {
		if err := db.Consume(ctx, event, func(value *int) ([]Event, error) {
			*value++
			return nil, nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if count, _ := db.Read(ctx); count != 1 {
		t.Fatalf("handled event %d times", count)
	}
}
