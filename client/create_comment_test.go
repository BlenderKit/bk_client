package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCreateCommentReportsTheResultOfThePost(t *testing.T) {
	tests := []struct {
		name, body, wantErr string
		status              int
	}{
		{"published", `{"id":1}`, "", http.StatusCreated},
		{"held for moderation", `{}`, "", http.StatusAccepted},
		{"refused", `["reply_to"]`, `["reply_to"] (400 Bad Request)`, http.StatusBadRequest},
		{"refused with an object", `{"detail":"No."}`, `{"detail":"No."} (403 Forbidden)`, http.StatusForbidden},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.Method == http.MethodPost {
					w.WriteHeader(test.status)
					w.Write([]byte(test.body))
					return
				}
				w.Write([]byte(`{"form":{"timestamp":"1","securityHash":"x"},"results":[]}`))
			}))
			defer server.Close()

			oldServer, oldStore, oldAPI, oldID := Server, SettingsStore, ClientAPI, SystemID
			oldAdd, oldFinish, oldError := AddTaskCh, TaskFinishCh, TaskErrorCh
			defer func() {
				Server, SettingsStore, ClientAPI, SystemID = oldServer, oldStore, oldAPI, oldID
				AddTaskCh, TaskFinishCh, TaskErrorCh = oldAdd, oldFinish, oldError
			}()
			systemID := "test"
			Server, SettingsStore, ClientAPI, SystemID = &server.URL, nil, server.Client(), &systemID
			AddTaskCh, TaskFinishCh, TaskErrorCh = make(chan *Task, 9), make(chan *TaskFinish, 9), make(chan *TaskError, 9)

			CreateComment(CreateCommentData{AssetID: "asset", CommentText: "text"})
			if test.wantErr == "" {
				// The comment itself, then the refreshed comment list.
				if finished := <-TaskFinishCh; finished.Message != "Comment created" {
					t.Errorf("finished with %q", finished.Message)
				}
				<-TaskFinishCh
				return
			}
			select {
			case failed := <-TaskErrorCh:
				if !strings.Contains(failed.Error.Error(), test.wantErr) {
					t.Errorf("error %q does not contain %q", failed.Error, test.wantErr)
				}
			default:
				t.Error("refused comment was not reported as an error")
			}
		})
	}
}
