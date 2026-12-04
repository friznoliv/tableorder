package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/friznoliv/tableorder/internal/platform"
	"github.com/friznoliv/tableorder/internal/runtime"
	"github.com/friznoliv/tableorder/internal/services"
	"github.com/google/uuid"
)

const testPassword = "TableOrder!25"

type apiClient struct {
	base  string
	token string
}

type response struct {
	status int
	raw    []byte
	err    error
}

func (c apiClient) request(method, path string, body any) response {
	var payload []byte
	if body != nil {
		payload, _ = json.Marshal(body)
	}
	req, err := http.NewRequest(method, c.base+"/v1/"+path, bytes.NewReader(payload))
	if err != nil {
		return response{err: err}
	}
	req.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	client := &http.Client{Timeout: 8 * time.Second}
	res, err := client.Do(req)
	if err != nil {
		return response{err: err}
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	return response{res.StatusCode, data, err}
}

func (r response) expect(t *testing.T, status int, out any) {
	t.Helper()
	if r.err != nil || r.status != status {
		t.Fatalf("status %d, want %d. Body: %s. Error: %v", r.status, status, r.raw, r.err)
	}
	if out != nil {
		if err := json.Unmarshal(r.raw, out); err != nil {
			t.Fatalf("decode %q: %v", r.raw, err)
		}
	}
}

func app(t *testing.T) string {
	t.Helper()
	if address := os.Getenv("TABLEORDER_API_URL"); address != "" {
		return address
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	names := []string{"identity", "menu", "booking", "order", "payment", "kitchen", "notification", "loyalty", "analytics"}
	urls := map[string]string{}
	servers := map[string]*httptest.Server{}
	for _, name := range names {
		server := httptest.NewUnstartedServer(nil)
		servers[name] = server
		urls[name] = "http://" + server.Listener.Addr().String()
		t.Cleanup(server.Close)
	}
	bus := platform.NewBus(nil)
	t.Cleanup(bus.Close)
	auth := platform.Auth{Secret: []byte("only-for-automated-tests-very-long-secret"), Internal: "only-for-automated-tests-internal-secret"}
	rpc, err := platform.NewRPC(urls, auth.Internal)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(rpc.Close)
	cfg := services.Config{
		Auth: auth, Client: platform.NewClient(urls, auth.Internal), RPC: rpc, Demo: true,
		AdminEmail: "admin@tableorder.test", AdminPass: testPassword, CookEmail: "cook@tableorder.test", CookPass: testPassword,
		WebhookKey: "only-for-automated-tests-webhook-secret", Origins: []string{"http://127.0.0.1:3000"},
	}
	var servicesToFlush []services.Service
	for _, name := range names {
		service, err := services.Builders[name](ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(service.Close)
		server := servers[name]
		server.Config.Handler = service.Handler
		server.Config.Protocols = platform.Protocols()
		server.Start()
		if service.Consume != nil {
			bus.Subscribe(ctx, name, service.Topics, service.Consume)
		}
		servicesToFlush = append(servicesToFlush, service)
	}
	var workers sync.WaitGroup
	for _, service := range servicesToFlush {
		workers.Go(func() {
			for platform.Until(ctx, 15*time.Millisecond) {
				_ = service.Flush(ctx, bus.Publish)
			}
		})
	}
	gateway, err := runtime.Gateway(auth, urls)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(gateway)
	t.Cleanup(server.Close)
	t.Cleanup(func() { cancel(); workers.Wait() })
	return server.URL
}

func register(t *testing.T, c apiClient) (apiClient, string) {
	t.Helper()
	var session struct {
		Access  string `json:"access_token"`
		Refresh string `json:"refresh_token"`
	}
	c.request("POST", "auth/register", map[string]string{
		"name": "Гость теста", "email": uuid.NewString() + "@tableorder.test", "password": testPassword,
	}).expect(t, 201, &session)
	c.token = session.Access
	return c, session.Refresh
}

func signIn(t *testing.T, c apiClient, email string) apiClient {
	t.Helper()
	var session struct {
		Access string `json:"access_token"`
	}
	c.request("POST", "auth/login", map[string]string{"email": email, "password": testPassword}).expect(t, 200, &session)
	c.token = session.Access
	return c
}

func spin(t *testing.T, description string, check func() bool) {
	t.Helper()
	for deadline := time.Now().Add(25 * time.Second); time.Now().Before(deadline); {
		if check() {
			return
		}
		time.Sleep(120 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", description)
}

func TestRestaurantFlow(t *testing.T) {
	public := apiClient{base: app(t)}
	guest, refresh := register(t, public)
	guest2, _ := register(t, public)
	cook := signIn(t, public, "cook@tableorder.test")
	admin := signIn(t, public, "admin@tableorder.test")

	guest.request("GET", "analytics/summary", nil).expect(t, 403, nil)
	guest.request("GET", "kitchen/tickets", nil).expect(t, 403, nil)
	public.request("GET", "orders", nil).expect(t, 401, nil)
	public.request("POST", "payments/webhook", map[string]string{"id": "unsigned"}).expect(t, 401, nil)
	var renewed struct {
		Access string `json:"access_token"`
	}
	public.request("POST", "auth/refresh", map[string]string{"refresh_token": refresh}).expect(t, 200, &renewed)
	public.request("POST", "auth/refresh", map[string]string{"refresh_token": refresh}).expect(t, 401, nil)
	guest.token = renewed.Access

	var menu []services.Dish
	public.request("GET", "menu/dishes", nil).expect(t, 200, &menu)
	if len(menu) < 2 {
		t.Fatal("demo menu must have at least two dishes")
	}
	date := time.Now().UTC().AddDate(0, 0, 45).Format("2006-01-02")
	var slots []struct {
		Time   string           `json:"time"`
		Tables []services.Table `json:"tables"`
	}
	public.request("GET", "reservations/availability?date="+date+"&guests=2", nil).expect(t, 200, &slots)
	var tableID, slotTime string
	for _, slot := range slots {
		if len(slot.Tables) > 0 {
			tableID, slotTime = slot.Tables[0].ID, slot.Time
			break
		}
	}
	if tableID == "" {
		t.Fatal("test day has no tables")
	}
	payload := map[string]any{"table_id": tableID, "date": date, "time": slotTime, "guests": 2}
	const contenders = 10
	results := make(chan response, contenders)
	for i := 0; i < contenders; i++ {
		go func() { results <- guest.request("POST", "reservations", payload) }()
	}
	var reservation services.Reservation
	successes := 0
	for i := 0; i < contenders; i++ {
		res := <-results
		if res.status == 201 {
			res.expect(t, 201, &reservation)
			successes++
		} else {
			res.expect(t, 409, nil)
		}
	}
	if successes != 1 {
		t.Fatalf("%d bookings accepted for the same table and slot", successes)
	}

	items := []services.LineInput{{DishID: menu[0].ID, Quantity: 2}, {DishID: menu[1].ID, Quantity: 1}}
	guest.request("PUT", "cart", items).expect(t, 200, nil)
	var saved []services.LineInput
	guest.request("GET", "cart", nil).expect(t, 200, &saved)
	if len(saved) != 2 || saved[0] != items[0] {
		t.Fatalf("cart not persisted: %+v", saved)
	}
	orderInput := map[string]any{"items": items, "mode": "dine_in", "reservation_id": reservation.ID}
	guest2.request("POST", "orders", orderInput).expect(t, 404, nil)
	var order services.OrderRecord
	guest.request("POST", "orders", orderInput).expect(t, 201, &order)
	if order.Total != 2*menu[0].Price+menu[1].Price || order.Status != "created" {
		t.Fatalf("incorrect order snapshot: %+v", order)
	}
	guest2.request("GET", "orders/"+order.ID, nil).expect(t, 404, nil)

	wsctx, stop := context.WithTimeout(context.Background(), 85*time.Second)
	defer stop()
	headers := http.Header{"Authorization": {"Bearer " + guest.token}, "Origin": {"http://127.0.0.1:3000"}}
	ws, res, err := websocket.Dial(wsctx, "ws"+strings.TrimPrefix(public.base, "http")+"/v1/ws/orders/"+order.ID, &websocket.DialOptions{HTTPHeader: headers})
	if err != nil {
		t.Fatalf("connect to status WebSocket: %v (%v)", err, res)
	}
	defer ws.CloseNow()
	var received services.OrderRecord
	if err := wsjson.Read(wsctx, ws, &received); err != nil || received.Status != "created" {
		t.Fatalf("initial WebSocket status = %v, %v", received.Status, err)
	}

	var first, second services.PaymentRecord
	guest.request("POST", "payments", map[string]string{"order_id": order.ID}).expect(t, 200, &first)
	guest.request("POST", "payments", map[string]string{"order_id": order.ID}).expect(t, 200, &second)
	if first.ID != second.ID {
		t.Fatal("payment creation is not idempotent")
	}
	guest2.request("POST", "payments/"+first.ID+"/demo", map[string]string{"result": "succeeded"}).expect(t, 404, nil)
	guest.request("POST", "payments/"+first.ID+"/demo", map[string]string{"result": "failed"}).expect(t, 204, nil)
	spin(t, "failed payment", func() bool {
		guest.request("GET", "orders/"+order.ID, nil).expect(t, 200, &received)
		return received.PaymentStatus == "failed"
	})
	guest.request("POST", "payments", map[string]string{"order_id": order.ID}).expect(t, 200, &second)
	if first.ID == second.ID {
		t.Fatal("payment retry should create a new attempt")
	}
	for i := 0; i < 2; i++ {
		guest.request("POST", "payments/"+second.ID+"/demo", map[string]string{"result": "succeeded"}).expect(t, 204, nil)
	}
	var tickets []services.Ticket
	spin(t, "kitchen ticket after payment", func() bool {
		cook.request("GET", "kitchen/tickets", nil).expect(t, 200, &tickets)
		count := 0
		for _, ticket := range tickets {
			if ticket.ID == order.ID {
				count++
			}
		}
		return count == 1
	})
	ticketPath := "kitchen/tickets/" + order.ID
	cook.request("PATCH", ticketPath, map[string]string{"action": "start"}).expect(t, 200, nil)
	cook.request("PATCH", ticketPath, map[string]string{"action": "prepare", "dish_id": items[0].DishID}).expect(t, 200, nil)
	readyAt := time.Now()
	cook.request("PATCH", ticketPath, map[string]string{"action": "prepare", "dish_id": items[1].DishID}).expect(t, 200, nil)
	for received.Status != "ready" {
		if err := wsjson.Read(wsctx, ws, &received); err != nil {
			t.Fatalf("waiting for live order: %v", err)
		}
	}
	t.Logf("kitchen ready → guest WebSocket: %s", time.Since(readyAt).Round(time.Millisecond))
	admin.request("PATCH", "orders/"+order.ID, map[string]string{"status": "served"}).expect(t, 200, nil)
	admin.request("PATCH", "orders/"+order.ID, map[string]string{"status": "closed"}).expect(t, 200, nil)
	spin(t, "points after closing", func() bool {
		var points map[string]int64
		guest.request("GET", "loyalty", nil).expect(t, 200, &points)
		return points["points"] == order.Total/2000
	})
	var review services.Review
	guest.request("POST", "reviews", map[string]any{
		"order_id": order.ID, "dish_id": items[0].DishID, "stars": 5, "text": "Очень вкусно!",
	}).expect(t, 201, &review)
	admin.request("PATCH", "reviews/"+review.ID, map[string]string{"status": "approved"}).expect(t, 204, nil)
	var reviews []services.Review
	public.request("GET", "reviews?dish_id="+items[0].DishID, nil).expect(t, 200, &reviews)
	if len(reviews) == 0 || reviews[0].Author != "" {
		t.Fatal("approved review missing or leaks identity")
	}
	spin(t, "analytics projection", func() bool {
		var report services.Report
		admin.request("GET", "analytics/summary", nil).expect(t, 200, &report)
		return report.Orders > 0 && report.Revenue >= order.Total
	})

	// A paid order cancelled before cooking results in a single refund.
	guest.request("POST", "orders", map[string]any{"items": items, "mode": "pickup"}).expect(t, 201, &order)
	guest.request("POST", "payments", map[string]string{"order_id": order.ID}).expect(t, 200, &first)
	guest.request("POST", "payments/"+first.ID+"/demo", map[string]string{"result": "succeeded"}).expect(t, 204, nil)
	spin(t, "order confirmed before cancellation", func() bool {
		var state services.OrderRecord
		guest.request("GET", "orders/"+order.ID, nil).expect(t, 200, &state)
		return state.Status == "confirmed"
	})
	guest.request("PATCH", "orders/"+order.ID, map[string]string{"status": "cancelled"}).expect(t, 200, nil)
	spin(t, "refund after cancellation", func() bool {
		var state services.OrderRecord
		guest.request("GET", "orders/"+order.ID, nil).expect(t, 200, &state)
		return state.PaymentStatus == "refunded"
	})
	guest.request("DELETE", fmt.Sprintf("reservations/%s", reservation.ID), nil).expect(t, 204, nil)
}
