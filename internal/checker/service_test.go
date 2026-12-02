package checker_test

import (
	"StatusGuard/internal/checker"
	"StatusGuard/internal/monitor"
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

type MockTargetProvider struct {
	GetByIDFunc func(ctx context.Context, id int) (*monitor.Target, error)
}

type MockCheckerRepository struct {
	SaveCallCount     int
	SaveFunc          func(ctx context.Context, result checker.Result) (*checker.Result, error)
	GetByTargetIDFunc func(ctx context.Context, targetID int, limit int) ([]checker.Result, error)
}

type MockrateLimiter struct {
	AllowFunc func(ctx context.Context, key string) (bool, time.Duration, error)
}

type MockRoundTripper struct {
	RoundTripFunc func(req *http.Request) (*http.Response, error)
}

type MockIncidentService struct {
	HandleCheckResultCallCount int
	HandleCheckResultFunc      func(ctx context.Context, target monitor.Target, result checker.Result) error
}

func (m *MockIncidentService) HandleCheckResult(ctx context.Context, target monitor.Target, result checker.Result) error {
	m.HandleCheckResultCallCount++
	if m.HandleCheckResultFunc != nil {
		return m.HandleCheckResultFunc(ctx, target, result)
	}
	return nil
}

func (t *MockTargetProvider) GetByID(ctx context.Context, id int) (*monitor.Target, error) {
	return t.GetByIDFunc(ctx, id)
}

func (c *MockCheckerRepository) Save(ctx context.Context, result checker.Result) (*checker.Result, error) {
	c.SaveCallCount++
	if c.SaveFunc != nil {
		return c.SaveFunc(ctx, result)
	}
	return &result, nil
}

func (c *MockCheckerRepository) GetByTargetID(ctx context.Context, targetID int, limit int) ([]checker.Result, error) {
	return c.GetByTargetIDFunc(ctx, targetID, limit)
}

func (r *MockrateLimiter) Allow(ctx context.Context, key string) (bool, time.Duration, error) {
	return r.AllowFunc(ctx, key)
}

func (m *MockRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if m.RoundTripFunc != nil {
		return m.RoundTripFunc(req)
	}

	return &http.Response{
		StatusCode: http.StatusInternalServerError,
	}, nil
}

func TestCheckerService_CheckManually(t *testing.T) {
	errDB := errors.New("simulated db failure")
	errRedis := errors.New("simulated redis timeout")
	errResponse := errors.New("dial tcp: i/o timeout")
	errIncident := errors.New("incident processing failed")

	tests := []struct {
		name              string
		targetErr         error
		limiterErr        error
		limited           bool
		retryAfter        time.Duration
		saveErr           error
		responseStatus    int
		requestErr        error
		incidentErr       error
		wantStatus        string
		wantErr           error
		wantHTTPCalls     int
		wantSaveCalls     int
		wantIncidentCalls int
	}{
		{
			name:          "Позитивный: успешная проверка передаётся обработчику инцидентов",
			wantStatus:    checker.StatusUp,
			wantHTTPCalls: 1, wantSaveCalls: 1, wantIncidentCalls: 1,
		},
		{
			name:      "Негативный: target не найден",
			targetErr: monitor.ErrTargetNotFound,
			wantErr:   monitor.ErrTargetNotFound,
		},
		{
			name:    "Негативный: слишком частые запросы",
			limited: true, retryAfter: 5 * time.Minute,
			wantErr: checker.ErrTooManyRequests,
		},
		{
			name:       "Негативный: ошибка инфраструктуры rate limiter",
			limiterErr: errRedis,
			wantErr:    errRedis,
		},
		{
			name:       "Негативный: ошибка сохранения не меняет инцидент",
			saveErr:    errDB,
			wantStatus: checker.StatusUp, wantErr: errDB,
			wantHTTPCalls: 1, wantSaveCalls: 1,
		},
		{
			name:           "Негативный: несохранённый DOWN не передаётся обработчику инцидентов",
			responseStatus: http.StatusInternalServerError,
			saveErr:        errDB,
			wantStatus:     checker.StatusDown, wantErr: errDB,
			wantHTTPCalls: 1, wantSaveCalls: 1,
		},
		{
			name:           "Позитивный: неожиданный HTTP-статус передаётся обработчику инцидентов",
			responseStatus: http.StatusInternalServerError,
			wantStatus:     checker.StatusDown,
			wantHTTPCalls:  1, wantSaveCalls: 1, wantIncidentCalls: 1,
		},
		{
			name:          "Позитивный: сетевая ошибка передаётся обработчику инцидентов",
			requestErr:    errResponse,
			wantStatus:    checker.StatusDown,
			wantHTTPCalls: 1, wantSaveCalls: 1, wantIncidentCalls: 1,
		},
		{
			name:          "Негативный: ошибка обработки UP логируется, результат возвращается",
			incidentErr:   errIncident,
			wantStatus:    checker.StatusUp,
			wantHTTPCalls: 1, wantSaveCalls: 1, wantIncidentCalls: 1,
		},
		{
			name:           "Негативный: ошибка обработки DOWN логируется, результат возвращается",
			responseStatus: http.StatusInternalServerError,
			incidentErr:    errIncident,
			wantStatus:     checker.StatusDown,
			wantHTTPCalls:  1, wantSaveCalls: 1, wantIncidentCalls: 1,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			target := monitor.Target{
				ID: 1, Name: "Test service", URL: "https://example.com/health",
				Method: http.MethodGet, ExpectedStatus: http.StatusOK, TimeoutSeconds: 5,
			}
			responseStatus := tc.responseStatus
			if responseStatus == 0 {
				responseStatus = http.StatusOK
			}

			targetProvider := &MockTargetProvider{
				GetByIDFunc: func(ctx context.Context, id int) (*monitor.Target, error) {
					if id != target.ID {
						t.Fatalf("expected target ID %d, got %d", target.ID, id)
					}
					return &target, tc.targetErr
				},
			}
			limiterCalls := 0
			limiter := &MockrateLimiter{
				AllowFunc: func(ctx context.Context, key string) (bool, time.Duration, error) {
					limiterCalls++
					if key != "statusguard:manual-check:1" {
						t.Fatalf("unexpected rate limit key: %s", key)
					}
					return !tc.limited, tc.retryAfter, tc.limiterErr
				},
			}
			httpCalls := 0
			client := &http.Client{Transport: &MockRoundTripper{
				RoundTripFunc: func(req *http.Request) (*http.Response, error) {
					httpCalls++
					if req.URL.String() != target.URL || req.Method != target.Method {
						t.Fatalf("unexpected request: %s %s", req.Method, req.URL)
					}
					if tc.requestErr != nil {
						return nil, tc.requestErr
					}
					return &http.Response{StatusCode: responseStatus, Body: http.NoBody}, nil
				},
			}}
			var savedResult checker.Result
			repo := &MockCheckerRepository{
				SaveFunc: func(ctx context.Context, result checker.Result) (*checker.Result, error) {
					if result.TargetID != target.ID || result.Status != tc.wantStatus {
						t.Fatalf("unexpected check result: %+v", result)
					}
					if result.CheckedAt.IsZero() {
						t.Fatal("check timestamp is missing")
					}
					if tc.requestErr != nil {
						if result.HTTPStatus != nil || result.ErrorMessage == nil || !strings.Contains(*result.ErrorMessage, tc.requestErr.Error()) {
							t.Fatalf("unexpected network error result: %+v", result)
						}
					} else {
						if result.HTTPStatus == nil || *result.HTTPStatus != responseStatus {
							t.Fatalf("unexpected HTTP status: %v", result.HTTPStatus)
						}
						if (result.ErrorMessage != nil) != (tc.wantStatus == checker.StatusDown) {
							t.Fatalf("unexpected check error message: %v", result.ErrorMessage)
						}
					}
					if tc.saveErr != nil {
						return nil, tc.saveErr
					}
					result.ID = 42
					savedResult = result
					return &result, nil
				},
			}
			incidentService := &MockIncidentService{
				HandleCheckResultFunc: func(ctx context.Context, gotTarget monitor.Target, result checker.Result) error {
					if repo.SaveCallCount != 1 || savedResult.ID != 42 {
						t.Fatal("incident must be processed after the result is saved")
					}
					if gotTarget != target || !reflect.DeepEqual(result, savedResult) {
						t.Fatalf("incident handler received unexpected target or result: %+v, %+v", gotTarget, result)
					}
					return tc.incidentErr
				},
			}
			core, recordedLogs := observer.New(zap.ErrorLevel)
			service := checker.NewCheckerService(incidentService, targetProvider, repo, limiter, client, zap.New(core))

			result, retryAfter, err := service.CheckManually(context.Background(), target.ID)

			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("expected error %v, got %v", tc.wantErr, err)
			}
			wantLimiterCalls := 1
			if tc.targetErr != nil {
				wantLimiterCalls = 0
			}
			if limiterCalls != wantLimiterCalls || httpCalls != tc.wantHTTPCalls || repo.SaveCallCount != tc.wantSaveCalls || incidentService.HandleCheckResultCallCount != tc.wantIncidentCalls {
				t.Fatalf("unexpected call counts: limiter=%d, HTTP=%d, save=%d, incident=%d", limiterCalls, httpCalls, repo.SaveCallCount, incidentService.HandleCheckResultCallCount)
			}
			if tc.limited {
				if retryAfter == nil || *retryAfter != tc.retryAfter {
					t.Fatalf("expected retry after %v, got %v", tc.retryAfter, retryAfter)
				}
			} else if retryAfter != nil {
				t.Fatalf("unexpected retry after: %v", retryAfter)
			}
			logs := recordedLogs.All()
			if tc.incidentErr != nil {
				if len(logs) != 1 || logs[0].Message != "failed to handle check result" {
					t.Fatalf("expected incident processing error log, got %+v", logs)
				}
			} else if len(logs) != 0 {
				t.Fatalf("unexpected error logs: %+v", logs)
			}
			if tc.wantErr != nil {
				if result != nil {
					t.Fatalf("expected no result, got %+v", result)
				}
				return
			}
			if result == nil || !reflect.DeepEqual(*result, savedResult) {
				t.Fatalf("expected saved result %+v, got %+v", savedResult, result)
			}
		})
	}
}

