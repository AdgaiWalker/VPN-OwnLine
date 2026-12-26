// Cycle boundary arithmetic adapted from komari-monitor/komari
// (internal/trafficledger/cycle.go and utils/renewal/renewal.go), MIT License.
package core

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

const (
	CycleModeMonthly   = "monthly"
	CycleModeFixedDays = "fixed_days"
	CycleModeManual    = "manual"
	DefaultResetTime   = "00:00:00"

	// CrossCycleGapLimit bounds the offline gap across a cycle rollover beyond
	// which the returning agent sample re-baselines instead of attributing
	// stale previous-cycle traffic to the new cycle.
	CrossCycleGapLimit = 5 * time.Minute

	maxIntervalDays = 3660
	minAnchorYear   = 1970
	maxAnchorYear   = 2100
)

var locationCache sync.Map // map[string]*time.Location

// CycleConfig describes how a host's billing/traffic cycle is bounded.
type CycleConfig struct {
	Mode         string     `json:"mode"`                    // monthly | fixed_days | manual
	ResetDay     int        `json:"reset_day"`               // 1..31 (monthly)
	ResetTime    string     `json:"reset_time,omitempty"`    // HH:mm:ss, defaults to 00:00:00
	IntervalDays int        `json:"interval_days,omitempty"` // >= 1 (fixed_days)
	AnchorAt     *time.Time `json:"anchor_at,omitempty"`     // required for fixed_days
	Timezone     string     `json:"timezone,omitempty"`      // IANA zone name; empty = time.Local
}

// ClosedCycleSnapshot records an immutable cycle summary upon rollover or reset.
type ClosedCycleSnapshot struct {
	Host            string    `json:"host"`
	CycleStartAt    time.Time `json:"cycle_start_at"`
	CycleEndAt      time.Time `json:"cycle_end_at"`
	AccumulatedRx   int64     `json:"accumulated_rx"`
	AccumulatedTx   int64     `json:"accumulated_tx"`
	OffsetRx        int64     `json:"offset_rx"`
	OffsetTx        int64     `json:"offset_tx"`
	EffectiveRx     int64     `json:"effective_rx"`
	EffectiveTx     int64     `json:"effective_tx"`
	BilledBytes     int64     `json:"billed_bytes"`
	CycleCost       float64   `json:"cycle_cost,omitempty"`
	Currency        string    `json:"currency,omitempty"`
	CloseReason     string    `json:"close_reason"`
}

func DefaultCycleConfig() CycleConfig {
	return CycleConfig{
		Mode:         CycleModeMonthly,
		ResetDay:     1,
		ResetTime:    DefaultResetTime,
		IntervalDays: 30,
	}
}

func NormalizeResetTime(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return DefaultResetTime
	}
	return value
}

// ParseResetTime parses a strict HH:mm:ss string (00:00:00 - 23:59:59).
func ParseResetTime(value string) (hour, minute, sec int, canonical string, err error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, 0, 0, DefaultResetTime, nil
	}
	if len(value) != 8 || value[2] != ':' || value[5] != ':' {
		return 0, 0, 0, "", fmt.Errorf("reset_time must be in HH:mm:ss format")
	}
	for i := 0; i < len(value); i++ {
		if i == 2 || i == 5 {
			continue
		}
		if value[i] < '0' || value[i] > '9' {
			return 0, 0, 0, "", fmt.Errorf("reset_time must be in HH:mm:ss format")
		}
	}
	hour = int(value[0]-'0')*10 + int(value[1]-'0')
	minute = int(value[3]-'0')*10 + int(value[4]-'0')
	sec = int(value[6]-'0')*10 + int(value[7]-'0')
	if hour > 23 || minute > 59 || sec > 59 {
		return 0, 0, 0, "", fmt.Errorf("reset_time must be between 00:00:00 and 23:59:59")
	}
	return hour, minute, sec, value, nil
}

func loadLocationCached(zone string) (*time.Location, error) {
	zone = strings.TrimSpace(zone)
	if zone == "" {
		return time.Local, nil
	}
	if cached, ok := locationCache.Load(zone); ok {
		return cached.(*time.Location), nil
	}
	loc, err := time.LoadLocation(zone)
	if err != nil {
		return nil, err
	}
	locationCache.Store(zone, loc)
	return loc, nil
}

// ResolveLocation resolves a host timezone, falling back to defaultTimezone and time.Local.
func ResolveLocation(hostTimezone, defaultTimezone string) (*time.Location, error) {
	zone := strings.TrimSpace(hostTimezone)
	if zone == "" {
		zone = strings.TrimSpace(defaultTimezone)
	}
	loc, err := loadLocationCached(zone)
	if err != nil {
		return nil, fmt.Errorf("invalid traffic timezone %q: %w", zone, err)
	}
	return loc, nil
}

