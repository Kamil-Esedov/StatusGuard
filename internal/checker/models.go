package checker

import (
	"errors"
	"time"
)

// Result содержит результат HTTP-проверки цели мониторинга.
type Result struct {
	ID             int       `json:"id"`
	TargetID       int       `json:"target_id"`
	Status         string    `json:"status"`
	ResponseTimeMs int       `json:"response_time_ms"`
	HTTPStatus     *int      `json:"http_status"`
	ErrorMessage   *string   `json:"error_message"`
	CheckedAt      time.Time `json:"checked_at"`
}

var (
	// StatusUp означает, что цель вернула ожидаемый HTTP-статус.
	StatusUp   = "UP"
	// StatusDown означает, что запрос завершился ошибкой или цель вернула неожиданный статус.
	StatusDown = "DOWN"

	// ErrInvalidID возвращается при некорректном ID цели.
	ErrInvalidID       = errors.New("input target id is not vaild")
	// ErrInternalServer возвращается при внутренней ошибке хранилища.
	ErrInternalServer  = errors.New("internal server error")
	// ErrTimeout возвращается при превышении тайм-аута запроса к хранилищу.
	ErrTimeout         = errors.New("response timeout")
	// ErrResultsNotFound предназначена для обозначения отсутствия результатов проверки.
	ErrResultsNotFound = errors.New("results with this target id not found")
	// ErrInvalidLimit возвращается, если лимит результатов меньше единицы.
	ErrInvalidLimit    = errors.New("input limit is not valid")

	// ErrTooManyRequests возвращается, если ручная проверка ограничена rate limiter.
	ErrTooManyRequests = errors.New("too many requests")
)
