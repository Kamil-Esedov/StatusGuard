package monitor

import (
	"errors"
	"time"
)

// Target представляет ресурс, доступность которого необходимо отслеживать.
type Target struct {
	ID              int       `json:"id"`
	Name            string    `json:"name"`
	URL             string    `json:"url"`
	Method          string    `json:"method"`
	ExpectedStatus  int       `json:"expected_status"`
	IntervalSeconds int       `json:"interval_seconds"`
	TimeoutSeconds  int       `json:"timeout_seconds"`
	Enabled         bool      `json:"enabled"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
	NextCheckAt     time.Time `json:"next_check_at"`
}

var (
	// ErrEmptyName возвращается, если название ресурса не указано.
	ErrEmptyName = errors.New("target name is empty")

	// ErrInvalidURL возвращается, если URL ресурса некорректен.
	ErrInvalidURL = errors.New("target URL is not valid")

	// ErrInvalidInterval возвращается, если интервал проверки
	// выходит за допустимые пределы.
	ErrInvalidInterval = errors.New("interval seconds is not valid. Expected value >= 10 and <= 86400 (24 hours)")

	// ErrInvalidTimeout возвращается, если время ожидания ответа
	// не соответствует установленным ограничениям.
	ErrInvalidTimeout = errors.New("timeout seconds is not valid. Expected value <= 30 and >= 1 and timeout must be at least twice the interval")

	// ErrInvalidMethod возвращается, если HTTP-метод не поддерживается.
	ErrInvalidMethod = errors.New("target method is not valid")

	// ErrInvalidExpectedStatus возвращается, если ожидаемый HTTP-статус некорректен.
	ErrInvalidExpectedStatus = errors.New("expected status is not valid")

	// ErrInvalidID возвращается, если передан некорректный идентификатор.
	ErrInvalidID = errors.New("input id is not valid")

	// ErrTargetNotFound возвращается, если ресурс с указанным ID не найден.
	ErrTargetNotFound = errors.New("target with such id not found")

	// ErrTimeout возвращается при превышении времени ожидания ответа.
	ErrTimeout = errors.New("response timeout")

	// ErrInternalServer возвращается при внутренней ошибке сервера.
	ErrInternalServer = errors.New("internal server error")
)

// UpdateTargetInput содержит данные для частичного обновления ресурса.
// Поля с nil не подлежат обновлению.
type UpdateTargetInput struct {
	ID              int
	Name            *string
	URL             *string
	Method          *string
	ExpectedStatus  *int
	IntervalSeconds *int
	TimeoutSeconds  *int
	Enabled         *bool
}
