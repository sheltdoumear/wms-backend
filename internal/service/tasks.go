package service

import (
	"context"
	"strings"

	"warehouse-backend/internal/domain"
	"warehouse-backend/internal/repository"
)

type Tasks struct {
	repo *repository.Repository
}

func NewTasks(repo *repository.Repository) *Tasks { return &Tasks{repo: repo} }

func (s *Tasks) Create(ctx context.Context, input domain.TaskCreate) (domain.Task, error) {
	if !input.Type.Valid() {
		return domain.Task{}, domain.Invalid("Неизвестный тип задания")
	}
	if input.ProductID <= 0 || input.PlannedQuantity <= 0 {
		return domain.Task{}, domain.Invalid("product_id и planned_quantity должны быть положительными")
	}
	if err := validateCellFields(input.Type, input.SourceCellID, input.TargetCellID); err != nil {
		return domain.Task{}, err
	}
	if input.Type == domain.Movement && *input.SourceCellID == *input.TargetCellID {
		return domain.Task{}, domain.Invalid("Ячейки перемещения должны отличаться")
	}
	return s.repo.CreateTask(ctx, input)
}

func validateCellFields(kind domain.TaskType, source, target *int64) error {
	if (source != nil) != (kind != domain.Placement) || (target != nil) != (kind != domain.Picking) {
		return domain.Invalid("Укажите идентификаторы ячеек для выбранного типа задания")
	}
	if (source != nil && *source <= 0) || (target != nil && *target <= 0) {
		return domain.Invalid("Идентификаторы ячеек должны быть положительными")
	}
	return nil
}

func (s *Tasks) ValidateCode(ctx context.Context, id int64, code string) (domain.Product, error) {
	if strings.TrimSpace(code) == "" {
		return domain.Product{}, domain.Invalid("Укажите товарный код")
	}
	task, err := s.repo.Task(ctx, id)
	if err != nil {
		return domain.Product{}, err
	}
	product, err := s.repo.ProductByCode(ctx, code)
	if err != nil {
		return domain.Product{}, err
	}
	if product.ID != task.ProductID {
		return domain.Product{}, domain.ErrCodeMismatch
	}
	return product, nil
}

func (s *Tasks) Confirm(ctx context.Context, id int64, input domain.TaskConfirm) (domain.Task, error) {
	var task domain.Task
	err := s.repo.InTaskTransaction(ctx, func(tx repository.TaskTx) error {
		var err error
		task, err = tx.LockTask(ctx, id)
		if err != nil {
			return err
		}
		if task.Status == domain.Completed {
			return domain.ErrCompleted
		}
		if input.ActualQuantity <= 0 || input.ActualQuantity > task.PlannedQuantity {
			return domain.Invalid("Фактическое количество должно быть положительным и не больше запланированного")
		}
		if err := validateCellFields(task.Type, input.SourceCellID, input.TargetCellID); err != nil {
			return err
		}
		if !sameID(input.SourceCellID, task.SourceCellID) || !sameID(input.TargetCellID, task.TargetCellID) {
			return domain.ErrCellMismatch
		}
		if task.Type == domain.Picking {
			if input.ScannedCode == nil || strings.TrimSpace(*input.ScannedCode) == "" {
				return domain.Invalid("При отборе укажите scanned_code")
			}
			product, err := tx.ProductByCode(ctx, *input.ScannedCode)
			if err != nil {
				return err
			}
			if product.ID != task.ProductID {
				return domain.ErrCodeMismatch
			}
		} else if input.ScannedCode != nil {
			return domain.Invalid("Поле scanned_code используется при отборе")
		}
		return tx.ApplyConfirmation(ctx, &task, input.ActualQuantity)
	})
	return task, err
}

func sameID(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}
