package checker

import (
	"StatusGuard/internal/monitor"
	"context"
	"fmt"
	"net/http"
	"time"

	"go.uber.org/zap"
)

// TargetProvider определяет контракт для получения данных о целях мониторинга из хранилища.
type TargetProvider interface {
	GetByID(ctx context.Context, id int) (*monitor.Target, error)
}

// CheckerRepository определяет контракт хранилища результатов проверок.
type CheckerRepository interface {
	Save(ctx context.Context, result Result) (*Result, error)
	GetByTargetID(ctx context.Context, targetID int, limit int) ([]Result, error)
}

// RateLimiter ограничивает частоту ручных проверок.
type RateLimiter interface {
	Allow(ctx context.Context, key string) (bool, time.Duration, error)
}

// IncidentService передаёт результат проверки для обработки инцидента.
type IncidentService interface {
	HandleCheckResult(ctx context.Context, target monitor.Target, result Result) error
}

// CheckerService выполняет HTTP-проверки целей и управляет их результатами.
type CheckerService struct {
	incidentService IncidentService
	targetsProvider TargetProvider
	checkerRepo     CheckerRepository
	rateLimiter     RateLimiter
	client          *http.Client
	logger          *zap.Logger
}

// NewCheckerService создаёт новый экземпляр CheckerService с переданными зависимостями.
// Все аргументы обязательны и не должны быть nil.
func NewCheckerService(incidentService IncidentService, targetsProvider TargetProvider, checkerRepo CheckerRepository, rateLimiter RateLimiter, httpClient *http.Client, logger *zap.Logger) *CheckerService {
	return &CheckerService{
		incidentService: incidentService,
		targetsProvider: targetsProvider,
		checkerRepo:     checkerRepo,
		rateLimiter:     rateLimiter,
		client:          httpClient,
		logger:          logger,
	}
}

// CheckManually проверяет цель по её ID с учётом ограничения частоты запросов.
// После проверки сохраняет результат и передаёт сохранённую запись обработчику инцидентов.
//
// Возвращает ErrTooManyRequests и время до следующей попытки, если проверка ограничена.
// Ошибки получения цели, ограничителя и сохранения результата возвращаются без изменений.
// Ошибка обработки инцидента логируется и не влияет на возвращаемый результат.
func (s *CheckerService) CheckManually(ctx context.Context, id int) (*Result, *time.Duration, error) {
	target, err := s.targetsProvider.GetByID(ctx, id)
	if err != nil {
		return nil, nil, err
	}

	key := fmt.Sprintf("statusguard:manual-check:%d", target.ID)

	allowed, retryAfter, err := s.rateLimiter.Allow(ctx, key)
	if err != nil {
		return nil, nil, err
	}

	if !allowed {
		return nil, &retryAfter, ErrTooManyRequests
	}

	result := s.executeCheck(ctx, target)

	savedResult, err := s.checkerRepo.Save(ctx, result)
	if err != nil {
		return nil, nil, err
	}

	if err := s.incidentService.HandleCheckResult(ctx, *target, *savedResult); err != nil {
		s.logger.Error("failed to handle check result", zap.Int("target_id", target.ID), zap.Error(err))
	}

	return savedResult, nil, nil
}

// CheckScheduled выполняет фоновую проверку переданной цели и сохраняет результат.
// Если сохранить результат не удалось, ошибка записывается в лог; результат проверки всё равно возвращается.
func (s *CheckerService) CheckScheduled(ctx context.Context, target monitor.Target) Result {
	result := s.executeCheck(ctx, &target)

	if _, err := s.checkerRepo.Save(ctx, result); err != nil {
		s.logger.Error("failed to save check result",
			zap.Int("target_id", target.ID),
			zap.Error(err),
		)
	}

	return result
}

// executeCheck отправляет HTTP-запрос с тайм-аутом цели и формирует результат проверки.
func (s *CheckerService) executeCheck(ctx context.Context, target *monitor.Target) Result {
	start := time.Now()

	checkCtx, cancel := context.WithTimeout(
		ctx,
		time.Duration(target.TimeoutSeconds)*time.Second,
	)
	defer cancel()

	req, err := http.NewRequestWithContext(
		checkCtx,
		target.Method,
		target.URL,
		nil,
	)
	if err != nil {
		msg := err.Error()

		return Result{
			TargetID:       target.ID,
			Status:         StatusDown,
			ResponseTimeMs: int(time.Since(start).Milliseconds()),
			ErrorMessage:   &msg,
			CheckedAt:      time.Now(),
		}
	}

	resp, err := s.client.Do(req)
	if err != nil {
		msg := err.Error()

		return Result{
			TargetID:       target.ID,
			Status:         StatusDown,
			ResponseTimeMs: int(time.Since(start).Milliseconds()),
			ErrorMessage:   &msg,
			CheckedAt:      time.Now(),
		}
	}
	defer resp.Body.Close()

	httpStatus := resp.StatusCode

	status := StatusUp
	var errMsg *string

	if resp.StatusCode != target.ExpectedStatus {
		status = StatusDown
		msg := fmt.Sprintf("expected status %d, got %d", target.ExpectedStatus, resp.StatusCode)
		errMsg = &msg
	}

	return Result{
		TargetID:       target.ID,
		Status:         status,
		HTTPStatus:     &httpStatus,
		ResponseTimeMs: int(time.Since(start).Milliseconds()),
		ErrorMessage:   errMsg,
		CheckedAt:      time.Now(),
	}
}

// GetCheckHistory возвращает последние результаты проверок цели.
//
// Возвращает ErrInvalidID при targetID <= 0 и ErrInvalidLimit при limit < 1.
// Ошибки хранилища пробрасываются без изменений.
func (s *CheckerService) GetCheckHistory(ctx context.Context, targetID int, limit int) ([]Result, error) {
	if targetID <= 0 {
		return nil, ErrInvalidID
	}

	if limit < 1 {
		return nil, ErrInvalidLimit
	}

	return s.checkerRepo.GetByTargetID(ctx, targetID, limit)
}
