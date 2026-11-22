package fsblob

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

// A PUT that trickles in slower than the server's ReadTimeout must still
// succeed: the handler clears the per-request deadlines (a slow link uploading
// a large archive through the API server's 30s timeouts).
func TestPutSurvivesServerReadTimeout(t *testing.T) {
	s := newTestStore(t)
	srv := httptest.NewUnstartedServer(s.Handler())
	srv.Config.ReadTimeout = 150 * time.Millisecond
	srv.Start()
	t.Cleanup(srv.Close)

	putURL, err := s.LogPutURL(context.Background(), "org1", "exe1", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(putURL)

	pr, pw := io.Pipe()
	go func() {
		for range 4 {
			time.Sleep(100 * time.Millisecond)
			_, _ = pw.Write([]byte("chunk"))
		}
		_ = pw.Close()
	}()
	req, _ := http.NewRequest(http.MethodPut, srv.URL+u.RequestURI(), pr)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("PUT: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("PUT status=%d", resp.StatusCode)
	}
}
