package seeds

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"warehouse-backend/internal/domain"
)

//go:embed demo.json
var demo []byte

type dataset struct {
	Products []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
		SKU  string `json:"sku"`
		Code string `json:"code"`
	} `json:"products"`
	Cells []struct {
		ID       int64  `json:"id"`
		Address  string `json:"address"`
		Zone     string `json:"zone"`
		Row      int32  `json:"row"`
		Column   int32  `json:"column"`
		Capacity *int32 `json:"capacity"`
	} `json:"cells"`
	Stocks []struct {
		CellID    int64  `json:"cell_id"`
		ProductID int64  `json:"product_id"`
		Quantity  *int64 `json:"quantity"`
	} `json:"stocks"`
}

// Load imports the embedded demo when input is nil. Without reset, an already
// initialized warehouse is untouched; explicit imports require an empty database.
func Load(ctx context.Context, db *pgxpool.Pool, input io.Reader, reset bool) (bool, error) {
	custom := input != nil
	if input == nil {
		input = bytes.NewReader(demo)
	}
	var data dataset
	decoder := json.NewDecoder(input)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&data); err != nil {
		return false, fmt.Errorf("decode dataset: %w", err)
	}
	if err := decoder.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		return false, fmt.Errorf("dataset must contain one JSON object")
	}
	if len(data.Products) == 0 || len(data.Cells) == 0 || data.Stocks == nil {
		return false, fmt.Errorf("dataset requires nonempty products and cells arrays and a stocks array")
	}

	var loaded bool
	err := pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(639587222)"); err != nil {
			return err
		}
		if reset {
			_, err := tx.Exec(ctx, "TRUNCATE operations, stocks, tasks, products, cells RESTART IDENTITY")
			if err != nil {
				return err
			}
		} else {
			var exists bool
			err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM products) OR EXISTS (SELECT 1 FROM cells)").Scan(&exists)
			if err != nil {
				return err
			}
			if exists {
				if custom {
					return fmt.Errorf("warehouse already contains data; use reset-demo with an explicit input to replace it")
				}
				return nil
			}
		}
		if err := insert(ctx, tx, data); err != nil {
			return err
		}
		loaded = true
		return nil
	})
	return loaded && err == nil, err
}

func insert(ctx context.Context, tx pgx.Tx, data dataset) error {
	var maxProductID, maxCellID int64
	for _, p := range data.Products {
		if p.ID <= 0 || p.ID == math.MaxInt64 || strings.TrimSpace(p.Code) == "" ||
			strings.TrimSpace(p.Name) == "" || strings.TrimSpace(p.SKU) == "" {
			return fmt.Errorf("invalid product at id %d", p.ID)
		}
		_, err := tx.Exec(ctx, "INSERT INTO products(id, name, sku, code) VALUES ($1, $2, $3, $4)", p.ID, p.Name, p.SKU, p.Code)
		if err != nil {
			return fmt.Errorf("import product %d: %w", p.ID, err)
		}
		maxProductID = max(maxProductID, p.ID)
	}
	for _, c := range data.Cells {
		if c.ID <= 0 || c.ID == math.MaxInt64 {
			return fmt.Errorf("invalid cell id %d", c.ID)
		}
		_, err := tx.Exec(ctx, `
			INSERT INTO cells(id, address, zone, "row", "column", capacity) VALUES ($1, $2, $3, $4, $5, $6)
		`, c.ID, domain.NormalizeAddress(c.Address), domain.NormalizeAddress(c.Zone), c.Row, c.Column, c.Capacity)
		if err != nil {
			return fmt.Errorf("import cell %d: %w", c.ID, err)
		}
		maxCellID = max(maxCellID, c.ID)
	}
	for _, s := range data.Stocks {
		if s.Quantity == nil {
			return fmt.Errorf("missing quantity for cell %d, product %d", s.CellID, s.ProductID)
		}
		_, err := tx.Exec(ctx, "INSERT INTO stocks(cell_id, product_id, quantity) VALUES ($1, $2, $3)", s.CellID, s.ProductID, *s.Quantity)
		if err != nil {
			return fmt.Errorf("import stock for cell %d, product %d: %w", s.CellID, s.ProductID, err)
		}
	}
	_, err := tx.Exec(ctx, fmt.Sprintf(`
		ALTER TABLE products ALTER COLUMN id RESTART WITH %d;
		ALTER TABLE cells ALTER COLUMN id RESTART WITH %d;
	`, maxProductID+1, maxCellID+1))
	return err
}
