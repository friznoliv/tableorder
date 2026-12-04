package services

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"

	"github.com/friznoliv/tableorder/internal/platform"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"google.golang.org/protobuf/types/known/structpb"
)

type Dish struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Category    string `json:"category"`
	Price       int64  `json:"price"`
	Minutes     int    `json:"minutes"`
	Available   bool   `json:"available"`
	Image       string `json:"image"`
}

var categories = []string{"Закуски", "Горячее", "Десерты", "Напитки"}

func seedMenu() map[string]Dish {
	return map[string]Dish{
		"590e0cb4-3670-4011-8c43-263909827b1b": {"590e0cb4-3670-4011-8c43-263909827b1b", "Тальятелле с грибами", "Лесные грибы, выдержанный пармезан и шалфей", "Горячее", 69000, 18, true, "pasta"},
		"dc6742de-ae93-45df-af35-b664a9be47cf": {"dc6742de-ae93-45df-af35-b664a9be47cf", "Буррата с томатами", "Сладкие томаты, базилик и оливковое масло", "Закуски", 58000, 8, true, "burrata"},
		"cc46a23b-ce59-477a-a001-9b997dabf84c": {"cc46a23b-ce59-477a-a001-9b997dabf84c", "Шоколадный тарт", "Тёмный шоколад, морская соль и крем", "Десерты", 42000, 6, true, "tart"},
		"33cba8b5-9265-428e-8191-75ec385d17cd": {"33cba8b5-9265-428e-8191-75ec385d17cd", "Лимонад с розмарином", "Лимон, домашний сироп и свежий розмарин", "Напитки", 29000, 5, true, "lemonade"},
	}
}

type menuState struct {
	Dishes  map[string]Dish
	Version int
}

