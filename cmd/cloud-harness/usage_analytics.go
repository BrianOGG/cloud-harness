package main

import (
	"context"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/BrianOGG/cloud-harness/internal/config"
	"github.com/BrianOGG/cloud-harness/internal/storage/sqlite"
)

const (
	defaultUsageDays = 365
	minUsageDays     = 7
	maxUsageDays     = 365
)

type usageAnalyticsResponse struct {
	Days            int                   `json:"days"`
	StartDate       string                `json:"start_date"`
	EndDate         string                `json:"end_date"`
	TZOffsetMinutes int                   `json:"tz_offset_minutes"`
	SelectedModel   string                `json:"selected_model,omitempty"`
	AvailableModels []string              `json:"available_models"`
	Summary         usageAnalyticsSummary `json:"summary"`
	Daily           []usageDailyPoint     `json:"daily"`
	Hourly          []usageHour           `json:"hourly,omitempty"`
	ByModel         []usageModelBreakdown `json:"by_model"`
}

type usageAnalyticsSummary struct {
	TotalTokens         int64    `json:"total_tokens"`
	InputTokens         int64    `json:"input_tokens"`
	OutputTokens        int64    `json:"output_tokens"`
	CachedTokens        int64    `json:"cached_tokens"`
	CacheCreationTokens int64    `json:"cache_creation_tokens"`
	ReasoningTokens     int64    `json:"reasoning_tokens"`
	CacheReportedInput  int64    `json:"cache_reported_input_tokens"`
	CacheHitRate        *float64 `json:"cache_hit_rate"`
	ModelCalls          int      `json:"model_calls"`
	ActiveDays          int      `json:"active_days"`
	CurrentStreak       int      `json:"current_streak"`
	LongestStreak       int      `json:"longest_streak"`
	PeakDay             string   `json:"peak_day,omitempty"`
	PeakDayTokens       int64    `json:"peak_day_tokens"`
	AvgOutputTokPerSec  *float64 `json:"avg_output_tok_per_sec"`
	TotalLatencyMS      int64    `json:"total_latency_ms"`
	EstimatedCostUSD    *float64 `json:"estimated_cost_usd"`
}

type usageHour struct {
	Hour         int   `json:"hour"`
	TotalTokens  int64 `json:"total_tokens"`
	OutputTokens int64 `json:"output_tokens"`
	ModelCalls   int   `json:"model_calls"`
}

type usageDailyPoint struct {
	Date               string   `json:"date"`
	TotalTokens        int64    `json:"total_tokens"`
	InputTokens        int64    `json:"input_tokens"`
	OutputTokens       int64    `json:"output_tokens"`
	CachedTokens       int64    `json:"cached_tokens"`
	ReasoningTokens    int64    `json:"reasoning_tokens"`
	CacheReportedInput int64    `json:"cache_reported_input_tokens"`
	ModelCalls         int      `json:"model_calls"`
	LatencyMS          int64    `json:"latency_ms"`
	EstimatedCostUSD   *float64 `json:"estimated_cost_usd"`
	TopModel           string   `json:"top_model,omitempty"`
}

type usageModelBreakdown struct {
	Model              string   `json:"model"`
	Provider           string   `json:"provider,omitempty"`
	ProviderName       string   `json:"provider_name,omitempty"`
	TotalTokens        int64    `json:"total_tokens"`
	InputTokens        int64    `json:"input_tokens"`
	OutputTokens       int64    `json:"output_tokens"`
	CachedTokens       int64    `json:"cached_tokens"`
	ReasoningTokens    int64    `json:"reasoning_tokens"`
	CacheReportedInput int64    `json:"cache_reported_input_tokens"`
	CacheHitRate       *float64 `json:"cache_hit_rate"`
	ModelCalls         int      `json:"model_calls"`
	LatencyMS          int64    `json:"latency_ms"`
	AvgOutputTokPerSec *float64 `json:"avg_output_tok_per_sec"`
	EstimatedCostUSD   *float64 `json:"estimated_cost_usd"`
	Share              float64  `json:"share"`
}

