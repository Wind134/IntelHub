package market

import (
	"sync"
	"time"
	_ "time/tzdata"
)

var (
	locShanghai = mustLoadLoc("Asia/Shanghai", 8*3600)
	locHongKong = mustLoadLoc("Asia/Hong_Kong", 8*3600)
	locNewYork  = mustLoadLoc("America/New_York", -5*3600)
)

func mustLoadLoc(name string, fallbackOffset int) *time.Location {
	if loc, err := time.LoadLocation(name); err == nil {
		return loc
	}
	return time.FixedZone(name, fallbackOffset)
}

// Calendar encodes trading sessions, timezones (with US DST), and exchange holidays.
type Calendar struct {
	mu       sync.RWMutex
	holidays map[Market]map[string]bool
}

func NewCalendar() *Calendar {
	return &Calendar{
		holidays: map[Market]map[string]bool{
			MarketCN: {},
			MarketHK: {},
			MarketUS: {},
		},
	}
}

// SetHoliday marks or clears YYYY-MM-DD as an exchange holiday for market m.
func (c *Calendar) SetHoliday(m Market, dayKey string, closed bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.holidays[m] == nil {
		c.holidays[m] = make(map[string]bool)
	}
	if closed {
		c.holidays[m][dayKey] = true
	} else {
		delete(c.holidays[m], dayKey)
	}
}

// Location returns the exchange local timezone for market m.
func Location(m Market) *time.Location {
	switch m {
	case MarketCN:
		return locShanghai
	case MarketHK:
		return locHongKong
	case MarketUS:
		return locNewYork
	default:
		return time.UTC
	}
}

// TradingDayKey converts a UTC timestamp into the market's local YYYY-MM-DD date string.
func (c *Calendar) TradingDayKey(m Market, utc time.Time) string {
	return utc.In(Location(m)).Format("2006-01-02")
}

// IsTradingDay reports whether the local calendar date is an open weekday (not weekend/holiday).
func (c *Calendar) IsTradingDay(m Market, utc time.Time) bool {
	if m == MarketCrypto {
		return true
	}
	local := utc.In(Location(m))
	wd := local.Weekday()
	if wd == time.Saturday || wd == time.Sunday {
		return false
	}
	day := local.Format("2006-01-02")
	c.mu.RLock()
	closed := c.holidays[m] != nil && c.holidays[m][day]
	c.mu.RUnlock()
	return !closed
}

// IsTradingSession reports whether the given UTC instant falls inside regular continuous trading hours.
func (c *Calendar) IsTradingSession(m Market, utc time.Time) bool {
	if m == MarketCrypto {
		return true
	}
	if !c.IsTradingDay(m, utc) {
		return false
	}
	local := utc.In(Location(m))
	hhmm := local.Hour()*100 + local.Minute()
	switch m {
	case MarketCN:
		return (hhmm >= 930 && hhmm <= 1130) || (hhmm >= 1300 && hhmm <= 1500)
	case MarketHK:
		return (hhmm >= 930 && hhmm <= 1200) || (hhmm >= 1300 && hhmm <= 1600)
	case MarketUS:
		// Regular NYSE/NASDAQ session 09:30-16:00 ET (automatic EST/EDT handling via America/New_York).
		return hhmm >= 930 && hhmm <= 1600
	default:
		return false
	}
}