func filterMenu(data menuState, category, query string, all bool) []Dish {
	list := make([]Dish, 0, len(data.Dishes))
	query = strings.ToLower(strings.TrimSpace(query))
	for _, dish := range data.Dishes {
		if (!all && !dish.Available) || (category != "" && dish.Category != category) {
			continue
		}
		if query == "" || strings.Contains(strings.ToLower(dish.Name+" "+dish.Description), query) {
			list = append(list, dish)
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list
}

func Menu(ctx context.Context, cfg Config) (Service, error) {
	svc, db, err := setup(ctx, cfg, menuState{seedMenu(), 1})
	if err != nil {
		return svc, err
	}
	svc.Mux.HandleFunc("GET /v1/menu/categories", func(w http.ResponseWriter, _ *http.Request) {
		platform.JSON(w, 200, categories)
	})
	list := func(w http.ResponseWriter, r *http.Request, all bool) {
		query, category := r.URL.Query().Get("search"), r.URL.Query().Get("category")
		// Only the common unfiltered catalog is cached.
		cache := cfg.Redis != nil && query == "" && category == "" && !all
		if cache {
			if cached, err := cfg.Redis.HGet(r.Context(), menuCacheKey, "body").Bytes(); err == nil {
				w.Header().Set("Content-Type", "application/json; charset=utf-8")
				_, _ = w.Write(cached)
				return
			}
		}
		state, err := db.Read(r.Context())
		dishes := filterMenu(state, category, query, all)
		if cache && err == nil {
			saveMenu(r.Context(), cfg.Redis, state.Version, dishes)
		}
		respond(w, 200, dishes, err)
	}
	svc.Mux.HandleFunc("GET /v1/menu/dishes", func(w http.ResponseWriter, r *http.Request) { list(w, r, false) })
	svc.Mux.HandleFunc("GET /v1/menu/admin/dishes", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := cfg.Auth.Require(w, r, "admin", "manager"); ok {
			list(w, r, true)
		}
	})
	svc.Handler = platform.RPCHandler(svc.Mux, "Menu", "GetDishes", cfg.Auth.Internal,
		func(ctx context.Context, input *structpb.Struct) (*structpb.Struct, error) {
			var ids []string
			for _, value := range input.Fields["ids"].GetListValue().GetValues() {
				ids = append(ids, value.GetStringValue())
			}
			if len(ids) == 0 || len(ids) > 24 {
				return nil, platform.Problem(400, "Укажите блюда")
			}
			state, err := db.Read(ctx)
			if err != nil {
				return nil, err
			}
			dishes := map[string]Dish{}
			for _, id := range ids {
				if dish, found := state.Dishes[id]; found {
					dishes[id] = dish
				}
			}
			return platform.Struct(dishes)
		})

	upsert := func(w http.ResponseWriter, r *http.Request) {
		if _, ok := cfg.Auth.Require(w, r, "admin", "manager"); !ok {
			return
		}
		var dish Dish
		if !platform.Decode(w, r, &dish) {
			return
		}
		dish.Name = strings.TrimSpace(dish.Name)
		categoryValid := false
		for _, category := range categories {
			categoryValid = categoryValid || dish.Category == category
		}
		switch dish.Image {
		case "pasta", "burrata", "tart", "lemonade", "":
		default:
			dish.Image = ""
		}
		if dish.Name == "" || len(dish.Name) > 120 || len(dish.Description) > 500 || !categoryValid ||
			dish.Price < 100 || dish.Price > 100000000 || dish.Minutes < 1 || dish.Minutes > 180 {
			platform.Fail(w, platform.Problem(400, "Проверьте название, категорию, цену и время приготовления"))
			return
		}
		id := r.PathValue("id")
		status := 200
		if id == "" {
			id, status = uuid.NewString(), 201
		}
		dish.ID = id
		err := db.Update(r.Context(), func(state *menuState) ([]platform.Event, error) {
			if _, exists := state.Dishes[id]; status == 200 && !exists {
				return nil, noRecord("Позиция меню")
			}
			state.Dishes[id] = dish
			state.Version++
			return nil, nil
		})
		if err == nil {
			refreshMenu(r.Context(), cfg, db)
		}
		respond(w, status, dish, err)
	}
	svc.Mux.HandleFunc("POST /v1/menu/admin/dishes", upsert)
	svc.Mux.HandleFunc("PUT /v1/menu/admin/dishes/{id}", upsert)
	svc.Mux.HandleFunc("DELETE /v1/menu/admin/dishes/{id}", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := cfg.Auth.Require(w, r, "admin", "manager"); !ok {
			return
		}
		err := db.Update(r.Context(), func(state *menuState) ([]platform.Event, error) {
			id := r.PathValue("id")
			if _, exists := state.Dishes[id]; !exists {
				return nil, noRecord("Блюдо")
			}
			delete(state.Dishes, id)
			state.Version++
			return nil, nil
		})
		if err == nil {
			refreshMenu(r.Context(), cfg, db)
		}
		respond(w, 204, nil, err)
	})
	refreshMenu(ctx, cfg, db)
	return svc, nil
}

const menuCacheKey = "tableorder:menu:public"

var setMenuCache = redis.NewScript(`
	local current = redis.call("HGET", KEYS[1], "version")
	if not current or tonumber(ARGV[1]) >= tonumber(current) then
		redis.call("HSET", KEYS[1], "version", ARGV[1], "body", ARGV[2])
		redis.call("EXPIRE", KEYS[1], ARGV[3])
	end
	return 1
`)

func saveMenu(ctx context.Context, cache *redis.Client, version int, dishes []Dish) {
	raw, err := json.Marshal(dishes)
	if err == nil {
		_ = setMenuCache.Run(ctx, cache, []string{menuCacheKey}, version, raw, 30).Err()
	}
}

func refreshMenu(ctx context.Context, cfg Config, db *platform.Store[menuState]) {
	if cfg.Redis == nil {
		return
	}
	state, err := db.Read(ctx)
	if err == nil {
		saveMenu(ctx, cfg.Redis, state.Version, filterMenu(state, "", "", false))
	}
}
