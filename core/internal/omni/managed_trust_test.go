package omni

import (
	"context"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// Linux loads SSL_CERT_DIR once per process. Exercise both providers in a fresh process.
func TestManagedDirectoryModelTrust(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux system trust directories")
	}
	if endpoint := os.Getenv("VMCP_TEST_MANAGED_MODEL_ENDPOINT"); endpoint != "" {
		embed, err := NewHTTPEmbedder(endpoint+"/embedding", "model", "", false)
		if err != nil {
			t.Fatal(err)
		}
		vectors, err := embed.Embed(context.Background(), []string{"query"})
		if err != nil || len(vectors) != 1 || vectors[0][0] != 1 {
			t.Fatalf("embedding response: %v %v", vectors, err)
		}
		rank, err := NewHTTPReranker(endpoint+"/rerank", "model", "", false, time.Second*5)
		if err != nil {
			t.Fatal(err)
		}
		scores, err := rank.Rerank(context.Background(), "query", []Document{{Name: "tool"}})
		if err != nil || len(scores) != 1 || scores[0] != 0.9 {
			t.Fatalf("rerank response: %v %v", scores, err)
		}
		return
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/embedding":
			w.Write([]byte(`{"data":[{"index":0,"embedding":[1,0]}]}`))
		case "/rerank":
			w.Write([]byte(`{"results":[{"index":0,"relevance_score":0.9}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "model.pem"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0644); err != nil {
		t.Fatal(err)
	}
	child := exec.Command(os.Args[0], "-test.run=^TestManagedDirectoryModelTrust$")
	child.Env = append(os.Environ(), "SSL_CERT_DIR="+dir, "VMCP_TEST_MANAGED_MODEL_ENDPOINT="+srv.URL, "VMCP_EGRESS_ALLOW_CIDRS=127.0.0.0/8")
	if out, err := child.CombinedOutput(); err != nil {
		t.Fatalf("provider calls: %v\n%s", err, out)
	}
}
