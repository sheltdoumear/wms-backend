package repository

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"warehouse-backend/internal/domain"
)

const taskFields = `
	SELECT t.id, t.type, t.status, t.product_id, p.name, t.source_cell_id, t.target_cell_id,
	       source.address, target.address, t.planned_quantity, t.actual_quantity, t.created_at, t.completed_at
`
const taskJoins = `
	JOIN products p ON p.id = t.product_id
	LEFT JOIN cells source ON source.id = t.source_cell_id
	LEFT JOIN cells target ON target.id = t.target_cell_id
`
const taskSelect = taskFields + " FROM tasks t " + taskJoins

func scanTask(row pgx.Row) (domain.Task, error) {
	var t domain.Task
	err := row.Scan(&t.ID, &t.Type, &t.Status, &t.ProductID, &t.ProductName, &t.SourceCellID, &t.TargetCellID,
		&t.SourceAddress, &t.TargetAddress, &t.PlannedQuantity, &t.ActualQuantity, &t.CreatedAt, &t.CompletedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		err = domain.ErrTaskNotFound
	}
	t.CreatedAt = t.CreatedAt.UTC()
	if t.CompletedAt != nil {
		*t.CompletedAt = t.CompletedAt.UTC()
	}
	return t, err
}

func (r *Repository) Tasks(ctx context.Context, status domain.TaskStatus) ([]domain.Task, error) {
	rows, err := r.db.Query(ctx, taskSelect+`
		WHERE $1 = '' OR t.status = $1
		ORDER BY t.created_at DESC, t.id DESC`, status)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Task, error) { return scanTask(row) })
}

func (r *Repository) Task(ctx context.Context, id int64) (domain.Task, error) {
	return scanTask(r.db.QueryRow(ctx, taskSelect+" WHERE t.id = $1", id))
}

func (r *Repository) CreateTask(ctx context.Context, input domain.TaskCreate) (domain.Task, error) {
	const sql = `
		WITH inserted AS (
			INSERT INTO tasks(type, product_id, source_cell_id, target_cell_id, planned_quantity)
			VALUES ($1, $2, $3, $4, $5) RETURNING *
		)
	` + taskFields + " FROM inserted t " + taskJoins
	t, err := scanTask(r.db.QueryRow(ctx, sql, input.Type, input.ProductID, input.SourceCellID,
		input.TargetCellID, input.PlannedQuantity))
	var dbErr *pgconn.PgError
	if errors.As(err, &dbErr) && dbErr.Code == "23503" {
		switch dbErr.ConstraintName {
		case "tasks_product_id_fkey":
			return t, domain.ErrProductNotFound
		case "tasks_source_cell_id_fkey", "tasks_target_cell_id_fkey":
			return t, domain.ErrCellNotFound
		}
	}
	return t, err
}

type TaskTx struct {
	tx pgx.Tx
}

func (r *Repository) InTaskTransaction(ctx context.Context, run func(TaskTx) error) error {
	return pgx.BeginFunc(ctx, r.db, func(tx pgx.Tx) error { return run(TaskTx{tx: tx}) })
}

func (t TaskTx) LockTask(ctx context.Context, id int64) (domain.Task, error) {
	return scanTask(t.tx.QueryRow(ctx, taskSelect+" WHERE t.id = $1 FOR UPDATE OF t", id))
}

func (t TaskTx) ProductByCode(ctx context.Context, code string) (domain.Product, error) {
	return productByCode(ctx, t.tx, code)
}

func (t TaskTx) ApplyConfirmation(ctx context.Context, task *domain.Task, quantity int32) error {
	// Cell locks also cover stock rows that have yet to be inserted.
	_, err := t.tx.Exec(ctx, `
		SELECT id FROM cells WHERE id IN ($1, $2) ORDER BY id FOR NO KEY UPDATE
	`, task.SourceCellID, task.TargetCellID)
	if err != nil {
		return err
	}
	if task.SourceCellID != nil {
		tag, err := t.tx.Exec(ctx, `
			UPDATE stocks SET quantity = quantity - $3, updated_at = clock_timestamp()
			WHERE cell_id = $1 AND product_id = $2 AND quantity >= $3
		`, *task.SourceCellID, task.ProductID, quantity)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return domain.ErrInsufficient
		}
	}
	if task.TargetCellID != nil {
		_, err := t.tx.Exec(ctx, `
			INSERT INTO stocks(cell_id, product_id, quantity) VALUES ($1, $2, $3)
			ON CONFLICT (cell_id, product_id) DO UPDATE
			SET quantity = stocks.quantity + EXCLUDED.quantity, updated_at = clock_timestamp()
		`, *task.TargetCellID, task.ProductID, quantity)
		if err != nil {
			return err
		}
	}

	err = t.tx.QueryRow(ctx, `
		UPDATE tasks SET status = 'completed', actual_quantity = $2, completed_at = clock_timestamp()
		WHERE id = $1 RETURNING completed_at
	`, task.ID, quantity).Scan(&task.CompletedAt)
	if err != nil {
		return err
	}
	*task.CompletedAt = task.CompletedAt.UTC()
	task.Status, task.ActualQuantity = domain.Completed, &quantity
	_, err = t.tx.Exec(ctx, `
		INSERT INTO operations(task_id, type, product_id, source_cell_id, target_cell_id, quantity, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, task.ID, task.Type, task.ProductID, task.SourceCellID, task.TargetCellID, quantity, task.CompletedAt)
	return err
}

func (r *Repository) Operations(ctx context.Context, kind domain.TaskType, productID *int64) ([]domain.Operation, error) {
	rows, err := r.db.Query(ctx, `
		SELECT o.id, o.task_id, o.type, o.product_id, p.name, o.source_cell_id, o.target_cell_id,
		       source.address, target.address, o.quantity, o.created_at
		FROM operations o
		JOIN products p ON p.id = o.product_id
		LEFT JOIN cells source ON source.id = o.source_cell_id
		LEFT JOIN cells target ON target.id = o.target_cell_id
		WHERE ($1 = '' OR o.type = $1) AND ($2::bigint IS NULL OR o.product_id = $2)
		ORDER BY o.created_at DESC, o.id DESC
	`, kind, productID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.Operation, error) {
		var o domain.Operation
		err := row.Scan(&o.ID, &o.TaskID, &o.Type, &o.ProductID, &o.ProductName, &o.SourceCellID,
			&o.TargetCellID, &o.SourceAddress, &o.TargetAddress, &o.Quantity, &o.CreatedAt)
		o.CreatedAt = o.CreatedAt.UTC()
		return o, err
	})
}
