package handler

import (
	"context"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	swaggerFiles "github.com/swaggo/files/v2"

	"warehouse-backend/docs"
	"warehouse-backend/internal/domain"
	"warehouse-backend/internal/repository"
	"warehouse-backend/internal/service"
)

func New(repo *repository.Repository, log *slog.Logger, origins []string) http.Handler {
	h := handler{log: log}
	tasks := service.NewTasks(repo)
	r := chi.NewRouter()
	r.Use(middleware.RequestID, accessLog(log), cors(origins))
	r.NotFound(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]*domain.Error{"error": domain.Invalid("Маршрут не найден")})
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]*domain.Error{"error": domain.Invalid("Метод не поддерживается")})
	})

	r.Get("/health", answer(h, func(r *http.Request) (map[string]string, error) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		return map[string]string{"status": "ok"}, repo.Ping(ctx)
	}))
	r.Get("/docs", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(swaggerPage))
	})
	r.Get("/docs/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/docs", http.StatusMovedPermanently)
	})
	r.Get("/docs/assets/*", http.StripPrefix("/docs/assets/", http.FileServer(http.FS(swaggerFiles.FS))).ServeHTTP)
	r.Get("/openapi.yaml", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
		_, _ = w.Write(docs.OpenAPI)
	})

	r.Route("/api/v1", func(r chi.Router) {
		r.Get("/products", answer(h, func(r *http.Request) (list[domain.Product], error) {
			query, err := parseQuery(r, "search")
			if err != nil {
				return list[domain.Product]{}, err
			}
			return asList(repo.Products(r.Context(), strings.TrimSpace(query.Get("search"))))
		}))
		r.Get("/products/{id}", getByID(h, repo.Product))
		r.Get("/products/{id}/stocks", getByID(h, func(ctx context.Context, id int64) (list[domain.ProductStock], error) {
			return asList(repo.ProductStocks(ctx, id))
		}))
		r.Get("/products/code/{code}", answer(h, func(r *http.Request) (domain.Product, error) {
			code, err := pathValue(r, "code")
			if err != nil {
				return domain.Product{}, err
			}
			return repo.ProductByCode(r.Context(), code)
		}))

		r.Get("/cells", answer(h, func(r *http.Request) (list[domain.Cell], error) {
			return asList(repo.Cells(r.Context()))
		}))
		r.Get("/cells/{id}", getByID(h, repo.Cell))
		r.Get("/cells/{id}/stocks", getByID(h, func(ctx context.Context, id int64) (list[domain.CellStock], error) {
			cell, err := repo.Cell(ctx, id)
			return asList(cell.Stocks, err)
		}))
		r.Get("/cells/by-address/{address}", answer(h, func(r *http.Request) (domain.Cell, error) {
			address, err := pathValue(r, "address")
			if err != nil {
				return domain.Cell{}, err
			}
			return repo.CellByAddress(r.Context(), domain.NormalizeAddress(address))
		}))

		r.Get("/tasks", answer(h, func(r *http.Request) (list[domain.Task], error) {
			query, err := parseQuery(r, "status")
			if err != nil {
				return list[domain.Task]{}, err
			}
			status := domain.TaskStatus(query.Get("status"))
			if query.Has("status") && status != domain.Pending && status != domain.Completed {
				return list[domain.Task]{}, domain.Invalid("Неизвестный статус задания")
			}
			return asList(repo.Tasks(r.Context(), status))
		}))
		r.Get("/tasks/{id}", getByID(h, repo.Task))
		r.Post("/tasks", func(w http.ResponseWriter, r *http.Request) {
			var input domain.TaskCreate
			if err := readJSON(w, r, &input); err != nil {
				h.fail(w, r, err)
				return
			}
			task, err := tasks.Create(r.Context(), input)
			if err != nil {
				h.fail(w, r, err)
				return
			}
			w.Header().Set("Location", "/api/v1/tasks/"+strconv.FormatInt(task.ID, 10))
			writeJSON(w, http.StatusCreated, task)
		})
		r.Post("/tasks/{id}/validate-code", postByID(h, func(ctx context.Context, id int64, input domain.ValidateCode) (domain.Product, error) {
			if !validText(input.Code) {
				return domain.Product{}, domain.Invalid("Некорректный товарный код")
			}
			return tasks.ValidateCode(ctx, id, input.Code)
		}))
		r.Post("/tasks/{id}/confirm", postByID(h, func(ctx context.Context, id int64, input domain.TaskConfirm) (domain.Task, error) {
			if input.ScannedCode != nil && !validText(*input.ScannedCode) {
				return domain.Task{}, domain.Invalid("Некорректный товарный код")
			}
			return tasks.Confirm(ctx, id, input)
		}))

		r.Get("/operations", answer(h, func(r *http.Request) (list[domain.Operation], error) {
			query, err := parseQuery(r, "type", "product_id")
			if err != nil {
				return list[domain.Operation]{}, err
			}
			kind := domain.TaskType(query.Get("type"))
			if query.Has("type") && !kind.Valid() {
				return list[domain.Operation]{}, domain.Invalid("Неизвестный тип операции")
			}
			var productID *int64
			if query.Has("product_id") {
				id, err := parseID(query.Get("product_id"))
				if err != nil {
					return list[domain.Operation]{}, err
				}
				productID = &id
			}
			return asList(repo.Operations(r.Context(), kind, productID))
		}))
	})
	return r
}

func getByID[T any](h handler, get func(context.Context, int64) (T, error)) http.HandlerFunc {
	return answer(h, func(r *http.Request) (T, error) {
		id, err := parseID(chi.URLParam(r, "id"))
		if err != nil {
			var zero T
			return zero, err
		}
		return get(r.Context(), id)
	})
}

func postByID[Input, Output any](h handler, run func(context.Context, int64, Input) (Output, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := parseID(chi.URLParam(r, "id"))
		if err != nil {
			h.fail(w, r, err)
			return
		}
		var input Input
		if err := readJSON(w, r, &input); err != nil {
			h.fail(w, r, err)
			return
		}
		result, err := run(r.Context(), id, input)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	}
}

const swaggerPage = `<!doctype html>
<html lang="ru">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>1C Smart Warehouse API</title>
  <link rel="stylesheet" href="/docs/assets/swagger-ui.css">
</head>
<body>
  <div id="swagger-ui"></div>
  <script src="/docs/assets/swagger-ui-bundle.js"></script>
  <script>
    SwaggerUIBundle({url: "/openapi.yaml", dom_id: "#swagger-ui", validatorUrl: null});
  </script>
</body>
</html>`
