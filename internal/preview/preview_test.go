package preview

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPreviewManagerStartProxyAndCleanStop(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	mgr := NewManager()
	t.Cleanup(mgr.Shutdown)

	// Start a tiny Python or Node HTTP server on $PORT.
	cmd := `node -e "require('http').createServer((req,res)=>{res.end('ok:'+req.url)}).listen(process.env.PORT,'127.0.0.1')"`
	inst, err := mgr.Start(ctx, "CORE-42", t.TempDir(), cmd)
	if err != nil {
		t.Fatalf("Start preview: %v", err)
	}
	if inst.Status != "running" || inst.Port == 0 {
		t.Fatalf("expected running preview, got %+v", inst)
	}

	// Verify reverse proxy forwards cleanly and does NOT emit wildcard CORS.
	req := httptest.NewRequest(http.MethodGet, "/previews/CORE-42/hello", nil)
	rec := httptest.NewRecorder()
	mgr.ServeProxy(rec, req, "CORE-42")
	body, _ := io.ReadAll(rec.Result().Body)
	if rec.Code != http.StatusOK || strings.TrimSpace(string(body)) != "ok:/hello" {
		t.Fatalf("unexpected proxy response: %d %q", rec.Code, string(body))
	}
	if rec.Header().Get("Access-Control-Allow-Origin") == "*" {
		t.Fatal("preview proxy must never send Access-Control-Allow-Origin: *")
	}

	if err := mgr.Stop("CORE-42"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if _, ok := mgr.Get("CORE-42"); ok {
		t.Fatal("expected preview removed after Stop")
	}
}