func TestCheckerService_CheckScheduled(t *testing.T) {
	type testCase struct {
		name                          string
		inputTarget                   monitor.Target
		mockHTTPBehavior              func(m *MockRoundTripper)
		mockCheckerRepositoryBehavior func(m *MockCheckerRepository)
		wantResult                    checker.Result
		wantLogError                  bool
	}

	var errResponseTimeout = errors.New("dial tcp: i/o timeout")
	var errMockDB = errors.New("simulated db failure")

	tests := []testCase{
		{
			name: "Позитивный: Успешная проверка target",
			inputTarget: monitor.Target{
				ID:             1,
				URL:            "http://example.com",
				Method:         http.MethodGet,
				TimeoutSeconds: 5,
				ExpectedStatus: http.StatusOK,
			},
			mockHTTPBehavior: func(m *MockRoundTripper) {
				m.RoundTripFunc = func(req *http.Request) (*http.Response, error) {
					return &http.Response{
						StatusCode: http.StatusOK,
					}, nil
				}
			},
			mockCheckerRepositoryBehavior: func(m *MockCheckerRepository) {
				m.SaveFunc = func(ctx context.Context, result checker.Result) (*checker.Result, error) {
					return &checker.Result{
						ID:     1,
						Status: checker.StatusUp,
					}, nil
				}
			},
			wantResult: checker.Result{
				ID:       0,
				TargetID: 1,
				Status:   checker.StatusUp,
			},
			wantLogError: false,
		},
		{
			name: "Позитивный: Успешное сохранение упавшего target",
			inputTarget: monitor.Target{
				ID:             1,
				URL:            "http://example.com",
				Method:         http.MethodGet,
				TimeoutSeconds: 5,
				ExpectedStatus: http.StatusOK,
			},
			mockHTTPBehavior: func(m *MockRoundTripper) {
				m.RoundTripFunc = func(req *http.Request) (*http.Response, error) {
					return nil, errResponseTimeout
				}
			},
			mockCheckerRepositoryBehavior: func(m *MockCheckerRepository) {
				m.SaveFunc = func(ctx context.Context, result checker.Result) (*checker.Result, error) {
					return &result, nil
				}
			},
			wantResult: checker.Result{
				ID:       0,
				TargetID: 1,
				Status:   checker.StatusDown,
			},
		},
		{
			name: "Негативный: Ошибка сохранения результата в БД",
			inputTarget: monitor.Target{
				ID:             1,
				URL:            "http://example.com",
				Method:         http.MethodGet,
				TimeoutSeconds: 5,
				ExpectedStatus: http.StatusOK,
			},
			mockHTTPBehavior: func(m *MockRoundTripper) {
				m.RoundTripFunc = func(req *http.Request) (*http.Response, error) {
					return &http.Response{
						StatusCode: http.StatusOK,
					}, nil
				}
			},
			mockCheckerRepositoryBehavior: func(m *MockCheckerRepository) {
				m.SaveFunc = func(ctx context.Context, result checker.Result) (*checker.Result, error) {
					return nil, errMockDB
				}
			},
			wantResult: checker.Result{
				ID:       0,
				TargetID: 1,
				Status:   checker.StatusUp,
			},
			wantLogError: true,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {

			mockCheckerRepo := &MockCheckerRepository{}
			if tc.mockCheckerRepositoryBehavior != nil {
				tc.mockCheckerRepositoryBehavior(mockCheckerRepo)
			}

			mockTransport := &MockRoundTripper{}
			if tc.mockHTTPBehavior != nil {
				tc.mockHTTPBehavior(mockTransport)
			}

			testClient := &http.Client{
				Transport: mockTransport,
			}

			core, recordedLogs := observer.New(zap.ErrorLevel)
			testLogger := zap.New(core)

			service := checker.NewCheckerService(
				nil,
				nil,
				mockCheckerRepo,
				nil,
				testClient,
				testLogger,
			)

			result := service.CheckScheduled(context.Background(), tc.inputTarget)

			if mockCheckerRepo.SaveCallCount != 1 {
				t.Fatalf("expected Save to be called 1 time, got %d", mockCheckerRepo.SaveCallCount)
			}

			if result.ID != tc.wantResult.ID || result.TargetID != tc.wantResult.TargetID || result.Status != tc.wantResult.Status {
				t.Fatalf("expected result %+v, got %+v", tc.wantResult, result)
			}

			logs := recordedLogs.All()
			if tc.wantLogError {
				if len(logs) != 1 {
					t.Fatalf("expected 1 error log, got %d", len(logs))
				}
				if logs[0].Message != "failed to save check result" {
					t.Errorf("unexpected error log message: %s", logs[0].Message)
				}
			} else {
				if len(logs) > 0 {
					t.Fatalf("expected no error logs, got %d", len(logs))
				}
			}
		})
	}
}

