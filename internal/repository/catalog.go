package repository

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"warehouse-backend/internal/domain"
)

type Repository struct {
	db *pgxpool.Pool
}

func New(db *pgxpool.Pool) *Repository { return &Repository{db: db} }

func (r *Repository) Ping(ctx context.Context) error { return r.db.Ping(ctx) }

const productFields = "id, name, sku, code, created_at"

func scanProduct(row pgx.Row) (domain.Product, error) {
	var p domain.Product
	err := row.Scan(&p.ID, &p.Name, &p.SKU, &p.Code, &p.CreatedAt)
	p.CreatedAt = p.CreatedAt.UTC()
	return p, err
}

func (r *Repository) Products(ctx context.Context, search string) ([]domain.Product, error) {
	rows, err := r.db.Query(ctx, "SELECT "+productFields+`
		FROM products
		WHERE $1 = '' OR strpos(lower(name COLLATE "und-x-icu"), lower($1 COLLATE "und-x-icu")) > 0
		ORDER BY id`, search)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Product, error) { return scanProduct(row) })
}

func (r *Repository) Product(ctx context.Context, id int64) (domain.Product, error) {
	p, err := scanProduct(r.db.QueryRow(ctx, "SELECT "+productFields+" FROM products WHERE id = $1", id))
	if errors.Is(err, pgx.ErrNoRows) {
		err = domain.ErrProductNotFound
	}
	return p, err
}

func (r *Repository) ProductByCode(ctx context.Context, code string) (domain.Product, error) {
	return productByCode(ctx, r.db, code)
}

type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func productByCode(ctx context.Context, q rowQuerier, code string) (domain.Product, error) {
	p, err := scanProduct(q.QueryRow(ctx, "SELECT "+productFields+" FROM products WHERE code = $1", code))
	if errors.Is(err, pgx.ErrNoRows) {
		err = domain.ErrUnknownCode
	}
	return p, err
}

func (r *Repository) ProductStocks(ctx context.Context, id int64) ([]domain.ProductStock, error) {
	var stocks []domain.ProductStock
	err := r.db.QueryRow(ctx, `
		SELECT coalesce(jsonb_agg(jsonb_build_object(
			'cell_id', c.id, 'address', c.address, 'quantity', s.quantity
		) ORDER BY c.id) FILTER (WHERE c.id IS NOT NULL), '[]'::jsonb)
		FROM products p
		LEFT JOIN stocks s ON s.product_id = p.id AND s.quantity > 0
		LEFT JOIN cells c ON c.id = s.cell_id
		WHERE p.id = $1
		GROUP BY p.id`, id).Scan(&stocks)
	if errors.Is(err, pgx.ErrNoRows) {
		err = domain.ErrProductNotFound
	}
	return stocks, err
}

const cellSelect = `
	SELECT c.id, c.address, c.zone, c."row", c."column", c.capacity,
		coalesce(jsonb_agg(jsonb_build_object(
			'product_id', p.id, 'product_name', p.name, 'quantity', s.quantity
		) ORDER BY p.id) FILTER (WHERE p.id IS NOT NULL), '[]'::jsonb)
	FROM cells c
	LEFT JOIN stocks s ON s.cell_id = c.id AND s.quantity > 0
	LEFT JOIN products p ON p.id = s.product_id
`

func scanCell(row pgx.Row) (domain.Cell, error) {
	var c domain.Cell
	err := row.Scan(&c.ID, &c.Address, &c.Zone, &c.Row, &c.Column, &c.Capacity, &c.Stocks)
	c.Occupied = len(c.Stocks) > 0
	return c, err
}

func (r *Repository) Cells(ctx context.Context) ([]domain.Cell, error) {
	rows, err := r.db.Query(ctx, cellSelect+` GROUP BY c.id ORDER BY c.zone, c."row", c."column", c.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Cell, error) { return scanCell(row) })
}

func (r *Repository) Cell(ctx context.Context, id int64) (domain.Cell, error) {
	return r.cell(ctx, " WHERE c.id = $1", id)
}

func (r *Repository) CellByAddress(ctx context.Context, address string) (domain.Cell, error) {
	return r.cell(ctx, " WHERE c.address = $1", address)
}

func (r *Repository) cell(ctx context.Context, predicate string, value any) (domain.Cell, error) {
	c, err := scanCell(r.db.QueryRow(ctx, cellSelect+predicate+" GROUP BY c.id", value))
	if errors.Is(err, pgx.ErrNoRows) {
		err = domain.ErrCellNotFound
	}
	return c, err
}
