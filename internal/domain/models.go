package domain

import "time"

type Product struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	SKU       string    `json:"sku"`
	Code      string    `json:"code"`
	CreatedAt time.Time `json:"created_at"`
}

type ProductStock struct {
	CellID   int64  `json:"cell_id"`
	Address  string `json:"address"`
	Quantity int64  `json:"quantity"`
}

type CellStock struct {
	ProductID   int64  `json:"product_id"`
	ProductName string `json:"product_name"`
	Quantity    int64  `json:"quantity"`
}

type Cell struct {
	ID       int64       `json:"id"`
	Address  string      `json:"address"`
	Zone     string      `json:"zone"`
	Row      int32       `json:"row"`
	Column   int32       `json:"column"`
	Capacity *int32      `json:"capacity"`
	Occupied bool        `json:"occupied"`
	Stocks   []CellStock `json:"stocks"`
}

type TaskType string

const (
	Placement TaskType = "placement"
	Movement  TaskType = "movement"
	Picking   TaskType = "picking"
)

func (t TaskType) Valid() bool {
	return t == Placement || t == Movement || t == Picking
}

type TaskStatus string

const (
	Pending   TaskStatus = "pending"
	Completed TaskStatus = "completed"
)

type Task struct {
	ID              int64      `json:"id"`
	Type            TaskType   `json:"type"`
	Status          TaskStatus `json:"status"`
	ProductID       int64      `json:"product_id"`
	ProductName     string     `json:"product_name"`
	SourceCellID    *int64     `json:"source_cell_id"`
	TargetCellID    *int64     `json:"target_cell_id"`
	SourceAddress   *string    `json:"source_address"`
	TargetAddress   *string    `json:"target_address"`
	PlannedQuantity int32      `json:"planned_quantity"`
	ActualQuantity  *int32     `json:"actual_quantity"`
	CreatedAt       time.Time  `json:"created_at"`
	CompletedAt     *time.Time `json:"completed_at"`
}

type TaskCreate struct {
	Type            TaskType `json:"type"`
	ProductID       int64    `json:"product_id"`
	SourceCellID    *int64   `json:"source_cell_id"`
	TargetCellID    *int64   `json:"target_cell_id"`
	PlannedQuantity int32    `json:"planned_quantity"`
}

type TaskConfirm struct {
	ActualQuantity int32   `json:"actual_quantity"`
	SourceCellID   *int64  `json:"source_cell_id"`
	TargetCellID   *int64  `json:"target_cell_id"`
	ScannedCode    *string `json:"scanned_code"`
}

type ValidateCode struct {
	Code string `json:"code"`
}

type Operation struct {
	ID            int64     `json:"id"`
	TaskID        int64     `json:"task_id"`
	Type          TaskType  `json:"type"`
	ProductID     int64     `json:"product_id"`
	ProductName   string    `json:"product_name"`
	SourceCellID  *int64    `json:"source_cell_id"`
	TargetCellID  *int64    `json:"target_cell_id"`
	SourceAddress *string   `json:"source_address"`
	TargetAddress *string   `json:"target_address"`
	Quantity      int32     `json:"quantity"`
	CreatedAt     time.Time `json:"created_at"`
}
