package pipeline

import (
	"context"
	"sort"
	"sync"
	"time"

	"intel-hub/internal/scorer"
	"intel-hub/internal/store"
)

type vectorEntry struct {
	EventID   int64
	CreatedAt int64
	Vec       []float32
}

// VectorHit represents an in-memory cosine similarity match from VectorCache.
type VectorHit struct {
	EventID   int64
	CreatedAt int64
	Sim       float64
}

// VectorCache holds recent L2-normalized event embeddings strictly scoped to a single (model, dims) space.
type VectorCache struct {
	mu         sync.RWMutex
	model      string
	dims       int
	maxEntries int
	entries    []vectorEntry
}

func NewVectorCache(modelName string, dims, maxEntries int) *VectorCache {
	if maxEntries <= 0 {
		maxEntries = 1000
	}
	return &VectorCache{
		model:      modelName,
		dims:       dims,
		maxEntries: maxEntries,
	}
}

// Warmup loads recent matching embeddings from SQLite once at startup.
func (vc *VectorCache) Warmup(ctx context.Context, st *store.Store, window time.Duration) int {
	if vc == nil || st == nil || vc.model == "" || vc.dims <= 0 {
		return 0
	}
	rows, err := st.ListRecentEmbeddings(ctx, window, vc.maxEntries, vc.model, vc.dims)
	if err != nil || len(rows) == 0 {
		return 0
	}
	loaded := make([]vectorEntry, 0, len(rows))
	for _, r := range rows {
		vec := scorer.DecodeFloat32LE(r.Vector)
		if len(vec) != vc.dims {
			continue
		}
		loaded = append(loaded, vectorEntry{
			EventID:   r.EventID,
			CreatedAt: r.CreatedAt,
			Vec:       vec,
		})
	}
	vc.mu.Lock()
	vc.entries = loaded
	vc.mu.Unlock()
	return len(loaded)
}

// Add inserts or updates an L2-normalized vector and evicts entries beyond maxEntries.
func (vc *VectorCache) Add(eventID, createdAt int64, normVec []float32) {
	if vc == nil || eventID <= 0 || len(normVec) == 0 {
		return
	}
	if vc.dims > 0 && len(normVec) != vc.dims {
		return
	}
	if createdAt <= 0 {
		createdAt = time.Now().Unix()
	}
	cp := make([]float32, len(normVec))
	copy(cp, normVec)

	vc.mu.Lock()
	defer vc.mu.Unlock()
	for i := range vc.entries {
		if vc.entries[i].EventID == eventID {
			vc.entries[i].CreatedAt = createdAt
			vc.entries[i].Vec = cp
			return
		}
	}
	vc.entries = append([]vectorEntry{{EventID: eventID, CreatedAt: createdAt, Vec: cp}}, vc.entries...)
	if len(vc.entries) > vc.maxEntries {
		vc.entries = vc.entries[:vc.maxEntries]
	}
}

// SearchTopK scans the in-memory cache for entries with CreatedAt >= cutoffTS and returns top-K by cosine similarity.
func (vc *VectorCache) SearchTopK(queryVec []float32, cutoffTS int64, k int) []VectorHit {
	if vc == nil || len(queryVec) == 0 || k <= 0 {
		return nil
	}
	vc.mu.RLock()
	hits := make([]VectorHit, 0, minInt(len(vc.entries), k*2))
	for _, e := range vc.entries {
		if e.CreatedAt < cutoffTS || len(e.Vec) != len(queryVec) {
			continue
		}
		sim := scorer.DotNormalized(queryVec, e.Vec)
		hits = append(hits, VectorHit{
			EventID:   e.EventID,
			CreatedAt: e.CreatedAt,
			Sim:       sim,
		})
	}
	vc.mu.RUnlock()

	sort.Slice(hits, func(i, j int) bool {
		return hits[i].Sim > hits[j].Sim
	})
	if len(hits) > k {
		hits = hits[:k]
	}
	return hits
}

// SearchSince returns all cached entries inserted at or after sinceTS with cosine similarity >= minSim.
// Used inside ingestMu right before InsertEvent to prevent concurrent double-insert races.
func (vc *VectorCache) SearchSince(queryVec []float32, sinceTS int64, minSim float64) []VectorHit {
	if vc == nil || len(queryVec) == 0 {
		return nil
	}
	vc.mu.RLock()
	var hits []VectorHit
	for _, e := range vc.entries {
		if e.CreatedAt < sinceTS || len(e.Vec) != len(queryVec) {
			continue
		}
		if sim := scorer.DotNormalized(queryVec, e.Vec); sim >= minSim {
			hits = append(hits, VectorHit{
				EventID:   e.EventID,
				CreatedAt: e.CreatedAt,
				Sim:       sim,
			})
		}
	}
	vc.mu.RUnlock()
	sort.Slice(hits, func(i, j int) bool {
		return hits[i].Sim > hits[j].Sim
	})
	return hits
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
