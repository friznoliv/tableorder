package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"
)

type Event struct {
	ID    string          `json:"id"`
	Topic string          `json:"topic"`
	Type  string          `json:"type"`
	Key   string          `json:"key"`
	Data  json.RawMessage `json:"data"`
	At    time.Time       `json:"at"`
}

func NewEvent(topic, kind, key string, data any) Event {
	payload, err := json.Marshal(data)
	if err != nil {
		panic(fmt.Sprintf("serialize event %s: %v", kind, err))
	}
	return Event{uuid.NewString(), topic, kind, key, payload, time.Now().UTC()}
}

type snapshot[T any] struct {
	Data  T               `json:"data"`
	Inbox map[string]bool `json:"inbox"`
}

type Store[T any] struct {
	db      *sql.DB
	mu      sync.Mutex
	state   []byte
	pending []Event
}

func OpenStore[T any](ctx context.Context, dsn string, initial T) (*Store[T], error) {
	data, err := json.Marshal(snapshot[T]{Data: initial, Inbox: map[string]bool{}})
	if err != nil {
		return nil, err
	}
	s := &Store[T]{state: data}
	if dsn == "" {
		return s, nil
	}
	s.db, err = sql.Open("pgx", dsn)
	if err != nil {
		return nil, err
	}
	s.db.SetMaxOpenConns(12)
	s.db.SetMaxIdleConns(4)
	err = s.install(ctx, data)
	if err != nil {
		s.db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store[T]) install(ctx context.Context, data []byte) error {
	if _, err := s.db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS service_state (
			id bool PRIMARY KEY DEFAULT true CHECK (id), body jsonb NOT NULL
		);
		CREATE TABLE IF NOT EXISTS event_outbox (
			sequence bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
			id uuid UNIQUE NOT NULL, body jsonb NOT NULL
		);
		
	`); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, "INSERT INTO service_state (body) VALUES ($1) ON CONFLICT DO NOTHING", data)
	return err
}

// Configure installs a domain-owned database constraint or projection.
func (s *Store[T]) Configure(ctx context.Context, migration string) error {
	if s.db == nil {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(230051)"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, migration); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store[T]) Close() {
	if s.db != nil {
		s.db.Close()
	}
}

func (s *Store[T]) Read(ctx context.Context) (T, error) {
	var data []byte
	var state snapshot[T]
	if s.db != nil {
		if err := s.db.QueryRowContext(ctx, "SELECT body FROM service_state WHERE id").Scan(&data); err != nil {
			return state.Data, err
		}
	} else {
		s.mu.Lock()
		data = s.state
		s.mu.Unlock()
	}
	err := json.Unmarshal(data, &state)
	return state.Data, err
}

type Change[T any] func(*T) ([]Event, error)

func (s *Store[T]) Update(ctx context.Context, change Change[T]) error {
	return s.apply(ctx, "", change)
}

func (s *Store[T]) Consume(ctx context.Context, event Event, change Change[T]) error {
	return s.apply(ctx, event.ID, change)
}

func mutate[T any](data []byte, eventID string, change Change[T]) ([]byte, []Event, error) {
	var state snapshot[T]
	if err := json.Unmarshal(data, &state); err != nil {
		return nil, nil, err
	}
	if eventID != "" && state.Inbox[eventID] {
		return nil, nil, nil
	}
	events, err := change(&state.Data)
	if err != nil {
		return nil, nil, err
	}
	if eventID != "" {
		state.Inbox[eventID] = true
	}
	updated, err := json.Marshal(state)
	return updated, events, err
}

func (s *Store[T]) apply(ctx context.Context, eventID string, change Change[T]) error {
	if s.db == nil {
		s.mu.Lock()
		defer s.mu.Unlock()
		state, events, err := mutate(s.state, eventID, change)
		if state != nil && err == nil {
			s.state = state
			s.pending = append(s.pending, events...)
		}
		return err
	}
	for i := 0; i < 7; i++ {
		err := s.sqlChange(ctx, eventID, change)
		var failure *pgconn.PgError
		if !errors.As(err, &failure) || failure.Code != "40001" {
			return err
		}
		if !Until(ctx, time.Duration(i+1)*8*time.Millisecond) {
			return ctx.Err()
		}
	}
	return Problem(503, "Конкурирующие изменения. Повторите запрос")
}

func (s *Store[T]) sqlChange(ctx context.Context, eventID string, change Change[T]) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var data []byte
	if err := tx.QueryRowContext(ctx, "SELECT body FROM service_state WHERE id FOR UPDATE").Scan(&data); err != nil {
		return err
	}
	state, events, err := mutate(data, eventID, change)
	if err != nil || state == nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE service_state SET body=$1 WHERE id", state); err != nil {
		return err
	}
	for _, event := range events {
		payload, err := json.Marshal(event)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO event_outbox (id, body) VALUES ($1,$2)", event.ID, payload); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Flush acknowledges publication only after the broker accepts the event.
func (s *Store[T]) Flush(ctx context.Context, publish func(context.Context, Event) error) error {
	if s.db == nil {
		s.mu.Lock()
		if len(s.pending) == 0 {
			s.mu.Unlock()
			return nil
		}
		event := s.pending[0]
		s.mu.Unlock()
		if err := publish(ctx, event); err != nil {
			return err
		}
		s.mu.Lock()
		s.pending = s.pending[1:]
		s.mu.Unlock()
		return nil
	}

	// Lock only the outbox row during publish so replicating a publisher preserves event order.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var raw []byte
	err = tx.QueryRowContext(ctx, "SELECT body FROM event_outbox ORDER BY sequence LIMIT 1 FOR UPDATE").Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var event Event
	if err := json.Unmarshal(raw, &event); err != nil {
		return err
	}
	if err := publish(ctx, event); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM event_outbox WHERE id=$1", event.ID); err != nil {
		return err
	}
	return tx.Commit()
}