func ValidateCycleConfig(cfg CycleConfig) error {
	mode := strings.TrimSpace(cfg.Mode)
	if mode == "" {
		mode = CycleModeMonthly
	}
	if cfg.ResetDay == 0 {
		cfg.ResetDay = 1
	}
	if cfg.ResetDay < 1 || cfg.ResetDay > 31 {
		return fmt.Errorf("reset_day must be between 1 and 31")
	}
	if _, _, _, _, err := ParseResetTime(cfg.ResetTime); err != nil {
		return err
	}
	switch mode {
	case CycleModeMonthly, CycleModeManual:
	case CycleModeFixedDays:
		if cfg.IntervalDays < 1 || cfg.IntervalDays > maxIntervalDays {
			return fmt.Errorf("interval_days must be between 1 and %d", maxIntervalDays)
		}
		if cfg.AnchorAt == nil || cfg.AnchorAt.IsZero() {
			return fmt.Errorf("anchor_at is required for fixed_days mode")
		}
		if y := cfg.AnchorAt.Year(); y < minAnchorYear || y > maxAnchorYear {
			return fmt.Errorf("anchor_at year must be between %d and %d", minAnchorYear, maxAnchorYear)
		}
	default:
		return fmt.Errorf("unsupported cycle mode %q", mode)
	}
	if strings.TrimSpace(cfg.Timezone) != "" {
		if _, err := loadLocationCached(cfg.Timezone); err != nil {
			return fmt.Errorf("invalid traffic timezone %q: %w", cfg.Timezone, err)
		}
	}
	return nil
}

// CycleBounds returns the half-open cycle window [start, end) in UTC containing at.
// Manual mode returns nil bounds.
func CycleBounds(cfg CycleConfig, at time.Time) (start, end *time.Time, err error) {
	return CycleBoundsWithDefault(cfg, "", at)
}

func CycleBoundsWithDefault(cfg CycleConfig, defaultTimezone string, at time.Time) (start, end *time.Time, err error) {
	if strings.TrimSpace(cfg.Mode) == "" {
		cfg.Mode = CycleModeMonthly
	}
	if cfg.ResetDay == 0 {
		cfg.ResetDay = 1
	}
	if err := ValidateCycleConfig(cfg); err != nil {
		return nil, nil, err
	}
	if at.IsZero() {
		return nil, nil, fmt.Errorf("cycle time is required")
	}
	if cfg.Mode == CycleModeManual {
		return nil, nil, nil
	}
	loc, err := ResolveLocation(cfg.Timezone, defaultTimezone)
	if err != nil {
		return nil, nil, err
	}
	localAt := at.In(loc)

	var cycleStart, cycleEnd time.Time
	switch cfg.Mode {
	case CycleModeMonthly:
		hour, minute, sec, _, err := ParseResetTime(cfg.ResetTime)
		if err != nil {
			return nil, nil, err
		}
		cycleStart = MonthlyBoundary(localAt.Year(), localAt.Month(), cfg.ResetDay, hour, minute, sec, loc)
		if localAt.Before(cycleStart) {
			cycleStart = MonthlyBoundary(localAt.Year(), localAt.Month()-1, cfg.ResetDay, hour, minute, sec, loc)
		}
		cycleEnd = MonthlyBoundary(cycleStart.Year(), cycleStart.Month()+1, cfg.ResetDay, hour, minute, sec, loc)
	case CycleModeFixedDays:
		anchor := cfg.AnchorAt.In(loc)
		days := CalendarDayDifference(anchor, localAt)
		period := FloorDiv(days, cfg.IntervalDays)
		cycleStart = anchor.AddDate(0, 0, period*cfg.IntervalDays)
		if cycleStart.After(localAt) {
			cycleStart = cycleStart.AddDate(0, 0, -cfg.IntervalDays)
		}
		cycleEnd = cycleStart.AddDate(0, 0, cfg.IntervalDays)
	}
	startUTC, endUTC := cycleStart.UTC(), cycleEnd.UTC()
	return &startUTC, &endUTC, nil
}

// MonthlyBoundary clamps day to the target month's last day so day 31 maps to
// Feb 28/29 or Apr 30 instead of overflowing into the next month.
func MonthlyBoundary(year int, month time.Month, day, hour, minute, sec int, loc *time.Location) time.Time {
	first := time.Date(year, month, 1, 0, 0, 0, 0, loc)
	lastDay := first.AddDate(0, 1, -1).Day()
	return time.Date(first.Year(), first.Month(), min(day, lastDay), hour, minute, sec, 0, loc)
}

// AddMonthsClamped adds n months while keeping the day clamped inside the target month.
func AddMonthsClamped(t time.Time, n int) time.Time {
	first := time.Date(t.Year(), t.Month(), 1, t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), t.Location()).AddDate(0, n, 0)
	lastDay := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(t.Day(), lastDay)-1)
}

func CalendarDayDifference(anchor, at time.Time) int {
	anchorDay := time.Date(anchor.Year(), anchor.Month(), anchor.Day(), 0, 0, 0, 0, time.UTC)
	atDay := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.UTC)
	return int(atDay.Sub(anchorDay) / (24 * time.Hour))
}

func FloorDiv(value, divisor int) int {
	q, r := value/divisor, value%divisor
	if r < 0 {
		q--
	}
	return q
}
