package services

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/friznoliv/tableorder/internal/platform"
	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/structpb"
)

type Table struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Hall     string `json:"hall"`
	Capacity int    `json:"capacity"`
	Active   bool   `json:"active"`
}

type Reservation struct {
	ID      string `json:"id"`
	UserID  string `json:"user_id"`
	TableID string `json:"table_id"`
	Date    string `json:"date"`
	Time    string `json:"time"`
	Guests  int    `json:"guests"`
	Status  string `json:"status"`
}

type bookingState struct {
	Tables       map[string]Table
	Reservations map[string]Reservation
}

var slots = []string{"12:00", "14:00", "16:00", "18:00", "20:00", "22:00"}

func seededTables() map[string]Table {
	// Stable identifiers let fixtures remain valid on reopen.
	tables := map[string]Table{}
	for i, seats := range []int{2, 2, 4, 4, 4, 6, 8} {
		hall := "Основной зал"
		if i >= 4 {
			hall = "Терраса"
		}
		id := fmt.Sprintf("82938368-d1a6-42c5-ab7d-%012d", i+1)
		tables[id] = Table{id, fmt.Sprintf("Стол %02d", i+1), hall, seats, true}
	}
	return tables
}

func checkSlot(date, slot string, guests int, now time.Time) error {
	found := false
	for _, value := range slots {
		found = found || slot == value
	}
	at, err := time.ParseInLocation("2006-01-02 15:04", date+" "+slot, now.Location())
	if !found || err != nil || !at.After(now) || at.After(now.AddDate(0, 0, 60)) || guests < 1 || guests > 12 {
		return platform.Problem(400, "Выберите свободное время на ближайшие 60 дней и укажите число гостей")
	}
	return nil
}

func availability(state bookingState, date, slot string, guests int, except string) []Table {
	occupied := map[string]bool{}
	for _, res := range state.Reservations {
		if res.ID != except && res.Status == "confirmed" && res.Date == date && res.Time == slot {
			occupied[res.TableID] = true
		}
	}
	list := make([]Table, 0)
	for _, table := range state.Tables {
		if table.Active && table.Capacity >= guests && !occupied[table.ID] {
			list = append(list, table)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Capacity != list[j].Capacity {
			return list[i].Capacity < list[j].Capacity
		}
		if list[i].Name != list[j].Name {
			return list[i].Name < list[j].Name
		}
		return list[i].ID < list[j].ID
	})
	return list
}

func Book(state *bookingState, candidate Reservation, now time.Time) (Reservation, error) {
	if err := checkSlot(candidate.Date, candidate.Time, candidate.Guests, now); err != nil {
		return Reservation{}, err
	}
	for _, table := range availability(*state, candidate.Date, candidate.Time, candidate.Guests, candidate.ID) {
		if candidate.TableID == table.ID || candidate.TableID == "" {
			candidate.TableID = table.ID
			candidate.Status = "confirmed"
			state.Reservations[candidate.ID] = candidate
			return candidate, nil
		}
	}
	return Reservation{}, platform.Problem(409, "Столик уже занят или не подходит по вместимости")
}

const reservationConstraint = `
	CREATE TABLE IF NOT EXISTS reserved_slots (
		reservation_id uuid PRIMARY KEY,
		table_id uuid NOT NULL,
		res_date date NOT NULL,
		time_from time NOT NULL,
		UNIQUE (table_id, res_date, time_from)
	);
	CREATE OR REPLACE FUNCTION update_reserved_slots() RETURNS trigger AS $booking$
	BEGIN
		DELETE FROM reserved_slots AS slots
		WHERE NOT EXISTS (
			SELECT FROM jsonb_each(NEW.body->'data'->'Reservations') AS item
			WHERE item.key = slots.reservation_id::text AND item.value->>'status' = 'confirmed'
			  AND (item.value->>'table_id')::uuid = slots.table_id
			  AND (item.value->>'date')::date = slots.res_date
			  AND (item.value->>'time')::time = slots.time_from
		);
		INSERT INTO reserved_slots (reservation_id, table_id, res_date, time_from)
		SELECT item.key::uuid, (item.value->>'table_id')::uuid,
		       (item.value->>'date')::date, (item.value->>'time')::time
		FROM jsonb_each(NEW.body->'data'->'Reservations') AS item
		WHERE item.value->>'status' = 'confirmed'
		ON CONFLICT (reservation_id) DO NOTHING;
		RETURN NEW;
	END;
	$booking$ LANGUAGE plpgsql;
	CREATE OR REPLACE TRIGGER refresh_reserved_slots
	AFTER UPDATE ON service_state
	FOR EACH ROW EXECUTE FUNCTION update_reserved_slots();
	UPDATE service_state SET body = body WHERE id;
`

