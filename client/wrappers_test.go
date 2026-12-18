package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestResolveTaskType(t *testing.T) {
	tests := []struct {
		name, requested, want string
		wantErr               bool
	}{
		{"default", "", "search", false},
		{"collections", "collections/list", "collections/list", false},
		{"reserved", "login", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveTaskType(tt.requested, "search")
			if got != tt.want || (err != nil) != tt.wantErr {
				t.Errorf("resolveTaskType(%q) = %q, %v", tt.requested, got, err)
			}
		})
	}
}

func TestHandlersRejectReservedTaskType(t *testing.T) {
	for name, handler := range map[string]http.HandlerFunc{
		"nonblocking_request": NonblockingRequestHandler,
		"asset_search":        assetSearchHandler,
	} {
		t.Run(name, func(t *testing.T) {
			w := httptest.NewRecorder()
			handler(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"task_type": "login"}`)))
			if w.Code != http.StatusBadRequest {
				t.Errorf("status = %d, want %d", w.Code, http.StatusBadRequest)
			}
		})
	}
}