func TestCheckerService_GetCheckHistory(t *testing.T) {
	type testCase struct {
		name                          string
		inputTargetID                 int
		inputLimit                    int
		mockCheckerRepositoryBehavior func(t *testing.T, m *MockCheckerRepository)
		wantResult                    []checker.Result
		wantErr                       error
	}

	var errMockDB = errors.New("simulated database failure")

	tests := []testCase{
		{
			name:          "Позитивный: Успешно получен список",
			inputTargetID: 1,
			inputLimit:    2,
			mockCheckerRepositoryBehavior: func(t *testing.T, m *MockCheckerRepository) {
				m.GetByTargetIDFunc = func(ctx context.Context, targetID, limit int) ([]checker.Result, error) {
					if targetID != 1 {
						t.Errorf("expected targetID 1, got %d", targetID)
					}
					if limit != 2 {
						t.Errorf("expected limit 2, got %d", limit)
					}
					return []checker.Result{
						{ID: 1, TargetID: 1},
						{ID: 2, TargetID: 1},
					}, nil
				}
			},
			wantResult: []checker.Result{
				{ID: 1, TargetID: 1},
				{ID: 2, TargetID: 1},
			},
			wantErr: nil,
		},
		{
			name:          "Позитивный: Записей в базе данных не найдено (пустой результат)",
			inputTargetID: 1,
			inputLimit:    10,
			mockCheckerRepositoryBehavior: func(t *testing.T, m *MockCheckerRepository) {
				m.GetByTargetIDFunc = func(ctx context.Context, targetID, limit int) ([]checker.Result, error) {
					return []checker.Result{}, nil
				}
			},
			wantResult: []checker.Result{},
			wantErr:    nil,
		},
		{
			name:          "Негативный: Невалидный target ID",
			inputTargetID: -1,
			inputLimit:    2,
			mockCheckerRepositoryBehavior: func(t *testing.T, m *MockCheckerRepository) {
				m.GetByTargetIDFunc = func(ctx context.Context, targetID, limit int) ([]checker.Result, error) {
					t.Fatalf("repository method GetByTargetID should not have been called")
					return nil, nil
				}
			},
			wantResult: nil,
			wantErr:    checker.ErrInvalidID,
		},
		{
			name:          "Негативный: Ошибка базы данных",
			inputTargetID: 1,
			inputLimit:    2,
			mockCheckerRepositoryBehavior: func(t *testing.T, m *MockCheckerRepository) {
				m.GetByTargetIDFunc = func(ctx context.Context, targetID, limit int) ([]checker.Result, error) {
					return nil, errMockDB
				}
			},
			wantResult: nil,
			wantErr:    errMockDB,
		},
		{
			name:          "Негативный: Невалидный limit",
			inputTargetID: 1,
			inputLimit:    -1,
			mockCheckerRepositoryBehavior: func(t *testing.T, m *MockCheckerRepository) {
				m.GetByTargetIDFunc = func(ctx context.Context, targetID, limit int) ([]checker.Result, error) {
					t.Fatalf("repository method GetByTargetID should not have been called")
					return nil, nil
				}
			},
			wantResult: nil,
			wantErr:    checker.ErrInvalidLimit,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {

			mockCheckerRepo := &MockCheckerRepository{}
			if tc.mockCheckerRepositoryBehavior != nil {
				tc.mockCheckerRepositoryBehavior(t, mockCheckerRepo)
			}

			service := checker.NewCheckerService(
				nil,
				nil,
				mockCheckerRepo,
				nil,
				nil,
				zap.NewNop(),
			)

			result, err := service.GetCheckHistory(context.Background(), tc.inputTargetID, tc.inputLimit)

			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("epected error: %v, got: %v", tc.wantErr, err)
				}
				return
			}

			if err != nil {
				t.Fatalf("expected no error, got: %v", err)
			}

			if len(result) != len(tc.wantResult) {
				t.Fatalf("lenght mismatch: expected %d, got %d", len(tc.wantResult), len(result))
			}

			for i, res := range result {
				if tc.wantResult[i] != res {
					t.Fatalf("mismatch at index %d: expected %+v, got %+v", i, tc.wantResult[i], res)
				}
			}
		})
	}
}
