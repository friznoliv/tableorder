package runtime

import (
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/friznoliv/tableorder/internal/platform"
)

type rateBucket struct {
	Since time.Time
	Count int
}

type limiter struct {
	mu      sync.Mutex
	buckets map[string]rateBucket
	sweep   time.Time
}

func (l *limiter) allow(r *http.Request, max int) bool {
	key, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		key = r.RemoteAddr
	}
	if max < 1000 {
		key += ":auth"
	}
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if now.Sub(l.sweep) > time.Minute {
		for key, existing := range l.buckets {
			if now.Sub(existing.Since) > time.Minute {
				delete(l.buckets, key)
			}
		}
		l.sweep = now
	}
	bucket := l.buckets[key]
	if now.Sub(bucket.Since) > time.Minute {
		bucket = rateBucket{Since: now}
	}
	bucket.Count++
	l.buckets[key] = bucket
	return bucket.Count <= max
}

var routes = map[string]string{
	"auth": "identity", "identity": "identity", "menu": "menu",
	"reservations": "booking", "booking": "booking", "orders": "order",
	"ws": "order", "cart": "order", "payments": "payment", "kitchen": "kitchen",
	"notifications": "notification", "loyalty": "loyalty", "reviews": "loyalty", "analytics": "analytics",
}

func public(method, path string) bool {
	if method == "POST" {
		switch path {
		case "/v1/auth/register", "/v1/auth/login", "/v1/auth/refresh", "/v1/auth/logout", "/v1/payments/webhook":
			return true
		}
	}
	if method == "GET" {
		switch path {
		case "/v1/menu/dishes", "/v1/menu/categories", "/v1/reservations/availability", "/v1/reviews":
			return true
		}
	}
	return false
}

func Gateway(auth platform.Auth, urls map[string]string) (http.Handler, error) {
	proxies := map[string]*httputil.ReverseProxy{}
	for name, address := range urls {
		target, err := url.Parse(address)
		if err != nil || target.Host == "" || (target.Scheme != "http" && target.Scheme != "https") {
			return nil, fmt.Errorf("invalid %s service URL", name)
		}
		proxy := &httputil.ReverseProxy{
			Rewrite: func(req *httputil.ProxyRequest) {
				req.SetURL(target)
				req.Out.Header.Del("X-Internal-Key")
				req.SetXForwarded()
			},
			ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
				slog.Warn("gateway upstream error", "service", name, "error", err)
				platform.Fail(w, platform.Problem(503, "Сервис временно недоступен"))
			},
		}
		proxies[name] = proxy
	}
	limits := &limiter{buckets: map[string]rateBucket{}}
	var requests, rejected atomic.Uint64
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		platform.JSON(w, 200, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		fmt.Fprintf(w, "# TYPE tableorder_http_requests_total counter\ntableorder_http_requests_total %d\n", requests.Load())
		fmt.Fprintf(w, "# TYPE tableorder_http_rejected_total counter\ntableorder_http_rejected_total %d\n", rejected.Load())
	})
	mux.HandleFunc("/v1/", func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		segment, _, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/v1/"), "/")
		target := proxies[routes[segment]]
		if target == nil {
			platform.Fail(w, platform.Problem(404, "Маршрут не найден"))
			return
		}
		limit := 1500
		if r.Method == "POST" && (r.URL.Path == "/v1/auth/login" || r.URL.Path == "/v1/auth/register") {
			limit = 40
		}
		if !limits.allow(r, limit) {
			rejected.Add(1)
			w.Header().Set("Retry-After", "60")
			platform.Fail(w, platform.Problem(429, "Слишком много запросов. Попробуйте через минуту"))
			return
		}
		if !public(r.Method, r.URL.Path) {
			if _, err := auth.Claims(r); err != nil {
				rejected.Add(1)
				platform.Fail(w, err)
				return
			}
		}
		target.ServeHTTP(w, r)
	})
	return mux, nil
}
