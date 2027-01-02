package monitor

import (
	"context"
	"net/http"
	"net/url"
	"strings"

	"go.uber.org/zap"
)

// MonitorRepository определяет контракт хранилища для работы с целями мониторинга.
type MonitorRepository interface {
	CreateTarget(ctx context.Context, target Target) (*Target, error)
	DeleteTarget(ctx context.Context, id int) error
	GetAllTargets(ctx context.Context) ([]Target, error)
	GetByID(ctx context.Context, id int) (*Target, error)
	UpdateTarget(ctx context.Context, target Target) (*Target, error)
}

// MonitorService реализует бизнес-логику управления целями мониторинга и их валидацию.
type MonitorService struct {
	repo   MonitorRepository
	logger *zap.Logger
}

// NewMonitorService создаёт новый экземпляр MonitorService.
func NewMonitorService(repo MonitorRepository, logger *zap.Logger) *MonitorService {
	return &MonitorService{repo: repo, logger: logger}
}

const (
	// MinCheckInterval — минимальный интервал между проверками цели (в секундах).
	MinCheckInterval = 10

	// MaxCheckInterval — максимальный интервал между проверками цели (24 часа в секундах).
	MaxCheckInterval = 24 * 60 * 60

	// MinCheckTimeout — минимальное время ожидания ответа от цели (в секундах).
	MinCheckTimeout = 1

	// MaxCheckTimeout — максимальное время ожидания ответа от цели (в секундах).
	MaxCheckTimeout = 30
)

// validTargetURL проверяет формат адреса при создании и обновлении цели.
// Hostname исключает порт, поэтому адрес без хоста (https://:443) не пройдёт проверку.
func validTargetURL(raw string) bool {
	u, err := url.ParseRequestURI(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != ""
}

// CreateTarget валидирует параметры и создаёт новую активную цель мониторинга.
//
// Правила валидации и значения по умолчанию:
//   - Поддерживаются только схемы HTTP/HTTPS и метод GET (пустой метод заменяется на GET).
//   - Ожидаемый статус вне диапазона 100–599 сбрасывается на 200.
//   - Тайм-аут не должен превышать половину интервала проверки.
//
// Возвращает ErrEmptyName, ErrInvalidURL, ErrInvalidMethod, ErrInvalidInterval
// или ErrInvalidTimeout при нарушении правил. Ошибки репозитория пробрасываются без изменений.
func (s *MonitorService) CreateTarget(
	ctx context.Context,
	name string,
	urlTarget string,
	method string,
	expectedStatus int,
	intervalSeconds int,
	timeoutSeconds int,
) (*Target, error) {
	if strings.TrimSpace(name) == "" {
		return nil, ErrEmptyName
	}

	if !validTargetURL(urlTarget) {
		return nil, ErrInvalidURL
	}

	if method == "" {
		method = http.MethodGet
	}
	method = strings.ToUpper(strings.TrimSpace(method))
	if method != http.MethodGet {
		return nil, ErrInvalidMethod
	}

	if expectedStatus < 100 || expectedStatus > 599 {
		expectedStatus = 200
	}

	if intervalSeconds < MinCheckInterval || intervalSeconds > MaxCheckInterval {
		return nil, ErrInvalidInterval
	}

	if timeoutSeconds < MinCheckTimeout || timeoutSeconds > MaxCheckTimeout || timeoutSeconds*2 > intervalSeconds {
		return nil, ErrInvalidTimeout
	}

	target := Target{
		Name:            name,
		URL:             urlTarget,
		Method:          method,
		ExpectedStatus:  expectedStatus,
		IntervalSeconds: intervalSeconds,
		TimeoutSeconds:  timeoutSeconds,
		Enabled:         true,
	}

	return s.repo.CreateTarget(ctx, target)
}

// DeleteTarget удаляет цель мониторинга по её ID.
//
// Возвращает ErrInvalidID при id <= 0 или ErrTargetNotFound, если цель не найдена.
// Остальные ошибки репозитория пробрасываются без изменений.
func (s *MonitorService) DeleteTarget(ctx context.Context, id int) error {
	if id <= 0 {
		return ErrInvalidID
	}

	return s.repo.DeleteTarget(ctx, id)
}

// GetTarget возвращает цель мониторинга по её ID.
//
// Возвращает ErrInvalidID при id <= 0 или ErrTargetNotFound, если цель не найдена.
// Остальные ошибки репозитория пробрасываются без изменений.
func (s *MonitorService) GetTarget(ctx context.Context, id int) (*Target, error) {
	if id <= 0 {
		return nil, ErrInvalidID
	}

	return s.repo.GetByID(ctx, id)
}

// GetAllTargets возвращает список всех целей мониторинга независимо от их активности.
// При отсутствии целей возвращает пустой срез. Ошибки репозитория пробрасываются без изменений.
func (s *MonitorService) GetAllTargets(ctx context.Context) ([]Target, error) {
	return s.repo.GetAllTargets(ctx)
}

// UpdateTarget частично обновляет существующую цель мониторинга по input.ID.
// Изменяются только поля, не равные nil.
//
// Правила валидации изменённых полей:
//   - URL должен содержать схему HTTP или HTTPS и непустой хост.
//   - Поддерживается только HTTP-метод GET.
//   - Ожидаемый статус должен быть в диапазоне 100–599.
//   - Итоговый тайм-аут не должен превышать половину интервала проверки.
//
// Возвращает ErrTargetNotFound, если цель не найдена, либо ошибку валидации
// (ErrEmptyName, ErrInvalidURL, ErrInvalidMethod, ErrInvalidExpectedStatus,
// ErrInvalidInterval, ErrInvalidTimeout). Ошибки репозитория пробрасываются без изменений.
func (s *MonitorService) UpdateTarget(ctx context.Context, input UpdateTargetInput) (*Target, error) {
	target, err := s.repo.GetByID(ctx, input.ID)
	if err != nil {
		return nil, err
	}

	if input.Name != nil {
		name := strings.TrimSpace(*input.Name)
		if name == "" {
			return nil, ErrEmptyName
		}
		target.Name = name
	}

	if input.URL != nil {
		if !validTargetURL(*input.URL) {
			return nil, ErrInvalidURL
		}
		target.URL = *input.URL
	}

	if input.Method != nil {
		method := strings.ToUpper(strings.TrimSpace(*input.Method))
		if method != http.MethodGet {
			return nil, ErrInvalidMethod
		}
		target.Method = method
	}

	if input.ExpectedStatus != nil {
		if *input.ExpectedStatus < 100 || *input.ExpectedStatus > 599 {
			return nil, ErrInvalidExpectedStatus
		}
		target.ExpectedStatus = *input.ExpectedStatus
	}

	if input.IntervalSeconds != nil {
		if *input.IntervalSeconds < MinCheckInterval || *input.IntervalSeconds > MaxCheckInterval {
			return nil, ErrInvalidInterval
		}
		target.IntervalSeconds = *input.IntervalSeconds
	}

	if input.TimeoutSeconds != nil {
		if *input.TimeoutSeconds < MinCheckTimeout || *input.TimeoutSeconds > MaxCheckTimeout {
			return nil, ErrInvalidTimeout
		}
		target.TimeoutSeconds = *input.TimeoutSeconds
	}

	if input.Enabled != nil {
		target.Enabled = *input.Enabled
	}

	if target.TimeoutSeconds*2 > target.IntervalSeconds {
		return nil, ErrInvalidTimeout
	}

	return s.repo.UpdateTarget(ctx, *target)
}
