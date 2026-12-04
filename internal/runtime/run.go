package runtime

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/friznoliv/tableorder/internal/platform"
	"github.com/friznoliv/tableorder/internal/services"
	"github.com/redis/go-redis/v9"
)

var names = []string{"identity", "menu", "booking", "order", "payment", "kitchen", "notification", "loyalty", "analytics"}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func split(raw string) []string {
	var values []string
	for _, item := range strings.Split(raw, ",") {
		if item = strings.TrimSpace(item); item != "" {
			values = append(values, item)
		}
	}
	return values
}

func Run(parent context.Context) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	mode := env("SERVICE", "all")
	demo := env("DEMO_MODE", "true") == "true"
	auth := platform.Auth{Secret: []byte(os.Getenv("JWT_SECRET")), Internal: os.Getenv("INTERNAL_KEY")}
	webhookKey := os.Getenv("WEBHOOK_SECRET")
	if demo {
		auth.Secret = []byte(env("JWT_SECRET", "tableorder-development-jwt-local-only"))
		auth.Internal = env("INTERNAL_KEY", "tableorder-development-internal-local-only")
		webhookKey = env("WEBHOOK_SECRET", "tableorder-development-webhook-local-only")
	}
	if !demo && (strings.HasPrefix(string(auth.Secret), "tableorder-development-") ||
		strings.HasPrefix(auth.Internal, "tableorder-development-") || strings.HasPrefix(webhookKey, "tableorder-development-")) {
		return fmt.Errorf("development keys are available only in DEMO_MODE")
	}
	if len(auth.Secret) < 32 || len(auth.Internal) < 24 || len(webhookKey) < 24 {
		return fmt.Errorf("configure independent JWT_SECRET, INTERNAL_KEY and WEBHOOK_SECRET")
	}
	location, err := time.LoadLocation(env("RESTAURANT_TZ", "Asia/Yekaterinburg"))
	if err != nil {
		return err
	}
	urls := make(map[string]string, len(names))
	ports := make(map[string]int, len(names))
	portBase, err := strconv.Atoi(env("SERVICE_PORT_BASE", "18081"))
	if err != nil || portBase < 1024 || portBase > 65527 {
		return fmt.Errorf("invalid SERVICE_PORT_BASE")
	}
	for i, name := range names {
		ports[name] = portBase + i
		defaultURL := fmt.Sprintf("http://127.0.0.1:%d", ports[name])
		if mode != "all" {
			defaultURL = fmt.Sprintf("http://%s:8080", name)
		}
		urls[name] = env(strings.ToUpper(name)+"_URL", defaultURL)
	}
	rpc, err := platform.NewRPC(urls, auth.Internal)
	if err != nil {
		return err
	}
	defer rpc.Close()
	cfg := services.Config{
		Auth: auth, Client: platform.NewClient(urls, auth.Internal), RPC: rpc, Demo: demo,
		WebhookKey: webhookKey, Location: location,
		Origins:    split(env("WEB_ORIGINS", "http://localhost:3000,http://127.0.0.1:3000")),
		AdminEmail: os.Getenv("ADMIN_EMAIL"), AdminPass: os.Getenv("ADMIN_PASSWORD"),
		CookEmail: os.Getenv("COOK_EMAIL"), CookPass: os.Getenv("COOK_PASSWORD"),
	}
	if demo {
		cfg.AdminEmail, cfg.AdminPass = env("ADMIN_EMAIL", "admin@tableorder.test"), env("ADMIN_PASSWORD", "TableOrder!25")
		cfg.CookEmail, cfg.CookPass = env("COOK_EMAIL", "cook@tableorder.test"), env("COOK_PASSWORD", "TableOrder!25")
	}
	if raw := os.Getenv("REDIS_URL"); raw != "" {
		options, err := redis.ParseURL(raw)
		if err != nil {
			return err
		}
		options.DialTimeout, options.ReadTimeout, options.WriteTimeout = 400*time.Millisecond, 350*time.Millisecond, 350*time.Millisecond
		cfg.Redis = redis.NewClient(options)
		defer cfg.Redis.Close()
	}
	brokers := split(os.Getenv("KAFKA_BROKERS"))
	if mode != "all" && mode != "gateway" && len(brokers) == 0 {
		return fmt.Errorf("KAFKA_BROKERS is required for separate service processes")
	}
	bus := platform.NewBus(brokers)
	defer bus.Close()

	servers := make([]*http.Server, 0)
	serverErrors := make(chan error, len(names)+1)
	defer func() {
		cancel()
		deadline, done := context.WithTimeout(context.Background(), 5*time.Second)
		defer done()
		for _, server := range servers {
			if err := server.Shutdown(deadline); err != nil {
				_ = server.Close()
			}
		}
	}()
	listen := func(name, address string, handler http.Handler) error {
		l, err := net.Listen("tcp", address)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		server := &http.Server{Handler: handler, Protocols: platform.Protocols(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, IdleTimeout: 75 * time.Second}
		servers = append(servers, server)
		go func() {
			slog.Info("service listening", "service", name, "address", l.Addr().String())
			if err := server.Serve(l); !errors.Is(err, http.ErrServerClosed) {
				serverErrors <- err
			}
		}()
		return nil
	}
	if mode != "gateway" {
		servicesToStart := names
		if mode != "all" {
			if services.Builders[mode] == nil {
				return fmt.Errorf("unknown SERVICE %q", mode)
			}
			servicesToStart = []string{mode}
		}
		for _, name := range servicesToStart {
			config := cfg
			config.DSN = env(strings.ToUpper(name)+"_DATABASE_URL", os.Getenv("DATABASE_URL"))
			if mode != "all" && config.DSN == "" {
				return fmt.Errorf("DATABASE_URL is required for %s", name)
			}
			if mode == "all" && os.Getenv("DATABASE_URL") != "" && os.Getenv(strings.ToUpper(name)+"_DATABASE_URL") == "" {
				return fmt.Errorf("configure a distinct %s_DATABASE_URL", strings.ToUpper(name))
			}
			startCtx, done := context.WithTimeout(ctx, 22*time.Second)
			service, err := services.Builders[name](startCtx, config)
			done()
			if err != nil {
				return fmt.Errorf("open %s: %w", name, err)
			}
			defer service.Close()
			address := env("LISTEN_ADDR", ":8080")
			if mode == "all" {
				address = fmt.Sprintf("127.0.0.1:%d", ports[name])
			}
			if err := listen(name, address, service.Handler); err != nil {
				return err
			}
			if service.Consume != nil {
				bus.Subscribe(ctx, name, service.Topics, service.Consume)
			}
			go publishLoop(ctx, name, service, bus)
		}
	}
	if mode == "all" || mode == "gateway" {
		gateway, err := Gateway(auth, urls)
		if err != nil {
			return err
		}
		if err := listen("gateway", env("LISTEN_ADDR", "127.0.0.1:8080"), gateway); err != nil {
			return err
		}
	}
	select {
	case <-ctx.Done():
		return nil
	case err := <-serverErrors:
		return err
	}
}

func publishLoop(ctx context.Context, name string, service services.Service, bus *platform.Bus) {
	for platform.Until(ctx, 60*time.Millisecond) {
		eventCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := service.Flush(eventCtx, bus.Publish)
		cancel()
		if err != nil && ctx.Err() == nil {
			slog.Warn("outbox will retry", "service", name, "error", err)
			if !platform.Until(ctx, time.Second) {
				return
			}
		}
	}
}
