package mocks

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMockServer_ForCode(t *testing.T) {
	t.Parallel()

	const (
		codeA        = "code-a"
		codeB        = "code-b"
		responseA    = "response-for-code-a"
		responseB    = "response-for-code-b"
		tokenPath    = "/token"
		formBodyFull = "code=code-b&grant_type=authorization_code"
	)

	tests := []struct {
		name         string
		query        string
		formBody     string
		withMatcher  bool
		wantStatus   int
		wantResponse string
	}{
		{
			name:         "code B in the query gets the response of B",
			query:        "?code=" + url.QueryEscape(codeB),
			wantStatus:   http.StatusOK,
			wantResponse: responseB,
		},
		{
			name:         "code B in a form body gets the response of B",
			formBody:     formBodyFull,
			wantStatus:   http.StatusOK,
			wantResponse: responseB,
		},
		{
			name:         "code B in a form body passes the full body to the AssertBodyJSON matcher",
			formBody:     formBodyFull,
			withMatcher:  true,
			wantStatus:   http.StatusOK,
			wantResponse: responseB,
		},
		{
			name:       "a request with no code gets 500 because a code filter never matches through FIFO",
			wantStatus: http.StatusInternalServerError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mockServer := NewMockServer()
			t.Cleanup(mockServer.Stop)

			mockServer.Expect(t, http.MethodPost, tokenPath).
				ForCode(codeA).
				Return(http.StatusOK, []byte(responseA)).
				AnyTimes(t)

			expectationB := mockServer.Expect(t, http.MethodPost, tokenPath).
				ForCode(codeB).
				Return(http.StatusOK, []byte(responseB))
			if tt.withMatcher {
				expectationB = expectationB.AssertBodyJSON(func(body []byte) error {
					if string(body) != tt.formBody {
						return fmt.Errorf("matcher got body %q, want %q", body, tt.formBody)
					}
					return nil
				})
			}
			expectationB.AnyTimes(t)

			var requestBody io.Reader
			if tt.formBody != "" {
				requestBody = strings.NewReader(tt.formBody)
			}
			request, err := http.NewRequest(http.MethodPost, mockServer.Server.URL+tokenPath+tt.query, requestBody)
			require.NoError(t, err)
			if tt.formBody != "" {
				request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			}

			response, err := http.DefaultClient.Do(request)
			require.NoError(t, err)
			defer response.Body.Close()
			responseBody, err := io.ReadAll(response.Body)
			require.NoError(t, err)

			assert.Equal(t, tt.wantStatus, response.StatusCode)
			if tt.wantResponse != "" {
				assert.Equal(t, tt.wantResponse, string(responseBody))
			} else {
				assert.NotContains(t, string(responseBody), responseA)
				assert.NotContains(t, string(responseBody), responseB)
			}
		})
	}
}
