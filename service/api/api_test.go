package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestContextUsageReadsTotalPromptTokens(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/slots" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		// n_prompt_tokens (total context fill) must win over
		// n_prompt_tokens_processed (per-request increment, which is 59 here).
		w.Write([]byte(`[
			{"n_ctx": 65536, "n_prompt_tokens": 900, "n_prompt_tokens_processed": 59},
			{"n_ctx": 65536}
		]`))
	}))
	defer srv.Close()

	a := NewApi(srv.URL)
	u, err := a.ContextUsage(context.Background(), "small-qwen")
	if err != nil {
		t.Fatal(err)
	}
	if u.Max != 65536 {
		t.Errorf("Max = %d, want 65536", u.Max)
	}
	if u.Used != 900 {
		t.Errorf("Used = %d, want 900 (total n_prompt_tokens, not the 59 processed increment)", u.Used)
	}
}
