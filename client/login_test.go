package main

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOAuth2VerificationDataHandlerDoesNotLogSecrets(t *testing.T) {
	var output bytes.Buffer
	previousLog := BKLog
	BKLog = log.New(&output, "", 0)
	OAuth2SessionsMux.Lock()
	previousSessions := OAuth2Sessions
	OAuth2Sessions = make(map[string]OAuth2VerificationData)
	OAuth2SessionsMux.Unlock()
	t.Cleanup(func() {
		BKLog = previousLog
		OAuth2SessionsMux.Lock()
		OAuth2Sessions = previousSessions
		OAuth2SessionsMux.Unlock()
	})

	data := OAuth2VerificationData{
		MinimalTaskData: MinimalTaskData{AppID: 12345},
		CodeVerifier:    "test-private-code-verifier",
		State:           "test-private-oauth-state",
	}
	body, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/oauth2/verification_data", bytes.NewReader(body))
	response := httptest.NewRecorder()
	OAuth2VerificationDataHandler(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.Code, http.StatusOK)
	}
	OAuth2SessionsMux.Lock()
	stored := OAuth2Sessions[data.State]
	OAuth2SessionsMux.Unlock()
	if stored != data {
		t.Error("OAuth verification data was not preserved")
	}
	if !strings.Contains(output.String(), "Add-on (12345) has created OAuth2 session.") {
		t.Error("OAuth session creation was not logged")
	}
	for _, secret := range []string{data.CodeVerifier, data.State} {
		if strings.Contains(output.String(), secret) {
			t.Error("OAuth session log contains a secret")
		}
	}
}

func TestRefreshErrorResult(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		body      []byte
		retryable bool
		reauth    bool
		errorCode string
	}{
		{
			name:      "invalid grant requires login",
			status:    400,
			body:      []byte(`{"error":"invalid_grant"}`),
			reauth:    true,
			errorCode: "invalid_grant",
		},
		{name: "other client error is not retried", status: 400},
		{name: "network failure is retried", status: -1, retryable: true},
		{name: "rate limit is retried", status: 429, retryable: true},
		{name: "server failure is retried", status: 503, retryable: true},
		{name: "malformed success response is retried", status: 200, retryable: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := refreshErrorResult("refresh-token", tt.status, tt.body)
			if got["refresh_error"] != true {
				t.Fatal("refresh_error was not set")
			}
			if got["retryable"] != tt.retryable {
				t.Errorf("retryable = %v, want %v", got["retryable"], tt.retryable)
			}
			if got["reauth_required"] != tt.reauth {
				t.Errorf("reauth_required = %v, want %v", got["reauth_required"], tt.reauth)
			}
			if got["error_code"] != tt.errorCode {
				t.Errorf("error_code = %v, want %q", got["error_code"], tt.errorCode)
			}
		})
	}
}

func TestRefreshErrorResultOmitsRefreshMetadataForLoginExchange(t *testing.T) {
	if got := refreshErrorResult("", 400, []byte(`{"error":"invalid_grant"}`)); got != nil {
		t.Fatalf("refresh error result for authorization-code flow = %v, want nil", got)
	}
}
