package handler

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"meerkat/platform/apierrors"
	"meerkat/platform/observability"
	"meerkat/services/core/internal/showcase/processor"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

var showcaseGinOnce sync.Once

func setupShowcaseRouter(h Handler, accountID uuid.UUID) *gin.Engine {
	showcaseGinOnce.Do(func() { gin.SetMode(gin.TestMode) })
	r := gin.New()
	r.Use(func(c *gin.Context) {
		c.Set("Account-ID", accountID.String())
		c.Next()
	})
	r.POST("/showcase", h.HandleCreate)
	return r
}

func TestHandler_HandleCreate(t *testing.T) {
	t.Parallel()
	logger := observability.NewLogger()
	accountID := uuid.New()
	jobID := uuid.New()
	brief := "a showcase brief about a form component"

	tests := []struct {
		name       string
		body       string
		mocks      func(m *MockShowcaseProcessorIface)
		wantStatus int
		wantCode   string
		// wantMessage is checked only when set.
		wantMessage string
		wantBody    func(t *testing.T, body []byte)
		// followUp* send a second request that the mock answers with followUpErr.
		followUpErr    error
		followUpStatus int
		followUpCode   string
	}{
		{
			name: "returns 202 with job_id and status=capturing on success",
			body: `{"brief":"` + brief + `"}`,
			mocks: func(m *MockShowcaseProcessorIface) {
				m.EXPECT().CreateShowcaseJob(gomock.Any(), accountID, brief).
					Return(jobID, nil)
			},
			wantStatus: http.StatusAccepted,
			wantBody: func(t *testing.T, body []byte) {
				t.Helper()
				var got CreateShowcaseJobResponse
				require.NoError(t, json.Unmarshal(body, &got))
				assert.Equal(t, jobID.String(), got.JobID)
				assert.Equal(t, "capturing", got.Status)
			},
		},
		{
			name: "returns 400 STORYBOOK_NOT_CONFIGURED when processor returns ErrStorybookNotConfigured",
			body: `{"brief":"` + brief + `"}`,
			mocks: func(m *MockShowcaseProcessorIface) {
				m.EXPECT().CreateShowcaseJob(gomock.Any(), accountID, brief).
					Return(uuid.Nil, processor.ErrStorybookNotConfigured)
			},
			wantStatus: http.StatusBadRequest,
			wantCode:   "STORYBOOK_NOT_CONFIGURED",
		},
		{
			name: "returns 400 SHOWCASE_NO_COMPONENT_MATCH when processor returns ErrNoComponentMatch",
			body: `{"brief":"` + brief + `"}`,
			mocks: func(m *MockShowcaseProcessorIface) {
				m.EXPECT().CreateShowcaseJob(gomock.Any(), accountID, brief).
					Return(uuid.Nil, processor.ErrNoComponentMatch)
			},
			wantStatus: http.StatusBadRequest,
			wantCode:   "SHOWCASE_NO_COMPONENT_MATCH",
		},
		{
			name: "maps ErrPublishFailed to 503",
			body: `{"brief":"` + brief + `"}`,
			mocks: func(m *MockShowcaseProcessorIface) {
				m.EXPECT().CreateShowcaseJob(gomock.Any(), accountID, brief).
					Return(uuid.Nil, processor.ErrPublishFailed)
			},
			wantStatus: http.StatusServiceUnavailable,
			wantCode:   "SHOWCASE_ENQUEUE_FAILED",
			// The 503 mapping must not swallow the too-large error: the two sentinels map apart.
			followUpErr:    processor.ErrCaptureRequestTooLarge,
			followUpStatus: http.StatusBadRequest,
			followUpCode:   "SHOWCASE_REQUEST_TOO_LARGE",
		},
		{
			name: "maps ErrPublishFailed wrapped with its cause to 503",
			body: `{"brief":"` + brief + `"}`,
			mocks: func(m *MockShowcaseProcessorIface) {
				m.EXPECT().CreateShowcaseJob(gomock.Any(), accountID, brief).
					Return(uuid.Nil, fmt.Errorf("%w: %w", processor.ErrPublishFailed, errors.New("db exploded")))
			},
			wantStatus: http.StatusServiceUnavailable,
			wantCode:   "SHOWCASE_ENQUEUE_FAILED",
		},
		{
			name: "maps ErrCaptureRequestTooLarge to 400",
			body: `{"brief":"` + brief + `"}`,
			mocks: func(m *MockShowcaseProcessorIface) {
				m.EXPECT().CreateShowcaseJob(gomock.Any(), accountID, brief).
					Return(uuid.Nil, processor.ErrCaptureRequestTooLarge)
			},
			wantStatus:  http.StatusBadRequest,
			wantCode:    "SHOWCASE_REQUEST_TOO_LARGE",
			wantMessage: "The showcase request is too large. Pick a smaller component.",
		},
		{
			name: "returns 500 on an unrecognized/unwrapped processor error (AI transport failure)",
			body: `{"brief":"` + brief + `"}`,
			mocks: func(m *MockShowcaseProcessorIface) {
				m.EXPECT().CreateShowcaseJob(gomock.Any(), accountID, brief).
					Return(uuid.Nil, errors.New("ai transport error"))
			},
			wantStatus: http.StatusInternalServerError,
			wantCode:   "INTERNAL_ERROR",
		},
		{
			name:       "returns 400 on missing/empty brief (binding validation failure)",
			body:       `{"brief":""}`,
			mocks:      func(m *MockShowcaseProcessorIface) {},
			wantStatus: http.StatusBadRequest,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctrl := gomock.NewController(t)
			m := NewMockShowcaseProcessorIface(ctrl)
			tt.mocks(m)

			h := New(m, logger)
			router := setupShowcaseRouter(h, accountID)

			req := httptest.NewRequest(http.MethodPost, "/showcase", bytes.NewBufferString(tt.body))
			req.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			router.ServeHTTP(w, req)

			assert.Equal(t, tt.wantStatus, w.Code)

			if tt.wantCode != "" {
				var errResp apierrors.ErrorResponse
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &errResp))
				assert.Equal(t, tt.wantCode, errResp.Code)
				if tt.wantMessage != "" {
					assert.Equal(t, tt.wantMessage, errResp.Error)
				}
			}
			if tt.wantBody != nil {
				tt.wantBody(t, w.Body.Bytes())
			}
			if tt.followUpErr != nil {
				m.EXPECT().CreateShowcaseJob(gomock.Any(), accountID, brief).Return(uuid.Nil, tt.followUpErr)
				followUpReq := httptest.NewRequest(http.MethodPost, "/showcase", bytes.NewBufferString(tt.body))
				followUpReq.Header.Set("Content-Type", "application/json")
				followUpResp := httptest.NewRecorder()
				router.ServeHTTP(followUpResp, followUpReq)
				assert.Equal(t, tt.followUpStatus, followUpResp.Code)
				var followUpBody apierrors.ErrorResponse
				require.NoError(t, json.Unmarshal(followUpResp.Body.Bytes(), &followUpBody))
				assert.Equal(t, tt.followUpCode, followUpBody.Code)
			}
		})
	}
}
