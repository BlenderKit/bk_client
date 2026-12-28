package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUploadErrorsNameTheFileAndKeepTheServerReason(t *testing.T) {
	tests := []struct {
		name, infoBody, doneBody, want string
	}{
		{"refused before the transfer", `{"detail":{"file_type":["Bad type."]}}`, "", `Bad type.`},
		{"validation with a text", "", `{"detail":"File is empty."}`, `upload validation failed (400): File is empty.`},
		{"validation with fields", "", `{"detail":{"thumbnail":"Only PNG."}}`, `upload validation failed (400): {"detail":{"thumbnail":"Only PNG."}}`},
		{"validation without JSON", "", `oops`, `upload validation failed (400): oops`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var server *httptest.Server
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.URL.Path == "/api/v1/uploads/" && test.infoBody != "":
					http.Error(w, test.infoBody, http.StatusBadRequest)
				case r.URL.Path == "/api/v1/uploads/":
					w.WriteHeader(http.StatusCreated)
					w.Write([]byte(`{"s3UploadUrl":"` + server.URL + `/s3","uploadDoneUrl":"` + server.URL + `/done"}`))
				case r.URL.Path == "/done":
					w.WriteHeader(http.StatusBadRequest)
					w.Write([]byte(test.doneBody))
				}
			}))
			defer server.Close()

			oldServer, oldStore, oldAPI, oldUploads, oldID := Server, SettingsStore, ClientAPI, ClientUploads, SystemID
			defer func() {
				Server, SettingsStore, ClientAPI, ClientUploads, SystemID = oldServer, oldStore, oldAPI, oldUploads, oldID
			}()
			systemID := "test"
			Server, SettingsStore, ClientAPI, ClientUploads, SystemID = &server.URL, nil, server.Client(), server.Client(), &systemID

			path := filepath.Join(t.TempDir(), "chair.png")
			if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			defer close(done)
			go func() { // swallow the progress messages
				for {
					select {
					case <-TaskMessageCh:
					case <-done:
						return
					}
				}
			}()

			_, err := UploadAssetData([]UploadFile{{Type: "thumbnail", FilePath: path}}, AssetUploadRequestData{}, AssetsCreateResponse{ID: "1"}, false, "task")
			if err == nil {
				t.Fatal("UploadAssetData() error = nil")
			}
			if !strings.HasPrefix(err.Error(), `uploading thumbnail "chair.png": `) || !strings.Contains(err.Error(), test.want) {
				t.Errorf("UploadAssetData() error = %q, want the file name and %q", err, test.want)
			}
		})
	}
}
