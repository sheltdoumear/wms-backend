package handler

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"warehouse-backend/internal/domain"
)

type handler struct {
	log *slog.Logger
}

func (h handler) fail(w http.ResponseWriter, r *http.Request, err error) {
	var apiErr *domain.Error
	if !errors.As(err, &apiErr) || apiErr == domain.ErrInternal {
		h.log.ErrorContext(r.Context(), "request failed", "method", r.Method,
			"request_id", middleware.GetReqID(r.Context()), "error", err)
		apiErr = domain.ErrInternal
	}

	status := http.StatusInternalServerError
	switch apiErr.Code {
	case "VALIDATION_ERROR":
		status = http.StatusBadRequest
	case "PRODUCT_NOT_FOUND", "CELL_NOT_FOUND", "TASK_NOT_FOUND", "UNKNOWN_PRODUCT_CODE":
		status = http.StatusNotFound
	case "INSUFFICIENT_STOCK", "TASK_ALREADY_COMPLETED":
		status = http.StatusConflict
	case "PRODUCT_CODE_MISMATCH", "CELL_MISMATCH":
		status = http.StatusUnprocessableEntity
	}
	writeJSON(w, status, struct {
		Error *domain.Error `json:"error"`
	}{apiErr})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func answer[T any](h handler, run func(*http.Request) (T, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		value, err := run(r)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, value)
	}
}

type list[T any] struct {
	Items []T `json:"items"`
}

func asList[T any](items []T, err error) (list[T], error) {
	if items == nil {
		items = []T{}
	}
	return list[T]{items}, err
}

func readJSON(w http.ResponseWriter, r *http.Request, value any) error {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return domain.Invalid("Ожидается Content-Type: application/json")
	}
	defer r.Body.Close()
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return domain.Invalid("Некорректное тело запроса")
	}
	var extra json.RawMessage
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return domain.Invalid("Ожидается один JSON-объект")
	}
	return nil
}

func parseID(value string) (int64, error) {
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || id <= 0 {
		return 0, domain.Invalid("Идентификатор должен быть положительным целым числом")
	}
	return id, nil
}

func pathValue(r *http.Request, key string) (string, error) {
	value := chi.URLParam(r, key)
	// Chi matches RawPath when present, preserving encoded slashes inside segments.
	if r.URL.RawPath != "" {
		var err error
		value, err = url.PathUnescape(value)
		if err != nil {
			return "", domain.Invalid("Некорректное кодирование URL")
		}
	}
	if strings.TrimSpace(value) == "" || !validText(value) {
		return "", domain.Invalid("Некорректный параметр в URL")
	}
	return value, nil
}

func parseQuery(r *http.Request, keys ...string) (url.Values, error) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, domain.Invalid("Некорректные параметры запроса")
	}
	for _, key := range keys {
		values := query[key]
		if len(values) > 1 || (len(values) == 1 && !validText(values[0])) {
			return nil, domain.Invalid("Некорректное значение параметра " + key)
		}
	}
	return query, nil
}

func validText(value string) bool {
	return utf8.ValidString(value) && !strings.ContainsRune(value, 0)
}

func cors(origins []string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Add("Vary", "Origin")
			origin := r.Header.Get("Origin")
			for _, allowed := range origins {
				if origin != "" && (allowed == "*" || allowed == origin) {
					if allowed == "*" {
						origin = "*"
					}
					w.Header().Set("Access-Control-Allow-Origin", origin)
					w.Header().Set("Access-Control-Expose-Headers", "Location")
					break
				}
			}
			if r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != "" {
				if w.Header().Get("Access-Control-Allow-Origin") != "" {
					w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
					w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
					w.Header().Set("Access-Control-Max-Age", "600")
				}
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func accessLog(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			response := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			next.ServeHTTP(response, r)
			logger.DebugContext(r.Context(), "request", "method", r.Method,
				"status", response.Status(), "duration", time.Since(start), "request_id", middleware.GetReqID(r.Context()))
		})
	}
}
