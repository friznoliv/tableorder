package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Client struct {
	URLs map[string]string
	Key  string
	HTTP *http.Client
}

func NewClient(urls map[string]string, key string) Client {
	return Client{urls, key, &http.Client{Timeout: 3 * time.Second}}
}

func (c Client) Call(ctx context.Context, service, method, path string, input, output any) error {
	base := c.URLs[service]
	if base == "" {
		return Problem(503, "Сервис временно недоступен")
	}
	var body []byte
	if input != nil {
		var err error
		body, err = json.Marshal(input)
		if err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(base, "/")+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Key", c.Key)
	res, err := c.HTTP.Do(req)
	if err != nil {
		return Problem(503, "Сервис временно недоступен")
	}
	defer res.Body.Close()
	decoder := json.NewDecoder(io.LimitReader(res.Body, 2<<20))
	if res.StatusCode >= 400 {
		var problem struct{ Error string }
		if decoder.Decode(&problem) != nil || problem.Error == "" {
			problem.Error = fmt.Sprintf("Ошибка сервиса %s", service)
		}
		return Problem(res.StatusCode, problem.Error)
	}
	if output == nil {
		return nil
	}
	return decoder.Decode(output)
}

func (c Client) SendWebhook(ctx context.Context, raw []byte, signature string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.URLs["payment"]+"/v1/payments/webhook", bytes.NewReader(raw))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-TableOrder-Signature", signature)
	res, err := c.HTTP.Do(req)
	if err != nil {
		return Problem(503, "Тестовый провайдер не отвечает")
	}
	defer res.Body.Close()
	if res.StatusCode != 204 {
		return Problem(res.StatusCode, "Уведомление об оплате отклонено")
	}
	return nil
}