func (d serveDiagnostics) usage(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	days := defaultUsageDays
	if raw := strings.TrimSpace(r.URL.Query().Get("days")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < minUsageDays || parsed > maxUsageDays {
			writeHTTPJSON(w, http.StatusBadRequest, map[string]string{"error": "days 参数须在 7 到 365 之间"})
			return
		}
		days = parsed
	}
	tzOffsetMinutes := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("tz_offset")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < -720 || parsed > 840 {
			writeHTTPJSON(w, http.StatusBadRequest, map[string]string{"error": "tz_offset 参数无效"})
			return
		}
		tzOffsetMinutes = parsed
	}
	modelFilter := strings.TrimSpace(r.URL.Query().Get("model"))

	period := r.URL.Query().Get("period")
	loc := time.FixedZone("client", tzOffsetMinutes*60)
	if zone := r.URL.Query().Get("timezone"); zone != "" {
		if named, err := time.LoadLocation(zone); err == nil {
			loc = named
		}
	}
	now := time.Now().In(loc)
	start, ok := usageStart(now, period, days)
	if !ok || (period != "" && r.URL.Query().Has("days")) {
		writeHTTPJSON(w, http.StatusBadRequest, map[string]string{"error": "用量统计时间范围无效"})
		return
	}
	records, err := sqlite.ReadUsage(ctx, d.cfg.DBPath, start.UTC())
	if err != nil {
		writeHTTPJSON(w, http.StatusInternalServerError, map[string]string{"error": "读取模型用量失败：" + scrubDoctor(err.Error())})
		return
	}
	report := buildUsageAnalytics(records, start, now, modelFilter, period == "day")
	providerNames := customProviderNamesByModel()
	for i := range report.ByModel {
		report.ByModel[i].ProviderName = providerNames[report.ByModel[i].Model]
	}
	writeHTTPJSON(w, http.StatusOK, report)
}

func customProviderNamesByModel() map[string]string {
	store, err := config.NewCustomProviderStore()
	if err != nil {
		return nil
	}
	return providerNamesByModel(store)
}

func providerNamesByModel(store config.CustomProviderStore) map[string]string {
	providers, err := store.List()
	if err != nil {
		return nil
	}
	names := make(map[string]string)
	ambiguous := make(map[string]bool)
	for _, p := range providers {
		for _, model := range p.Models {
			if previous, ok := names[model]; ok && previous != p.Name {
				ambiguous[model] = true
				continue
			}
			names[model] = p.Name
		}
	}
	for model := range ambiguous {
		delete(names, model)
	}
	return names
}

type usageBucket struct {
	inputTokens        int64
	outputTokens       int64
	cachedTokens       int64
	cacheCreateTokens  int64
	reasoningTokens    int64
	cacheReportedInput int64
	modelCalls         int
	latencyMS          int64
	timedOutputTokens  int64
	cost               float64
	costKnown          bool
	provider           string
	modelTokens        map[string]int64
}

func newUsageBucket() *usageBucket {
	return &usageBucket{costKnown: true, modelTokens: make(map[string]int64)}
}

func (b *usageBucket) add(rec sqlite.UsageRecord, model string) {
	in := int64(max(rec.Usage.InputTokens, 0))
	out := int64(max(rec.Usage.OutputTokens, 0))
	cached := int64(max(rec.Usage.CachedInputTokens, 0))
	created := int64(max(rec.Usage.CacheCreationInputTokens, 0))
	reasoning := int64(max(rec.Usage.ReasoningTokens, 0))
	b.modelCalls++
	b.inputTokens += in
	b.outputTokens += out
	b.cachedTokens += cached
	b.cacheCreateTokens += created
	b.reasoningTokens += reasoning
	if rec.Usage.CacheReported || cached > 0 {
		b.cacheReportedInput += in
	}
	if rec.Usage.LatencyMS > 0 {
		b.latencyMS += rec.Usage.LatencyMS
		b.timedOutputTokens += out
	}
	if b.provider == "" && strings.TrimSpace(rec.Provider) != "" {
		b.provider = strings.TrimSpace(rec.Provider)
	}
	if b.modelTokens != nil {
		b.modelTokens[model] += in + out
	}
	if !rec.Usage.CostKnown || math.IsNaN(rec.Usage.CostUSD) || math.IsInf(rec.Usage.CostUSD, 0) {
		b.costKnown = false
	} else {
		b.cost += rec.Usage.CostUSD
	}
}

func (b *usageBucket) totalTokens() int64 {
	return b.inputTokens + b.outputTokens
}

func (b *usageBucket) costPtr() *float64 {
	if b.modelCalls == 0 || !b.costKnown {
		return nil
	}
	v := b.cost
	return &v
}

func (b *usageBucket) cacheRatePtr() *float64 {
	if b.cacheReportedInput <= 0 {
		return nil
	}
	rate := float64(b.cachedTokens) / float64(b.cacheReportedInput)
	if rate > 1 {
		rate = 1
	}
	if rate < 0 {
		rate = 0
	}
	return &rate
}

