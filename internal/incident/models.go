package incident

import (
	"errors"
	"time"
)

// Status описывает состояние инцидента.
type Status string

const (
	// StatusOpen означает, что инцидент ещё не разрешён.
	StatusOpen Status = "open"
	// StatusResolved означает, что цель восстановилась и инцидент закрыт.
	StatusResolved Status = "resolved"
)

// Incident содержит сведения о сбое цели мониторинга и его разрешении.
type Incident struct {
	ID           int        `json:"id"`
	TargetID     int        `json:"target_id"`
	Status       Status     `json:"status"`
	StartedAt    time.Time  `json:"started_at"`
	ResolvedAt   *time.Time `json:"resolved_at"`
	LastError    *string    `json:"last_error"`
	ChecksFailed int        `json:"checks_failed"`
}

var (
	// ErrTimeout возвращается, если запрос к хранилищу превысил допустимое время.
	ErrTimeout = errors.New("response timeout")
	// ErrNotFound возвращается, если хранилище не нашло инциденты.
	ErrNotFound = errors.New("incidents not found")
	// ErrInternalServer возвращается при внутренней ошибке чтения инцидентов.
	ErrInternalServer = errors.New("internal server error")
	// ErrInvalidTargetID возвращается, если идентификатор цели меньше или равен нулю.
	ErrInvalidTargetID = errors.New("invalid target id")
)
