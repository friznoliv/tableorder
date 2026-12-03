package services

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/friznoliv/tableorder/internal/platform"
	"github.com/google/uuid"
)

type PaymentRecord struct {
	ID      string    `json:"id"`
	OrderID string    `json:"order_id"`
	UserID  string    `json:"user_id"`
	Amount  int64     `json:"amount"`
	Status  string    `json:"status"`
	At      time.Time `json:"at"`
}

type paymentState struct {
	Payments map[string]PaymentRecord
	Active   map[string]string
	Void     map[string]bool
}

type paymentWebhook struct {
	ID        string `json:"id"`
	PaymentID string `json:"payment_id"`
	Amount    int64  `json:"amount"`
	Result    string `json:"result"`
}

func webhookSignature(secret string, timestamp int64, raw []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	fmt.Fprintf(mac, "%d.", timestamp)
	mac.Write(raw)
	return hex.EncodeToString(mac.Sum(nil))
}

func verifyWebhook(secret, signature string, raw []byte, now time.Time) bool {
	parts := strings.Split(signature, ",")
	if len(parts) != 2 || !strings.HasPrefix(parts[0], "t=") || !strings.HasPrefix(parts[1], "v1=") {
		return false
	}
	timestamp, err := strconv.ParseInt(strings.TrimPrefix(parts[0], "t="), 10, 64)
	if err != nil || timestamp < now.Add(-5*time.Minute).Unix() || timestamp > now.Add(5*time.Minute).Unix() {
		return false
	}
	got, err := hex.DecodeString(strings.TrimPrefix(parts[1], "v1="))
	want, _ := hex.DecodeString(webhookSignature(secret, timestamp, raw))
	return secret != "" && err == nil && hmac.Equal(got, want)
}

func applyPaymentWebhook(state *paymentState, input paymentWebhook) ([]platform.Event, error) {
	payment, found := state.Payments[input.PaymentID]
	if !found {
		return nil, noRecord("Платёж")
	}
	if payment.Amount != input.Amount || (input.Result != "succeeded" && input.Result != "failed") {
		return nil, platform.Problem(400, "Неверная сумма или состояние платежа")
	}
	if payment.Status != "pending" {
		return nil, nil
	}
	payment.Status = input.Result
	state.Payments[payment.ID] = payment
	return []platform.Event{platform.NewEvent(paymentsTopic, "payment."+input.Result, payment.OrderID, payment)}, nil
}

func Payment(ctx context.Context, cfg Config) (Service, error) {
	initial := paymentState{map[string]PaymentRecord{}, map[string]string{}, map[string]bool{}}
	svc, db, err := setup(ctx, cfg, initial)
	if err != nil {
		return svc, err
	}
	svc.Mux.HandleFunc("POST /v1/payments", func(w http.ResponseWriter, r *http.Request) {
		claims, ok := cfg.Auth.Require(w, r)
		if !ok {
			return
		}
		var input struct {
			OrderID string `json:"order_id"`
		}
		if !platform.Decode(w, r, &input) {
			return
		}
		if _, err := uuid.Parse(input.OrderID); err != nil {
			platform.Fail(w, platform.Problem(400, "Укажите заказ для оплаты"))
			return
		}
		var order OrderRecord
		err := cfg.Client.Call(r.Context(), "order", "GET",
			"/internal/order/"+input.OrderID+"?user="+url.QueryEscape(claims.Subject), nil, &order)
		if err != nil {
			platform.Fail(w, err)
			return
		}
		var payment PaymentRecord
		err = db.Update(r.Context(), func(state *paymentState) ([]platform.Event, error) {
			previous := state.Payments[state.Active[order.ID]]
			switch {
			case state.Void[order.ID] || order.Status == "cancelled":
				return nil, platform.Problem(409, "Заказ отменён")
			case previous.Status == "pending" || previous.Status == "succeeded":
				payment = previous
				return nil, nil
			case order.Status != "created":
				return nil, platform.Problem(409, "Заказ уже обработан")
			}
			payment = PaymentRecord{uuid.NewString(), order.ID, order.UserID, order.Total, "pending", time.Now().UTC()}
			state.Payments[payment.ID] = payment
			state.Active[order.ID] = payment.ID
			return nil, nil
		})
		respond(w, 200, payment, err)
	})
	svc.Mux.HandleFunc("POST /v1/payments/webhook", func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16<<10))
		if err != nil {
			platform.Fail(w, platform.Problem(400, "Повреждённое сообщение"))
			return
		}
		if !verifyWebhook(cfg.WebhookKey, r.Header.Get("X-TableOrder-Signature"), raw, time.Now()) {
			platform.Fail(w, platform.Problem(401, "Недействительная подпись"))
			return
		}
		var input paymentWebhook
		if err := json.Unmarshal(raw, &input); err != nil || input.ID == "" {
			platform.Fail(w, platform.Problem(400, "Повреждённое сообщение"))
			return
		}
		err = applyWebhook(r.Context(), db, input)
		respond(w, 204, nil, err)
	})
	if cfg.Demo {
		svc.Mux.HandleFunc("POST /v1/payments/{id}/demo", func(w http.ResponseWriter, r *http.Request) {
			claims, ok := cfg.Auth.Require(w, r)
			if !ok {
				return
			}
			var input struct {
				Result string `json:"result"`
			}
			if !platform.Decode(w, r, &input) {
				return
			}
			state, err := db.Read(r.Context())
			payment, found := state.Payments[r.PathValue("id")]
			if err != nil || !found || payment.UserID != claims.Subject {
				if err == nil {
					err = noRecord("Платёж")
				}
				platform.Fail(w, err)
				return
			}
			// The development provider can be driven without payment credentials.
			event := paymentWebhook{"demo-" + payment.ID + "-" + input.Result, payment.ID, payment.Amount, input.Result}
			raw, _ := json.Marshal(event)
			seconds := time.Now().Unix()
			signature := fmt.Sprintf("t=%d,v1=%s", seconds, webhookSignature(cfg.WebhookKey, seconds, raw))
			err = cfg.Client.SendWebhook(r.Context(), raw, signature)
			respond(w, 204, nil, err)
		})
	}
	svc.Topics = []string{ordersTopic}
	svc.Consume = func(ctx context.Context, event platform.Event) error {
		if event.Type != "order.cancelled" {
			return nil
		}
		return db.Consume(ctx, event, func(state *paymentState) ([]platform.Event, error) {
			state.Void[event.Key] = true
			payment := state.Payments[state.Active[event.Key]]
			switch payment.Status {
			case "succeeded":
				payment.Status = "refunded"
				state.Payments[payment.ID] = payment
				return []platform.Event{platform.NewEvent(paymentsTopic, "refund.completed", payment.OrderID, payment)}, nil
			case "pending":
				payment.Status = "cancelled"
				state.Payments[payment.ID] = payment
			}
			return nil, nil
		})
	}
	return svc, nil
}

func applyWebhook(ctx context.Context, db *platform.Store[paymentState], webhook paymentWebhook) error {
	event := platform.Event{ID: "provider:" + webhook.ID}
	return db.Consume(ctx, event, func(state *paymentState) ([]platform.Event, error) {
		return applyPaymentWebhook(state, webhook)
	})
}
