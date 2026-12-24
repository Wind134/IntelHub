package scorer

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"intel-hub/internal/config"
	"intel-hub/internal/model"
)

// EmbeddingClient calls any OpenAI-compatible /embeddings endpoint (OpenCode Go, OpenAI, Ollama, etc.)
// independently from the chat model slots so runtime chat model hot-swaps never break semantic dedup.
type EmbeddingClient struct {
	mu          sync.RWMutex
	baseURL     string
	apiKey      string
	model       string
	dims        int
	provider    string
	httpClient  *http.Client
	usageHook   func(model.LLMUsageRecord)
	budgetGuard BudgetGuard
}

func NewEmbeddingClient(cfg config.SemanticDedupConfig) *EmbeddingClient {
	base := strings.TrimRight(strings.TrimSpace(cfg.EmbeddingBaseURL), "/")
	key := strings.TrimSpace(cfg.EmbeddingAPIKey)
	mdl := strings.TrimSpace(cfg.EmbeddingModel)
	prov := "embedding-custom"
	if strings.Contains(strings.ToLower(base), "opencode.ai") {
		prov = "opencode-go"
	} else if strings.Contains(strings.ToLower(base), "127.0.0.1") || strings.Contains(strings.ToLower(base), "localhost") {
		prov = "local-ollama"
	}
	return &EmbeddingClient{
		baseURL:    base,
		apiKey:     key,
		model:      mdl,
		dims:       cfg.EmbeddingDimensions,
		provider:   prov,
		httpClient: &http.Client{Timeout: 12 * time.Second},
	}
}

func (c *EmbeddingClient) SetUsageHook(fn func(model.LLMUsageRecord)) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.usageHook = fn
	c.mu.Unlock()
}

// SetBudgetGuard registers a pre-flight budget circuit breaker invoked before non-local embedding calls.
func (c *EmbeddingClient) SetBudgetGuard(fn BudgetGuard) {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.budgetGuard = fn
	c.mu.Unlock()
}

// Enabled reports whether the embedding client has enough configuration to issue requests.
// Local endpoints (127.0.0.1/localhost) are allowed without an API key.
func (c *EmbeddingClient) Enabled() bool {
	if c == nil || c.baseURL == "" || c.model == "" {
		return false
	}
	if c.apiKey != "" {
		return true
	}
	low := strings.ToLower(c.baseURL)
	return strings.Contains(low, "127.0.0.1") || strings.Contains(low, "localhost")
}

func (c *EmbeddingClient) Model() string {
	if c == nil {
		return ""
	}
	return c.model
}

func (c *EmbeddingClient) Dims() int {
	if c == nil {
		return 0
	}
	return c.dims
}

// EmbedText computes an L2-normalized dense embedding for a single text string.
func (c *EmbeddingClient) EmbedText(ctx context.Context, text string) ([]float32, int, error) {
	vecs, tokens, err := c.EmbedBatch(ctx, []string{text})
	if err != nil {
		return nil, tokens, err
	}
	if len(vecs) == 0 || len(vecs[0]) == 0 {
		return nil, tokens, fmt.Errorf("empty embedding response")
	}
	return vecs[0], tokens, nil
}