func (b *usageBucket) tokPerSecPtr() *float64 {
	if b.timedOutputTokens <= 0 || b.latencyMS <= 0 {
		return nil
	}
	v := float64(b.timedOutputTokens) / (float64(b.latencyMS) / 1000.0)
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return nil
	}
	return &v
}

func (b *usageBucket) topModel() string {
	bestModel := ""
	var bestTokens int64 = -1
	for model, tokens := range b.modelTokens {
		if tokens > bestTokens || (tokens == bestTokens && (bestModel == "" || model < bestModel)) {
			bestModel = model
			bestTokens = tokens
		}
	}
	return bestModel
}

// Calendar arithmetic uses UTC dates so a skipped local midnight cannot
// repeat a day in the streak loop or shift the end of a reporting period.
func usageDate(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

func usageDayStart(date time.Time, loc *time.Location) time.Time {
	start := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, loc)
	zoneStart, zoneEnd := start.ZoneBounds()
	if usageDate(start).Before(date) {
		// A nonexistent midnight can normalize to 23:00 on the previous date.
		return zoneEnd
	}
	if !zoneStart.IsZero() {
		// On a repeated midnight, use the earlier offset if it also maps to midnight.
		_, previous := zoneStart.Add(-time.Nanosecond).Zone()
		earlier := date.Add(-time.Duration(previous) * time.Second).In(loc)
		if earlier.Before(start) && usageDate(earlier).Equal(date) {
			return earlier
		}
	}
	return start
}

func usageStart(now time.Time, period string, days int) (time.Time, bool) {
	today := usageDate(now)
	start := today
	switch period {
	case "":
		start = today.AddDate(0, 0, 1-days)
	case "day":
	case "week":
		start = today.AddDate(0, 0, -(int(today.Weekday())+6)%7)
	case "month":
		start = today.AddDate(0, 0, 1-today.Day())
	case "all":
		// SQLite's formatTime interprets a zero time as the current moment.
		return time.Unix(0, 0), true
	default:
		return time.Time{}, false
	}
	return usageDayStart(start, now.Location()), true
}