func Booking(ctx context.Context, cfg Config) (Service, error) {
	initial := bookingState{seededTables(), map[string]Reservation{}}
	svc, db, err := setup(ctx, cfg, initial)
	if err != nil {
		return svc, err
	}
	if err := db.Configure(ctx, reservationConstraint); err != nil {
		db.Close()
		return Service{}, err
	}
	now := func() time.Time { return time.Now().In(location(cfg.Location)) }
	svc.Mux.HandleFunc("GET /v1/reservations/availability", func(w http.ResponseWriter, r *http.Request) {
		date := r.URL.Query().Get("date")
		guests, countErr := strconv.Atoi(r.URL.Query().Get("guests"))
		if _, err := time.Parse("2006-01-02", date); err != nil || countErr != nil || guests < 1 || guests > 12 {
			platform.Fail(w, platform.Problem(400, "Укажите дату и число гостей"))
			return
		}
		state, err := db.Read(r.Context())
		if err != nil {
			platform.Fail(w, err)
			return
		}
		type timeslot struct {
			Time   string  `json:"time"`
			Tables []Table `json:"tables"`
		}
		result := make([]timeslot, 0)
		except := r.URL.Query().Get("reservation_id")
		if except != "" {
			claims, err := cfg.Auth.Claims(r)
			if res, found := state.Reservations[except]; err != nil || !found ||
				(res.UserID != claims.Subject && !staff(claims.Role)) {
				except = ""
			}
		}
		today := now()
		for _, slot := range slots {
			if checkSlot(date, slot, guests, today) == nil {
				result = append(result, timeslot{slot, availability(state, date, slot, guests, except)})
			}
		}
		platform.JSON(w, 200, result)
	})
	svc.Mux.HandleFunc("GET /v1/reservations", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := cfg.Auth.Require(w, r)
		if !ok {
			return
		}
		state, err := db.Read(r.Context())
		list := make([]Reservation, 0)
		for _, res := range state.Reservations {
			if res.UserID == claims.Subject || staff(claims.Role) {
				list = append(list, res)
			}
		}
		sort.Slice(list, func(i, j int) bool {
			return list[i].Date+list[i].Time+list[i].ID > list[j].Date+list[j].Time+list[j].ID
		})
		respond(w, 200, list, err)
	})
	upsert := func(w http.ResponseWriter, r *http.Request) {
		claims, ok := cfg.Auth.Require(w, r)
		if !ok {
			return
		}
		var input struct {
			TableID string `json:"table_id"`
			Date    string `json:"date"`
			Time    string `json:"time"`
			Guests  int    `json:"guests"`
		}
		if !platform.Decode(w, r, &input) {
			return
		}
		id := r.PathValue("id")
		status, event := 200, "reservation.updated"
		if id == "" {
			id, status, event = uuid.NewString(), 201, "reservation.created"
		}
		userID := claims.Subject
		var res Reservation
		err := db.Update(r.Context(), func(state *bookingState) ([]platform.Event, error) {
			if status == 200 {
				old, found := state.Reservations[id]
				if !found || (old.UserID != claims.Subject && !staff(claims.Role)) {
					return nil, noRecord("Запрос на бронь")
				}
				if old.Status != "confirmed" {
					return nil, platform.Problem(409, "Эту бронь уже нельзя изменить")
				}
				userID = old.UserID
			}
			var err error
			res, err = Book(state, Reservation{id, userID, input.TableID, input.Date, input.Time, input.Guests, ""}, now())
			if err != nil {
				return nil, err
			}
			return []platform.Event{platform.NewEvent(reservationsTopic, event, res.ID, res)}, nil
		})
		respond(w, status, res, err)
	}
	svc.Mux.HandleFunc("POST /v1/reservations", upsert)
	svc.Mux.HandleFunc("PATCH /v1/reservations/{id}", upsert)
	svc.Mux.HandleFunc("DELETE /v1/reservations/{id}", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := cfg.Auth.Require(w, r)
		if !ok {
			return
		}
		err := db.Update(r.Context(), func(state *bookingState) ([]platform.Event, error) {
			res, found := state.Reservations[r.PathValue("id")]
			if !found || (res.UserID != claims.Subject && !staff(claims.Role)) {
				return nil, noRecord("Запрос на бронь")
			}
			if res.Status == "cancelled" {
				return nil, nil
			}
			res.Status = "cancelled"
			state.Reservations[res.ID] = res
			return []platform.Event{platform.NewEvent(reservationsTopic, "reservation.cancelled", res.ID, res)}, nil
		})
		respond(w, 204, nil, err)
	})
	svc.Handler = platform.RPCHandler(svc.Mux, "Booking", "AttachReservation", cfg.Auth.Internal,
		func(ctx context.Context, input *structpb.Struct) (*structpb.Struct, error) {
			state, err := db.Read(ctx)
			if err != nil {
				return nil, err
			}
			res, found := state.Reservations[input.Fields["id"].GetStringValue()]
			if !found || res.Status != "confirmed" || res.UserID != input.Fields["user"].GetStringValue() {
				return nil, noRecord("Запрос на бронь")
			}
			return platform.Struct(res)
		})

	svc.Mux.HandleFunc("GET /v1/booking/tables", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := cfg.Auth.Require(w, r, "admin", "manager"); !ok {
			return
		}
		state, err := db.Read(r.Context())
		list := make([]Table, 0, len(state.Tables))
		for _, table := range state.Tables {
			list = append(list, table)
		}
		sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
		respond(w, 200, list, err)
	})
	setTable := func(w http.ResponseWriter, r *http.Request) {
		if _, ok := cfg.Auth.Require(w, r, "admin", "manager"); !ok {
			return
		}
		var input Table
		if !platform.Decode(w, r, &input) {
			return
		}
		input.Name, input.Hall = strings.TrimSpace(input.Name), strings.TrimSpace(input.Hall)
		if input.Name == "" || input.Hall == "" || len(input.Name) > 80 || len(input.Hall) > 80 ||
			input.Capacity < 1 || input.Capacity > 12 {
			platform.Fail(w, platform.Problem(400, "Укажите стол, зал и вместимость от 1 до 12 гостей"))
			return
		}
		input.ID = r.PathValue("id")
		status := 200
		if input.ID == "" {
			input.ID, status = uuid.NewString(), 201
		}
		err := db.Update(r.Context(), func(state *bookingState) ([]platform.Event, error) {
			if _, found := state.Tables[input.ID]; status == 200 && !found {
				return nil, noRecord("Столик")
			}
			for _, booked := range state.Reservations {
				if booked.TableID == input.ID && booked.Status == "confirmed" &&
					checkSlot(booked.Date, booked.Time, booked.Guests, now()) == nil &&
					(!input.Active || input.Capacity < booked.Guests) {
					return nil, platform.Problem(409, "Сначала перенесите или отмените будущие брони столика")
				}
			}
			state.Tables[input.ID] = input
			return nil, nil
		})
		respond(w, status, input, err)
	}
	svc.Mux.HandleFunc("POST /v1/booking/tables", setTable)
	svc.Mux.HandleFunc("PUT /v1/booking/tables/{id}", setTable)
	return svc, nil
}
