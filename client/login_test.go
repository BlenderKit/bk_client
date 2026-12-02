package main

import "testing"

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