func buildUsageAnalytics(records []sqlite.UsageRecord, startDay, now time.Time, modelFilter string, hourly bool) usageAnalyticsResponse {
	loc := now.Location()
	_, offset := now.Zone()
	endDay := usageDate(now)
	if startDay.Equal(time.Unix(0, 0)) {
		// ReadUsage orders responses by creation time.
		startDay = endDay
		if len(records) > 0 && records[0].CreatedAt.Before(now) {
			startDay = usageDate(records[0].CreatedAt.In(loc))
		}
	} else {
		startDay = usageDate(startDay.In(loc))
	}
	var hours []usageHour
	if hourly {
		hours = make([]usageHour, 24)
		for i := range hours {
			hours[i].Hour = i
		}
	}

	byModelMap := make(map[string]*usageBucket)
	dailyMap := make(map[string]*usageBucket)
	totalBucket := newUsageBucket()
	var grandTotalTokens int64

	for _, rec := range records {
		localAt := rec.CreatedAt.In(loc)
		if day := usageDate(localAt); day.Before(startDay) || day.After(endDay) {
			continue
		}
		model := persistedModel(rec)
		mb := byModelMap[model]
		if mb == nil {
			mb = newUsageBucket()
			byModelMap[model] = mb
		}
		mb.add(rec, model)
		grandTotalTokens += int64(max(rec.Usage.InputTokens, 0)) + int64(max(rec.Usage.OutputTokens, 0))

		if modelFilter != "" && model != modelFilter {
			continue
		}
		dateKey := localAt.Format("2006-01-02")
		db := dailyMap[dateKey]
		if db == nil {
			db = newUsageBucket()
			dailyMap[dateKey] = db
		}
		db.add(rec, model)
		totalBucket.add(rec, model)
		if hourly {
			hour := &hours[localAt.Hour()]
			output := int64(max(rec.Usage.OutputTokens, 0))
			hour.ModelCalls++
			hour.OutputTokens += output
			hour.TotalTokens += int64(max(rec.Usage.InputTokens, 0)) + output
		}
	}

	byModel := make([]usageModelBreakdown, 0, len(byModelMap))
	for model, mb := range byModelMap {
		share := 0.0
		if grandTotalTokens > 0 {
			share = float64(mb.totalTokens()) / float64(grandTotalTokens)
		}
		byModel = append(byModel, usageModelBreakdown{
			Model:              model,
			Provider:           mb.provider,
			TotalTokens:        mb.totalTokens(),
			InputTokens:        mb.inputTokens,
			OutputTokens:       mb.outputTokens,
			CachedTokens:       mb.cachedTokens,
			ReasoningTokens:    mb.reasoningTokens,
			CacheReportedInput: mb.cacheReportedInput,
			CacheHitRate:       mb.cacheRatePtr(),
			ModelCalls:         mb.modelCalls,
			LatencyMS:          mb.latencyMS,
			AvgOutputTokPerSec: mb.tokPerSecPtr(),
			EstimatedCostUSD:   mb.costPtr(),
			Share:              share,
		})
	}
	sort.Slice(byModel, func(i, j int) bool {
		if byModel[i].TotalTokens != byModel[j].TotalTokens {
			return byModel[i].TotalTokens > byModel[j].TotalTokens
		}
		if byModel[i].ModelCalls != byModel[j].ModelCalls {
			return byModel[i].ModelCalls > byModel[j].ModelCalls
		}
		return byModel[i].Model < byModel[j].Model
	})
	availableModels := make([]string, 0, len(byModel))
	for _, row := range byModel {
		availableModels = append(availableModels, row.Model)
	}

	daily := make([]usageDailyPoint, 0, len(dailyMap))
	peakDay := ""
	var peakTokens int64
	for dateKey, db := range dailyMap {
		total := db.totalTokens()
		if total > peakTokens || (total == peakTokens && dateKey > peakDay) {
			peakTokens = total
			peakDay = dateKey
		}
		daily = append(daily, usageDailyPoint{
			Date:               dateKey,
			TotalTokens:        total,
			InputTokens:        db.inputTokens,
			OutputTokens:       db.outputTokens,
			CachedTokens:       db.cachedTokens,
			ReasoningTokens:    db.reasoningTokens,
			CacheReportedInput: db.cacheReportedInput,
			ModelCalls:         db.modelCalls,
			LatencyMS:          db.latencyMS,
			EstimatedCostUSD:   db.costPtr(),
			TopModel:           db.topModel(),
		})
	}
	sort.Slice(daily, func(i, j int) bool { return daily[i].Date < daily[j].Date })

	// Compute longest and current activity streaks across the local calendar range.
	days := 0
	longestStreak := 0
	running := 0
	for day := startDay; !day.After(endDay); day = day.AddDate(0, 0, 1) {
		days++
		key := day.Format("2006-01-02")
		if db := dailyMap[key]; db != nil && (db.totalTokens() > 0 || db.modelCalls > 0) {
			running++
			if running > longestStreak {
				longestStreak = running
			}
		} else {
			running = 0
		}
	}
	currentStreak := 0
	cursor := endDay
	if db := dailyMap[cursor.Format("2006-01-02")]; db == nil || (db.totalTokens() == 0 && db.modelCalls == 0) {
		cursor = cursor.AddDate(0, 0, -1)
	}
	for !cursor.Before(startDay) {
		db := dailyMap[cursor.Format("2006-01-02")]
		if db == nil || (db.totalTokens() == 0 && db.modelCalls == 0) {
			break
		}
		currentStreak++
		cursor = cursor.AddDate(0, 0, -1)
	}

	return usageAnalyticsResponse{
		Days:            days,
		StartDate:       startDay.Format("2006-01-02"),
		EndDate:         endDay.Format("2006-01-02"),
		TZOffsetMinutes: offset / 60,
		SelectedModel:   modelFilter,
		AvailableModels: availableModels,
		Summary: usageAnalyticsSummary{
			TotalTokens:         totalBucket.totalTokens(),
			InputTokens:         totalBucket.inputTokens,
			OutputTokens:        totalBucket.outputTokens,
			CachedTokens:        totalBucket.cachedTokens,
			CacheCreationTokens: totalBucket.cacheCreateTokens,
			ReasoningTokens:     totalBucket.reasoningTokens,
			CacheReportedInput:  totalBucket.cacheReportedInput,
			CacheHitRate:        totalBucket.cacheRatePtr(),
			ModelCalls:          totalBucket.modelCalls,
			ActiveDays:          len(daily),
			CurrentStreak:       currentStreak,
			LongestStreak:       longestStreak,
			PeakDay:             peakDay,
			PeakDayTokens:       peakTokens,
			AvgOutputTokPerSec:  totalBucket.tokPerSecPtr(),
			TotalLatencyMS:      totalBucket.latencyMS,
			EstimatedCostUSD:    totalBucket.costPtr(),
		},
		Daily:   daily,
		Hourly:  hours,
		ByModel: byModel,
	}
}
