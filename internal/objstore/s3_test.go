package objstore

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestClient_SigV4_PutGetDeleteAndTestConnection(t *testing.T) {
	var (
		mu      sync.Mutex
		objects = make(map[string][]byte)
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential=testkey/") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Header.Get("X-Amz-Date") == "" || r.Header.Get("X-Amz-Content-Sha256") == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case http.MethodHead:
			if r.URL.Path == "/mybucket" {
				w.WriteHeader(http.StatusOK)
				return
			}
			w.WriteHeader(http.StatusNotFound)
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			objects[r.URL.Path] = body
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			data, ok := objects[r.URL.Path]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		case http.MethodDelete:
			delete(objects, r.URL.Path)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer srv.Close()

	client := New(Config{
		Enabled:   true,
		Endpoint:  srv.URL,
		Region:    "us-east-1",
		Bucket:    "mybucket",
		AccessKey: "testkey",
		SecretKey: "testsecret",
		Prefix:    "attachments",
		PathStyle: true,
	})
	if !client.Enabled() {
		t.Fatal("expected S3 client enabled")
	}

	ctx := context.Background()
	if err := client.TestConnection(ctx); err != nil {
		t.Fatalf("TestConnection: %v", err)
	}

	payload := []byte("PDF attachment payload bytes")
	key, err := client.PutAttachment(ctx, "email-1", "att-1", "invoice 2026.pdf", "application/pdf", payload)
	if err != nil {
		t.Fatalf("PutAttachment: %v", err)
	}
	if key != "attachments/email-1/att-1-invoice_2026.pdf" {
		t.Fatalf("unexpected object key: %q", key)
	}

	got, err := client.GetAttachment(ctx, key)
	if err != nil {
		t.Fatalf("GetAttachment: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("downloaded bytes mismatch: got %q", string(got))
	}

	if err := client.DeleteAttachment(ctx, key); err != nil {
		t.Fatalf("DeleteAttachment: %v", err)
	}
	if _, err := client.GetAttachment(ctx, key); err == nil {
		t.Fatal("expected error fetching deleted object")
	}
}
