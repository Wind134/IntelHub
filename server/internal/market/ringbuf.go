package market

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

const DefaultRingCapacity = 2400 // ~5 trading days of 1m bars per symbol in memory

// BarStore keeps a bounded, idempotent in-memory ring of unadjusted 1m bars per symbol.
// Per architecture v1.2, market-wide 1m bars live here in RAM and are never flooded into main SQLite.
type BarStore struct {
	mu           sync.RWMutex
	maxPerSymbol int
	cal          *Calendar
	bars         map[string][]Bar
}

func NewBarStore(maxPerSymbol int, cal *Calendar) *BarStore {
	if maxPerSymbol <= 0 {
		maxPerSymbol = DefaultRingCapacity
	}
	if cal == nil {
		cal = NewCalendar()
	}
	return &BarStore{
		maxPerSymbol: maxPerSymbol,
		cal:          cal,
		bars:         make(map[string][]Bar),
	}
}

// IngestBar validates and idempotently inserts or updates a 1m bar ordered by CloseTimeMS.
func (s *BarStore) IngestBar(b Bar) error {
	canon, _, _, err := NormalizeSymbol(b.Symbol)
	if err != nil {
		return err
	}
	b.Symbol = canon
	if strings.TrimSpace(b.Timeframe) == "" {
		b.Timeframe = "1m"
	}
	if err := b.Valid(); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	series := s.bars[canon]
	idx := sort.Search(len(series), func(i int) bool {
		return series[i].CloseTimeMS >= b.CloseTimeMS
	})
	if idx < len(series) && series[idx].CloseTimeMS == b.CloseTimeMS {
		series[idx] = b
	} else {
		series = append(series, Bar{})
		copy(series[idx+1:], series[idx:])
		series[idx] = b
		if len(series) > s.maxPerSymbol {
			drop := len(series) - s.maxPerSymbol
			series = append([]Bar(nil), series[drop:]...)
		}
	}
	s.bars[canon] = series
	return nil
}

// LatestBar returns the newest closed 1m bar for symbol.
func (s *BarStore) LatestBar(symbol string) (Bar, bool) {
	canon, _, _, err := NormalizeSymbol(symbol)
	if err != nil {
		canon = strings.ToUpper(strings.TrimSpace(symbol))
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	series := s.bars[canon]
	if len(series) == 0 {
		return Bar{}, false
	}
	return series[len(series)-1], true
}

// ListBars returns up to limit most recent 1m bars in ascending chronological order.
func (s *BarStore) ListBars(symbol string, limit int) []Bar {
	canon, _, _, err := NormalizeSymbol(symbol)
	if err != nil {
		canon = strings.ToUpper(strings.TrimSpace(symbol))
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	series := s.bars[canon]
	if len(series) == 0 {
		return nil
	}
	start := 0
	if limit > 0 && len(series) > limit {
		start = len(series) - limit
	}
	out := make([]Bar, len(series)-start)
	copy(out, series[start:])
	return out
}

// SymbolCount returns the number of active symbols buffered in RAM.
func (s *BarStore) SymbolCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.bars)
}

// Synthesize aggregates in-memory 1m bars into 5m, 30m, or 1d candles for lightweight Go-side resonance checks.
func (s *BarStore) Synthesize(symbol, timeframe string) ([]Bar, error) {
	canon, mkt, _, err := NormalizeSymbol(symbol)
	if err != nil {
		return nil, err
	}
	tf := strings.ToLower(strings.TrimSpace(timeframe))
	if tf == "1m" {
		return s.ListBars(canon, 0), nil
	}

	var stepMS int64
	switch tf {
	case "5m":
		stepMS = 5 * 60 * 1000
	case "30m":
		stepMS = 30 * 60 * 1000
	case "1d":
		stepMS = -1
	default:
		return nil, fmt.Errorf("unsupported timeframe %q (want 1m|5m|30m|1d)", timeframe)
	}

	raw := s.ListBars(canon, 0)
	if len(raw) == 0 {
		return nil, nil
	}

	out := make([]Bar, 0, len(raw)/4+1)
	curKey := ""
	var curBucketClose int64
	hasCur := false
	var cur Bar

	for _, b := range raw {
		var key string
		var closeTS int64
		if stepMS > 0 {
			closeTS = ((b.CloseTimeMS-1)/stepMS + 1) * stepMS
		} else {
			key = s.cal.TradingDayKey(mkt, time.UnixMilli(b.CloseTimeMS).UTC())
			closeTS = b.CloseTimeMS
		}

		sameBucket := hasCur && ((stepMS > 0 && closeTS == curBucketClose) || (stepMS < 0 && key == curKey))
		if !sameBucket {
			if hasCur {
				out = append(out, cur)
			}
			curKey = key
			curBucketClose = closeTS
			hasCur = true
			cur = Bar{
				Symbol:      canon,
				Timeframe:   tf,
				CloseTimeMS: closeTS,
				Open:        b.Open,
				High:        b.High,
				Low:         b.Low,
				Close:       b.Close,
				Volume:      b.Volume,
				Turnover:    b.Turnover,
				Adjusted:    b.Adjusted,
				Source:      b.Source,
			}
			continue
		}

		if b.High > cur.High {
			cur.High = b.High
		}
		if b.Low < cur.Low {
			cur.Low = b.Low
		}
		cur.Close = b.Close
		cur.Volume += b.Volume
		cur.Turnover += b.Turnover
		if stepMS < 0 && b.CloseTimeMS > cur.CloseTimeMS {
			cur.CloseTimeMS = b.CloseTimeMS
		}
	}
	if hasCur {
		out = append(out, cur)
	}
	return out, nil
}
