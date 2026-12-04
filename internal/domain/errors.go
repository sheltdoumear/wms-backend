package domain

type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func Invalid(message string) *Error {
	return &Error{Code: "VALIDATION_ERROR", Message: message}
}

var (
	ErrProductNotFound = &Error{"PRODUCT_NOT_FOUND", "Товар не найден"}
	ErrCellNotFound    = &Error{"CELL_NOT_FOUND", "Ячейка не найдена"}
	ErrTaskNotFound    = &Error{"TASK_NOT_FOUND", "Задание не найдено"}
	ErrUnknownCode     = &Error{"UNKNOWN_PRODUCT_CODE", "Неизвестный код товара"}
	ErrCodeMismatch    = &Error{"PRODUCT_CODE_MISMATCH", "Код не соответствует товару задания"}
	ErrCellMismatch    = &Error{"CELL_MISMATCH", "Ячейки не соответствуют заданию"}
	ErrInsufficient    = &Error{"INSUFFICIENT_STOCK", "Недостаточно товара в ячейке"}
	ErrCompleted       = &Error{"TASK_ALREADY_COMPLETED", "Задание уже выполнено"}
	ErrInternal        = &Error{"INTERNAL_ERROR", "Внутренняя ошибка сервера"}
)
