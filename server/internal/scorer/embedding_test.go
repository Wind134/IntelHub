package scorer

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"intel-hub/internal/config"
	"intel-hub/internal/model"
)

func TestEmbeddingVectorMathAndEncoding(t *testing.T) {
	v := NormalizeL2([]float32{3, 4})
	if math.Abs(float64(v[0])-0.6) > 1e-5 || math.Abs(float64(v[1])-0.8) > 1e-5 {
		t.Fatalf("unexpected L2 normalization: %v", v)
	}
	if dot := DotNormalized(v, v); math.Abs(dot-1.0) > 1e-5 {
		t.Fatalf("expected self dot ~1.0, got %f", dot)
	}
	blob := EncodeFloat32LE(v)
	decoded := DecodeFloat32LE(blob)
	if len(decoded) != 2 || math.Abs(float64(decoded[0]-v[0])) > 1e-6 || math.Abs(float64(decoded[1]-v[1])) > 1e-6 {
		t.Fatalf("float32 LE roundtrip mismatch: got %v want %v", decoded, v)
	}
}

func TestEmbeddingClientBatchOrderAndUsageHook(t *testing.T) {
	var gotUA string
	var gotDims float64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/embeddings" {
			http.NotFound(w, r)
			return
		}
		gotUA = r.Header.Get("User-Agent")
		var req map[string]any
		_ = json.NewDecoder(r.Body).Decode(&req)
		if d, ok := req["dimensions"].(float64); ok {
			gotDims = d
		}
		// Return out-of-order indices to verify index-based reassembly
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]any{
				{"index": 1, "embedding": []float32{0, 5}},
				{"index": 0, "embedding": []float32{3, 4}},
			},
			"usage": map[string]any{
				"prompt_tokens": 42,
				"total_tokens":  42,
			},
		})
	}))
	defer srv.Close()

	enabled := true
	client := NewEmbeddingClient(config.SemanticDedupConfig{
		Enabled:             &enabled,
		EmbeddingBaseURL:    srv.URL,
		EmbeddingAPIKey:     "test-key",
		EmbeddingModel:      "qwen3-embedding-8b",
		EmbeddingDimensions: 2,
	})
	var usageRec model.LLMUsageRecord
	client.SetUsageHook(func(rec model.LLMUsageRecord) { usageRec = rec })

	vecs, tokens, err := client.EmbedBatch(context.Background(), []string{"first", "second"})
	if err != nil {
		t.Fatalf("EmbedBatch failed: %v", err)
	}
	if gotUA != "Go-http-client/1.1" || gotDims != 2 {
		t.Fatalf("unexpected headers/payload: ua=%q dims=%v", gotUA, gotDims)
	}
	if tokens != 42 || len(vecs) != 2 {
		t.Fatalf("unexpected batch output: tokens=%d len=%d", tokens, len(vecs))
	}
	if math.Abs(float64(vecs[0][0])-0.6) > 1e-5 || math.Abs(float64(vecs[1][1])-1.0) > 1e-5 {
		t.Fatalf("expected reordered normalized vectors, got %v", vecs)
	}
	if usageRec.Scene != "embedding" || usageRec.Model != "qwen3-embedding-8b" || usageRec.TotalTokens != 42 {
		t.Fatalf("unexpected usage hook record: %+v", usageRec)
	}
}

func TestEmbeddingBudgetGuardBlocksUpstreamCalls(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	enabled := true
	client := NewEmbeddingClient(config.SemanticDedupConfig{
		Enabled:          &enabled,
		EmbeddingBaseURL: srv.URL,
		EmbeddingAPIKey:  "test-key",
		EmbeddingModel:   "qwen3-embedding-8b",
	})
	client.SetBudgetGuard(func(_ context.Context, scene string) error {
		if scene != "embedding" {
			t.Fatalf("unexpected scene %q", scene)
		}
		return ErrBudgetExceeded
	})

	if _, _, err := client.EmbedText(context.Background(), "hello"); !errors.Is(err, ErrBudgetExceeded) {
		t.Fatalf("expected ErrBudgetExceeded, got %v", err)
	}
	if hits.Load() != 0 {
		t.Fatalf("expected zero upstream HTTP calls when budget guard trips, got %d", hits.Load())
	}
}

func TestEmbeddingRetryOnTransientErrorOnly(t *testing.T) {
	var hits atomic.Int32
	var status atomic.Int32
	status.Store(http.StatusServiceUnavailable)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hits.Add(1)
		if n == 1 || status.Load() == http.StatusBadRequest {
			w.WriteHeader(int(status.Load()))
			_, _ = w.Write([]byte("upstream error"))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data":  []map[string]any{{"index": 0, "embedding": []float32{3, 4}}},
			"usage": map[string]any{"total_tokens": 5},
		})
	}))
	defer srv.Close()

	enabled := true
	client := NewEmbeddingClient(config.SemanticDedupConfig{
		Enabled:          &enabled,
		EmbeddingBaseURL: srv.URL,
		EmbeddingAPIKey:  "test-key",
		EmbeddingModel:   "qwen3-embedding-8b",
	})

	vec, _, err := client.EmbedText(context.Background(), "retry me")
	if err != nil || len(vec) != 2 {
		t.Fatalf("expected retry on 503 to succeed, got vec=%v err=%v", vec, err)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected 2 attempts on transient 503, got %d", hits.Load())
	}

	hits.Store(0)
	status.Store(http.StatusBadRequest)
	if _, _, err := client.EmbedText(context.Background(), "bad req"); err == nil {
		t.Fatalf("expected error on HTTP 400")
	}
	if hits.Load() != 1 {
		t.Fatalf("expected no retry on HTTP 400, got %d attempts", hits.Load())
	}
}