// EmbedBatch computes L2-normalized dense embeddings for one or more texts in a single HTTP request.
func (c *EmbeddingClient) EmbedBatch(ctx context.Context, texts []string) ([][]float32, int, error) {
	if !c.Enabled() {
		return nil, 0, fmt.Errorf("embedding client not enabled")
	}
	if len(texts) == 0 {
		return nil, 0, nil
	}
	if !(c.provider == "local-ollama" && c.apiKey == "") {
		c.mu.RLock()
		guard := c.budgetGuard
		c.mu.RUnlock()
		if guard != nil {
			if err := guard(ctx, "embedding"); err != nil {
				return nil, 0, err
			}
		}
	}

	payload := map[string]any{
		"model": c.model,
		"input": texts,
	}
	if len(texts) == 1 {
		payload["input"] = texts[0]
	}
	if c.dims > 0 {
		payload["dimensions"] = c.dims
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, err
	}

	endpoint := c.baseURL + "/embeddings"
	var raw []byte
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		if attempt > 0 {
			timer := time.NewTimer(400 * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, 0, ctx.Err()
			case <-timer.C:
			}
		}
		bodyBytes, status, err := c.doEmbeddingRequest(ctx, endpoint, body)
		if err == nil && status < 300 {
			raw = bodyBytes
			lastErr = nil
			break
		}
		if err != nil {
			lastErr = err
			if ctx.Err() != nil {
				return nil, 0, ctx.Err()
			}
			continue
		}
		lastErr = fmt.Errorf("embedding http %d: %s", status, strings.TrimSpace(string(bodyBytes)))
		// Only retry transient server/rate-limit statuses.
		if status != http.StatusTooManyRequests && status < 500 {
			return nil, 0, lastErr
		}
	}
	if lastErr != nil {
		return nil, 0, lastErr
	}

	var parsed struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
		Usage struct {
			PromptTokens int `json:"prompt_tokens"`
			TotalTokens  int `json:"total_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, 0, fmt.Errorf("decode embedding response: %w", err)
	}
	if len(parsed.Data) != len(texts) {
		return nil, 0, fmt.Errorf("embedding count mismatch: want %d got %d", len(texts), len(parsed.Data))
	}

	out := make([][]float32, len(texts))
	for i, d := range parsed.Data {
		idx := d.Index
		if idx < 0 || idx >= len(texts) {
			idx = i
		}
		if len(d.Embedding) == 0 {
			return nil, 0, fmt.Errorf("empty vector at index %d", idx)
		}
		out[idx] = NormalizeL2(d.Embedding)
	}

	tokens := parsed.Usage.TotalTokens
	if tokens <= 0 {
		tokens = parsed.Usage.PromptTokens
	}
	estimated := false
	if tokens <= 0 {
		for _, t := range texts {
			tokens += maxInt(1, len([]rune(t))/2)
		}
		estimated = true
	}
	c.mu.RLock()
	usageHook := c.usageHook
	c.mu.RUnlock()
	if usageHook != nil {
		usageHook(model.LLMUsageRecord{
			Provider:         c.provider,
			Model:            c.model,
			Scene:            "embedding",
			PromptTokens:     int64(tokens),
			CompletionTokens: 0,
			TotalTokens:      int64(tokens),
			Estimated:        estimated,
		})
	}
	return out, tokens, nil
}

func (c *EmbeddingClient) doEmbeddingRequest(ctx context.Context, endpoint string, body []byte) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Go-http-client/1.1")
	if c.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.apiKey)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	return raw, resp.StatusCode, nil
}

// NormalizeL2 returns a unit-length copy of vec so cosine similarity reduces to a dot product.
func NormalizeL2(vec []float32) []float32 {
	if len(vec) == 0 {
		return nil
	}
	var sum float64
	for _, v := range vec {
		sum += float64(v) * float64(v)
	}
	out := make([]float32, len(vec))
	if sum == 0 {
		return out
	}
	inv := float32(1.0 / math.Sqrt(sum))
	for i, v := range vec {
		out[i] = v * inv
	}
	return out
}

// DotNormalized computes cosine similarity between two L2-normalized vectors.
func DotNormalized(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var sum float64
	for i := range a {
		sum += float64(a[i]) * float64(b[i])
	}
	return sum
}

// EncodeFloat32LE packs float32 slice into compact little-endian bytes for SQLite BLOB storage.
func EncodeFloat32LE(vec []float32) []byte {
	if len(vec) == 0 {
		return nil
	}
	buf := make([]byte, len(vec)*4)
	for i, v := range vec {
		binary.LittleEndian.PutUint32(buf[i*4:], math.Float32bits(v))
	}
	return buf
}

// DecodeFloat32LE unpacks little-endian SQLite BLOB bytes back into a float32 slice.
func DecodeFloat32LE(b []byte) []float32 {
	if len(b) == 0 || len(b)%4 != 0 {
		return nil
	}
	n := len(b) / 4
	out := make([]float32, n)
	for i := 0; i < n; i++ {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return out
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
