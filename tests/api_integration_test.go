//go:build integration

package tests

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"warehouse-backend/internal/domain"
	"warehouse-backend/internal/handler"
	"warehouse-backend/internal/repository"
	"warehouse-backend/migrations"
	"warehouse-backend/seeds"
)

const (
	prefix      = "/api/v1"
	productCode = "4600000000001"
	otherCode   = "4600000000002"
)

type fixture struct {
	server *httptest.Server
	db     *pgxpool.Pool
}

func setup(t *testing.T) fixture {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Fatal("TEST_DATABASE_URL is required for integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	admin, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(admin.Close)
	schema := fmt.Sprintf("warehouse_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
	})
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema + ",public"
	// Ensure UTC conversion is exercised on every date returned by the API.
	cfg.ConnConfig.RuntimeParams["timezone"] = "Europe/Moscow"
	db, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	for i := 0; i < 2; i++ {
		if err := migrations.Apply(ctx, db); err != nil {
			t.Fatal(err)
		}
		loaded, err := seeds.Load(ctx, db, nil, false)
		if err != nil || loaded != (i == 0) {
			t.Fatalf("seed iteration %d: loaded=%v, error=%v", i, loaded, err)
		}
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	server := httptest.NewServer(handler.New(repository.New(db), log, []string{"*"}))
	server.Client().Timeout = 8 * time.Second
	t.Cleanup(server.Close)
	return fixture{server: server, db: db}
}

type result struct {
	status int
	header http.Header
	body   []byte
	err    error
}

func (f fixture) send(method, path, body string) result {
	request, err := http.NewRequest(method, f.server.URL+path, bytes.NewBufferString(body))
	if err != nil {
		return result{err: err}
	}
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	response, err := f.server.Client().Do(request)
	if err != nil {
		return result{err: err}
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	return result{status: response.StatusCode, header: response.Header, body: data, err: err}
}

func expect[T any](t *testing.T, res result, status int) T {
	t.Helper()
	var value T
	if res.err != nil || res.status != status {
		t.Fatalf("status %d, want %d; body %s; error %v", res.status, status, res.body, res.err)
	}
	if err := json.Unmarshal(res.body, &value); err != nil {
		t.Fatalf("response %s: %v", res.body, err)
	}
	return value
}

type errorResponse struct {
	Error domain.Error
}

func expectError(t *testing.T, res result, status int, code string) {
	t.Helper()
	got := expect[errorResponse](t, res, status)
	if got.Error.Code != code || got.Error.Message == "" {
		t.Fatalf("error = %+v, want %s and a message", got.Error, code)
	}
}

type items[T any] struct {
	Items []T
}

func create(t *testing.T, f fixture, body string) domain.Task {
	t.Helper()
	res := f.send("POST", prefix+"/tasks", body)
	task := expect[domain.Task](t, res, 201)
	wantLocation := fmt.Sprintf("%s/tasks/%d", prefix, task.ID)
	if task.Status != domain.Pending || task.ProductName == "" || task.ActualQuantity != nil ||
		task.CompletedAt != nil || res.header.Get("Location") != wantLocation {
		t.Fatalf("unexpected new task %+v, Location %q", task, res.header.Get("Location"))
	}
	return task
}

func taskURL(id int64) string { return fmt.Sprintf("%s/tasks/%d", prefix, id) }

func (f fixture) confirm(task domain.Task, body string) result {
	return f.send("POST", taskURL(task.ID)+"/confirm", body)
}

func verifyCompleted(t *testing.T, res result, id int64, quantity int32) {
	t.Helper()
	task := expect[domain.Task](t, res, 200)
	if task.ID != id || task.Status != domain.Completed || task.ActualQuantity == nil ||
		*task.ActualQuantity != quantity || task.CompletedAt == nil || task.CompletedAt.Location() != time.UTC {
		t.Fatalf("unexpected completed task %+v", task)
	}
}

func verifyStocks(t *testing.T, f fixture, first, second int64) {
	t.Helper()
	stocks := expect[items[domain.ProductStock]](t, f.send("GET", prefix+"/products/1/stocks", ""), 200).Items
	if stocks == nil {
		t.Fatal("items must be an array")
	}
	want := map[string]int64{"A-1-1": first, "A-1-2": second}
	for _, stock := range stocks {
		if stock.Quantity <= 0 || want[stock.Address] != stock.Quantity {
			t.Fatalf("unexpected stock %+v, want %v", stock, want)
		}
		delete(want, stock.Address)
	}
	for address, quantity := range want {
		if quantity != 0 {
			t.Fatalf("missing stock %s = %d", address, quantity)
		}
	}
}

func TestWarehouseDemoFlow(t *testing.T) {
	f := setup(t)
	verifyStocks(t, f, 0, 0)

	placement := create(t, f, `{"type":"placement","product_id":1,"target_cell_id":1,"planned_quantity":10}`)
	pending := expect[items[domain.Task]](t, f.send("GET", prefix+"/tasks?status=pending", ""), 200).Items
	if len(pending) != 1 || pending[0].ID != placement.ID || pending[0].TargetAddress == nil || *pending[0].TargetAddress != "A-1-1" {
		t.Fatalf("pending tasks = %+v", pending)
	}
	verifyStocks(t, f, 0, 0)
	verifyCompleted(t, f.confirm(placement, `{"actual_quantity":10,"target_cell_id":1}`), placement.ID, 10)
	verifyStocks(t, f, 10, 0)

	move := create(t, f, `{"type":"movement","product_id":1,"source_cell_id":1,"target_cell_id":2,"planned_quantity":4}`)
	verifyCompleted(t, f.confirm(move, `{"actual_quantity":4,"source_cell_id":1,"target_cell_id":2}`), move.ID, 4)
	verifyStocks(t, f, 6, 4)

	pick := create(t, f, `{"type":"picking","product_id":1,"source_cell_id":2,"planned_quantity":3}`)
	codeURL := taskURL(pick.ID) + "/validate-code"
	expectError(t, f.send("POST", codeURL, `{"code":"`+otherCode+`"}`), 422, "PRODUCT_CODE_MISMATCH")
	expectError(t, f.confirm(pick, `{"actual_quantity":3,"source_cell_id":2,"scanned_code":"`+otherCode+`"}`), 422, "PRODUCT_CODE_MISMATCH")
	verifyStocks(t, f, 6, 4)
	product := expect[domain.Product](t, f.send("POST", codeURL, `{"code":"`+productCode+`"}`), 200)
	if product.ID != 1 || product.Name != "Подшипник 6204" {
		t.Fatalf("matched product = %+v", product)
	}
	goodPick := `{"actual_quantity":3,"source_cell_id":2,"scanned_code":"` + productCode + `"}`
	verifyCompleted(t, f.confirm(pick, goodPick), pick.ID, 3)
	verifyStocks(t, f, 6, 1)
	cell := expect[domain.Cell](t, f.send("GET", prefix+"/cells/by-address/"+url.PathEscape(" а – 1 − 1 "), ""), 200)
	if cell.Address != "A-1-1" || !cell.Occupied || len(cell.Stocks) != 1 || cell.Stocks[0].Quantity != 6 {
		t.Fatalf("voice lookup = %+v", cell)
	}

	excess := create(t, f, `{"type":"picking","product_id":1,"source_cell_id":2,"planned_quantity":2}`)
	expectError(t, f.confirm(excess, `{"actual_quantity":2,"source_cell_id":2,"scanned_code":"`+productCode+`"}`), 409, "INSUFFICIENT_STOCK")
	if task := expect[domain.Task](t, f.send("GET", taskURL(excess.ID), ""), 200); task.Status != domain.Pending {
		t.Fatalf("failed picking status = %s", task.Status)
	}
	expectError(t, f.confirm(pick, goodPick), 409, "TASK_ALREADY_COMPLETED")
	verifyStocks(t, f, 6, 1)

	ops := expect[items[domain.Operation]](t, f.send("GET", prefix+"/operations", ""), 200).Items
	if len(ops) != 3 || ops[0].TaskID != pick.ID || ops[1].TaskID != move.ID || ops[2].TaskID != placement.ID {
		t.Fatalf("journal = %+v", ops)
	}
	filtered := expect[items[domain.Operation]](t, f.send("GET", prefix+"/operations?type=picking&product_id=1", ""), 200).Items
	if len(filtered) != 1 || filtered[0].TaskID != pick.ID || filtered[0].Quantity != 3 || filtered[0].CreatedAt.Location() != time.UTC {
		t.Fatalf("filtered journal = %+v", filtered)
	}
}

func TestCatalogAndValidation(t *testing.T) {
	f := setup(t)
	expect[map[string]string](t, f.send("GET", "/health", ""), 200)
	products := expect[items[domain.Product]](t, f.send("GET", prefix+"/products", ""), 200).Items
	if len(products) != 12 {
		t.Fatalf("products = %d", len(products))
	}
	search := expect[items[domain.Product]](t, f.send("GET", prefix+"/products?search="+url.QueryEscape("ПоДШиПНИК"), ""), 200).Items
	if len(search) != 1 || search[0].ID != 1 || search[0].CreatedAt.Location() != time.UTC {
		t.Fatalf("Russian search = %+v", search)
	}
	product := expect[domain.Product](t, f.send("GET", prefix+"/products/1", ""), 200)
	if product.Code != productCode {
		t.Fatalf("first product code = %q", product.Code)
	}
	leadingZero := expect[domain.Product](t, f.send("GET", prefix+"/products/code/0000000000123", ""), 200)
	if leadingZero.Code != "0000000000123" || leadingZero.ID != 12 {
		t.Fatalf("leading-zero code = %+v", leadingZero)
	}
	allCells := expect[items[domain.Cell]](t, f.send("GET", prefix+"/cells", ""), 200).Items
	if len(allCells) != 24 || allCells[0].Occupied || !allCells[2].Occupied || len(allCells[2].Stocks) != 2 {
		t.Fatalf("unexpected warehouse map: %+v", allCells)
	}
	empty := expect[domain.Cell](t, f.send("GET", prefix+"/cells/1", ""), 200)
	if empty.Occupied || empty.Stocks == nil || len(empty.Stocks) != 0 {
		t.Fatalf("empty cell = %+v", empty)
	}
	cellStocks := expect[items[domain.CellStock]](t, f.send("GET", prefix+"/cells/3/stocks", ""), 200).Items
	if len(cellStocks) != 2 {
		t.Fatalf("cell stocks = %+v", cellStocks)
	}
	expectError(t, f.send("GET", prefix+"/cells/by-address/B-9-9", ""), 404, "CELL_NOT_FOUND")
	expectError(t, f.send("GET", prefix+"/products/999/stocks", ""), 404, "PRODUCT_NOT_FOUND")
	expectError(t, f.send("GET", prefix+"/cells/999/stocks", ""), 404, "CELL_NOT_FOUND")
	expectError(t, f.send("GET", prefix+"/products/code/unknown", ""), 404, "UNKNOWN_PRODUCT_CODE")
	expectError(t, f.send("GET", prefix+"/tasks/999", ""), 404, "TASK_NOT_FOUND")
	expectError(t, f.send("GET", prefix+"/operations?type=unknown", ""), 400, "VALIDATION_ERROR")

	for _, tt := range []struct {
		name, body, code string
		status           int
	}{
		{"zero", `{"type":"placement","product_id":1,"target_cell_id":1,"planned_quantity":0}`, "VALIDATION_ERROR", 400},
		{"negative", `{"type":"placement","product_id":1,"target_cell_id":1,"planned_quantity":-1}`, "VALIDATION_ERROR", 400},
		{"fractional", `{"type":"placement","product_id":1,"target_cell_id":1,"planned_quantity":1.5}`, "VALIDATION_ERROR", 400},
		{"missing product", `{"type":"placement","product_id":999,"target_cell_id":1,"planned_quantity":1}`, "PRODUCT_NOT_FOUND", 404},
		{"missing cell", `{"type":"placement","product_id":1,"target_cell_id":999,"planned_quantity":1}`, "CELL_NOT_FOUND", 404},
		{"same cell", `{"type":"movement","product_id":1,"source_cell_id":1,"target_cell_id":1,"planned_quantity":4}`, "VALIDATION_ERROR", 400},
		{"unknown property", `{"type":"picking","product_id":1,"source_cell_id":2,"planned_quantity":3,"extra":true}`, "VALIDATION_ERROR", 400},
	} {
		t.Run(tt.name, func(t *testing.T) {
			expectError(t, f.send("POST", prefix+"/tasks", tt.body), tt.status, tt.code)
		})
	}
	pick := create(t, f, `{"type":"picking","product_id":1,"source_cell_id":2,"planned_quantity":3}`)
	expectError(t, f.send("POST", taskURL(pick.ID)+"/validate-code", `{"code":"unknown"}`), 404, "UNKNOWN_PRODUCT_CODE")
	expectError(t, f.confirm(pick, `{"actual_quantity":3,"source_cell_id":2,"scanned_code":"unknown"}`), 404, "UNKNOWN_PRODUCT_CODE")
	expectError(t, f.confirm(pick, `{"actual_quantity":3,"source_cell_id":1,"scanned_code":"`+productCode+`"}`), 422, "CELL_MISMATCH")
	for _, body := range []string{
		`{"actual_quantity":0,"source_cell_id":2,"scanned_code":"4600000000001"}`,
		`{"actual_quantity":-1,"source_cell_id":2,"scanned_code":"4600000000001"}`,
		`{"actual_quantity":4,"source_cell_id":2,"scanned_code":"4600000000001"}`,
		`{"actual_quantity":3,"source_cell_id":2}`,
	} {
		expectError(t, f.confirm(pick, body), 400, "VALIDATION_ERROR")
	}
	verifyStocks(t, f, 0, 0)
	if ops := expect[items[domain.Operation]](t, f.send("GET", prefix+"/operations", ""), 200).Items; ops == nil || len(ops) != 0 {
		t.Fatalf("journal = %+v", ops)
	}
}

func TestConcurrentConfirmations(t *testing.T) {
	f := setup(t)
	placement := create(t, f, `{"type":"placement","product_id":1,"target_cell_id":1,"planned_quantity":5}`)
	one, two := raceConfirm(f, placement, placement, `{"actual_quantity":5,"target_cell_id":1}`, `{"actual_quantity":5,"target_cell_id":1}`)
	assertWinner(t, one, two, 409, "TASK_ALREADY_COMPLETED")
	verifyStocks(t, f, 5, 0)

	body := `{"type":"picking","product_id":1,"source_cell_id":1,"planned_quantity":4}`
	pick1, pick2 := create(t, f, body), create(t, f, body)
	confirmation := `{"actual_quantity":4,"source_cell_id":1,"scanned_code":"` + productCode + `"}`
	one, two = raceConfirm(f, pick1, pick2, confirmation, confirmation)
	assertWinner(t, one, two, 409, "INSUFFICIENT_STOCK")
	verifyStocks(t, f, 1, 0)
	if ops := expect[items[domain.Operation]](t, f.send("GET", prefix+"/operations", ""), 200).Items; len(ops) != 2 {
		t.Fatalf("journal = %+v", ops)
	}

	secondPlacement := create(t, f, `{"type":"placement","product_id":1,"target_cell_id":2,"planned_quantity":1}`)
	verifyCompleted(t, f.confirm(secondPlacement, `{"actual_quantity":1,"target_cell_id":2}`), secondPlacement.ID, 1)
	out := create(t, f, `{"type":"movement","product_id":1,"source_cell_id":1,"target_cell_id":2,"planned_quantity":1}`)
	back := create(t, f, `{"type":"movement","product_id":1,"source_cell_id":2,"target_cell_id":1,"planned_quantity":1}`)
	one, two = raceConfirm(f, out, back, `{"actual_quantity":1,"source_cell_id":1,"target_cell_id":2}`, `{"actual_quantity":1,"source_cell_id":2,"target_cell_id":1}`)
	verifyCompleted(t, one, out.ID, 1)
	verifyCompleted(t, two, back.ID, 1)
	verifyStocks(t, f, 1, 1)
}

func raceConfirm(f fixture, first, second domain.Task, firstBody, secondBody string) (result, result) {
	start, a, b := make(chan struct{}), make(chan result, 1), make(chan result, 1)
	go func() { <-start; a <- f.confirm(first, firstBody) }()
	go func() { <-start; b <- f.confirm(second, secondBody) }()
	close(start)
	return <-a, <-b
}

func assertWinner(t *testing.T, a, b result, status int, code string) {
	t.Helper()
	if b.status == 200 {
		a, b = b, a
	}
	expect[domain.Task](t, a, 200)
	expectError(t, b, status, code)
}

func TestRollbackAndDemoReset(t *testing.T) {
	f := setup(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	placement := create(t, f, `{"type":"placement","product_id":1,"target_cell_id":1,"planned_quantity":10}`)
	// Force a database error after the confirmation has written stock and task status.
	if _, err := f.db.Exec(ctx, "ALTER TABLE operations ADD CONSTRAINT test_reject CHECK (quantity <> 10)"); err != nil {
		t.Fatal(err)
	}
	confirmation := `{"actual_quantity":10,"target_cell_id":1}`
	expectError(t, f.confirm(placement, confirmation), 500, "INTERNAL_ERROR")
	verifyStocks(t, f, 0, 0)
	if task := expect[domain.Task](t, f.send("GET", taskURL(placement.ID), ""), 200); task.Status != domain.Pending {
		t.Fatalf("rolled-back task status = %s", task.Status)
	}
	if _, err := f.db.Exec(ctx, "ALTER TABLE operations DROP CONSTRAINT test_reject"); err != nil {
		t.Fatal(err)
	}
	verifyCompleted(t, f.confirm(placement, confirmation), placement.ID, 10)

	const invalidDataset = `{"products":[{"id":1,"name":"Товар","sku":"TEST","code":"0001"}],"cells":[{"id":1,"address":"A-1-1","zone":"A","row":1,"column":1}],"stocks":[{"cell_id":1,"product_id":1,"quantity":-1}]}`
	if _, err := seeds.Load(ctx, f.db, strings.NewReader(invalidDataset), true); err == nil {
		t.Fatal("expected invalid import to fail")
	}
	verifyStocks(t, f, 10, 0)
	const importedDataset = `{"products":[{"id":1,"name":"Товар","sku":"TEST","code":"0001/a%"}],"cells":[{"id":1,"address":"а – 1 – 1","zone":"а","row":1,"column":1}],"stocks":[{"cell_id":1,"product_id":1,"quantity":2}]}`
	if loaded, err := seeds.Load(ctx, f.db, strings.NewReader(importedDataset), true); err != nil || !loaded {
		t.Fatalf("custom import: loaded=%v error=%v", loaded, err)
	}
	imported := expect[domain.Product](t, f.send("GET", prefix+"/products/code/"+url.PathEscape("0001/a%"), ""), 200)
	if imported.Code != "0001/a%" {
		t.Fatalf("imported code = %q", imported.Code)
	}
	verifyStocks(t, f, 2, 0)
	if loaded, err := seeds.Load(ctx, f.db, nil, true); err != nil || !loaded {
		t.Fatalf("reset: loaded=%v error=%v", loaded, err)
	}
	verifyStocks(t, f, 0, 0)
	if ops := expect[items[domain.Operation]](t, f.send("GET", prefix+"/operations", ""), 200).Items; len(ops) != 0 {
		t.Fatalf("journal after reset = %+v", ops)
	}
}
