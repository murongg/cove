package bots

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"cove/internal/process"
)

// CronSchedule represents a parsed standard 5-field cron expression:
// minute (0-59), hour (0-23), day-of-month (1-31), month (1-12), day-of-week (0-6, Sun=0).
type CronSchedule struct {
	Minute map[int]bool
	Hour   map[int]bool
	DOM    map[int]bool
	Month  map[int]bool
	DOW    map[int]bool
}

// ParseCron parses a 5-field cron expression supporting *, */step, a-b, a-b/step, and comma lists.
func ParseCron(expr string) (*CronSchedule, error) {
	fields := strings.Fields(strings.TrimSpace(expr))
	if len(fields) != 5 {
		return nil, fmt.Errorf("cron expression must have 5 fields, got %d: %q", len(fields), expr)
	}
	min, err := parseCronField(fields[0], 0, 59)
	if err != nil {
		return nil, fmt.Errorf("minute: %w", err)
	}
	hr, err := parseCronField(fields[1], 0, 23)
	if err != nil {
		return nil, fmt.Errorf("hour: %w", err)
	}
	dom, err := parseCronField(fields[2], 1, 31)
	if err != nil {
		return nil, fmt.Errorf("day-of-month: %w", err)
	}
	mon, err := parseCronField(fields[3], 1, 12)
	if err != nil {
		return nil, fmt.Errorf("month: %w", err)
	}
	dow, err := parseCronField(fields[4], 0, 6)
	if err != nil {
		return nil, fmt.Errorf("day-of-week: %w", err)
	}
	return &CronSchedule{Minute: min, Hour: hr, DOM: dom, Month: mon, DOW: dow}, nil
}

// Matches reports whether t satisfies the 5-field cron expression.
func (c *CronSchedule) Matches(t time.Time) bool {
	if c == nil {
		return false
	}
	return c.Minute[t.Minute()] &&
		c.Hour[t.Hour()] &&
		c.DOM[t.Day()] &&
		c.Month[int(t.Month())] &&
		c.DOW[int(t.Weekday())]
}

func parseCronField(field string, minVal, maxVal int) (map[int]bool, error) {
	out := make(map[int]bool)
	for _, part := range strings.Split(field, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil, fmt.Errorf("empty token in %q", field)
		}
		step := 1
		rangeStr := part
		if strings.Contains(part, "/") {
			pieces := strings.Split(part, "/")
			if len(pieces) != 2 {
				return nil, fmt.Errorf("invalid step %q", part)
			}
			s, err := strconv.Atoi(pieces[1])
			if err != nil || s <= 0 {
				return nil, fmt.Errorf("invalid step value %q", pieces[1])
			}
			step = s
			rangeStr = pieces[0]
		}
		var lo, hi int
		switch {
		case rangeStr == "*":
			lo, hi = minVal, maxVal
		case strings.Contains(rangeStr, "-"):
			bounds := strings.Split(rangeStr, "-")
			if len(bounds) != 2 {
				return nil, fmt.Errorf("invalid range %q", rangeStr)
			}
			a, err1 := strconv.Atoi(bounds[0])
			b, err2 := strconv.Atoi(bounds[1])
			if err1 != nil || err2 != nil || a < minVal || b > maxVal || a > b {
				return nil, fmt.Errorf("range out of bounds %q (%d..%d)", rangeStr, minVal, maxVal)
			}
			lo, hi = a, b
		default:
			v, err := strconv.Atoi(rangeStr)
			if err != nil || v < minVal || v > maxVal {
				return nil, fmt.Errorf("value out of bounds %q (%d..%d)", rangeStr, minVal, maxVal)
			}
			lo, hi = v, v
			if strings.Contains(part, "/") {
				hi = maxVal
			}
		}
		for v := lo; v <= hi; v += step {
			out[v] = true
		}
	}
	return out, nil
}

// ParseSchedulePreset converts a preset ("hourly", "daily", "weekdays", "weekly")
// or a raw 5-field cron expression into a validated 5-field cron expression and
// a concise human-readable schedule label.
func ParseSchedulePreset(trigger, hhmm string, day int) (cronExpr, humanLabel string, err error) {
	trig := strings.TrimSpace(trigger)
	if trig == "" {
		return "", "", fmt.Errorf("schedule trigger is required")
	}
	hour, minute := 9, 0
	if strings.TrimSpace(hhmm) != "" {
		parts := strings.Split(strings.TrimSpace(hhmm), ":")
		if len(parts) != 2 {
			return "", "", fmt.Errorf("invalid time %q (expected HH:MM)", hhmm)
		}
		h, err1 := strconv.Atoi(parts[0])
		m, err2 := strconv.Atoi(parts[1])
		if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 {
			return "", "", fmt.Errorf("time out of range %q (expected 00:00..23:59)", hhmm)
		}
		hour, minute = h, m
	}
	if day < 0 || day > 6 {
		day = 1
	}
	dayNames := []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}
	switch strings.ToLower(trig) {
	case "hourly":
		return fmt.Sprintf("%d * * * *", minute), fmt.Sprintf("Hourly at :%02d", minute), nil
	case "daily":
		return fmt.Sprintf("%d %d * * *", minute, hour), fmt.Sprintf("Daily %02d:%02d", hour, minute), nil
	case "weekdays":
		return fmt.Sprintf("%d %d * * 1-5", minute, hour), fmt.Sprintf("Weekdays %02d:%02d", hour, minute), nil
	case "weekly":
		return fmt.Sprintf("%d %d * * %d", minute, hour, day), fmt.Sprintf("Weekly %s %02d:%02d", dayNames[day], hour, minute), nil
	default:
		if _, err := ParseCron(trig); err != nil {
			return "", "", err
		}
		return trig, trig, nil
	}
}

// ParseOneShotTime parses an absolute RFC3339 / local datetime or relative
// duration ("+10m", "+2h", "15m") into a concrete fire time relative to now.
func ParseOneShotTime(raw string, now time.Time) (time.Time, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return time.Time{}, fmt.Errorf("one-shot time is required")
	}
	if strings.HasPrefix(s, "+") {
		d, err := time.ParseDuration(strings.TrimPrefix(s, "+"))
		if err != nil || d <= 0 {
			return time.Time{}, fmt.Errorf("invalid relative duration %q", raw)
		}
		return now.Add(d), nil
	}
	if d, err := time.ParseDuration(s); err == nil && d > 0 {
		return now.Add(d), nil
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, nil
	}
	for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02T15:04"} {
		if t, err := time.ParseInLocation(layout, s, now.Location()); err == nil {
			return t, nil
		}
	}
	if t, err := time.ParseInLocation("15:04", s, now.Location()); err == nil {
		cand := time.Date(now.Year(), now.Month(), now.Day(), t.Hour(), t.Minute(), 0, 0, now.Location())
		if !cand.After(now) {
			cand = cand.Add(24 * time.Hour)
		}
		return cand, nil
	}
	return time.Time{}, fmt.Errorf("invalid time %q (use RFC3339, YYYY-MM-DD HH:MM, HH:MM, or +10m)", raw)
}

const (
	schedulerLeaseFile      = ".scheduler.lease.json"
	schedulerLeaseLockFile  = ".scheduler.lease.lock"
	defaultIdleDistillAfter = 4 * time.Hour
	tidyFailureBackoff      = time.Hour
)

type schedulerLease struct {
	OwnerID   string    `json:"owner_id"`
	PID       int       `json:"pid"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Scheduler evaluates enabled Bot cron automations, one-shot reminders, local
// event triggers (GitHub / Linear), and nightly tidy-up routines on a background
// goroutine. A lightweight file lease coordinates Desktop and resident cove serve
// so only one process triggers due automations at any time.
type Scheduler struct {
	mu               sync.Mutex
	manager          *Manager
	ownerID          string
	interval         time.Duration
	idleDistillAfter time.Duration
	lastTick         map[string]int64     // key -> unix minute
	lastTidyDay      map[string]string    // botID -> YYYY-MM-DD of most recent scheduled/catch-up tidy attempt
	tidyRetryAfter   map[string]time.Time // botID -> earliest retry after transient tidy failure
	lastIdleDistill  map[string]string    // botID::chatID -> last undistilled message ID attempted
	lastResetUserAt  map[string]int64     // botID::chatID -> unix nano of LastUserMsgAt already reset
	lastErr          map[string]string    // deduped rule error key -> last recorded error summary
	eventPoller      EventPoller
	cancel           context.CancelFunc
	done             chan struct{}
}

// NewScheduler creates a background cron scheduler bound to Manager.
func NewScheduler(mgr *Manager, interval time.Duration) *Scheduler {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	return &Scheduler{
		manager:          mgr,
		ownerID:          fmt.Sprintf("pid-%d-%s", os.Getpid(), newID()[:6]),
		interval:         interval,
		idleDistillAfter: defaultIdleDistillAfter,
		lastTick:         make(map[string]int64),
		lastTidyDay:      make(map[string]string),
		tidyRetryAfter:   make(map[string]time.Time),
		lastIdleDistill:  make(map[string]string),
		lastResetUserAt:  make(map[string]int64),
		lastErr:          make(map[string]string),
	}
}

func nightlyTidyDueAt(now time.Time) time.Time {
	today03 := time.Date(now.Year(), now.Month(), now.Day(), 3, 0, 0, 0, now.Location())
	if !now.Before(today03) {
		return today03
	}
	return today03.AddDate(0, 0, -1)
}

func dailyResetDueAt(now time.Time) time.Time {
	today04 := time.Date(now.Year(), now.Month(), now.Day(), 4, 0, 0, 0, now.Location())
	if !now.Before(today04) {
		return today04
	}
	return today04.AddDate(0, 0, -1)
}

func (sc *Scheduler) reportRuleError(slug, key, trigger, msg string) {
	sc.mu.Lock()
	if sc.lastErr == nil {
		sc.lastErr = make(map[string]string)
	}
	same := sc.lastErr[key] == msg
	sc.lastErr[key] = msg
	sc.mu.Unlock()
	if same {
		return
	}
	log.Printf("bots: scheduler %s (%s): %s", trigger, slug, msg)
	if sc.manager != nil {
		_ = sc.manager.recordActivity(slug, ActivityEntry{
			Trigger: trigger,
			Summary: msg,
			Status:  "error",
		})
	}
}

func (sc *Scheduler) clearRuleError(key string) {
	sc.mu.Lock()
	delete(sc.lastErr, key)
	sc.mu.Unlock()
}

// SetEventPoller overrides the external event poller (used by unit tests).
func (sc *Scheduler) SetEventPoller(fn EventPoller) {
	sc.mu.Lock()
	sc.eventPoller = fn
	sc.mu.Unlock()
}

func (sc *Scheduler) lockLease() (*os.File, error) {
	lockPath := filepath.Join(sc.manager.store.Root(), schedulerLeaseLockFile)
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := process.Lock(f); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

func (sc *Scheduler) acquireOrRenewLease(now time.Time) bool {
	if sc.manager == nil || sc.manager.store == nil {
		return true
	}
	// Serialize lease check-and-write across Desktop and Resident processes so
	// two schedulers racing on an absent or expired lease cannot both claim it.
	lock, err := sc.lockLease()
	if err != nil {
		return false
	}
	defer lock.Close()

	leasePath := filepath.Join(sc.manager.store.Root(), schedulerLeaseFile)
	if raw, err := os.ReadFile(leasePath); err == nil {
		var cur schedulerLease
		if json.Unmarshal(raw, &cur) == nil && cur.OwnerID != "" && cur.OwnerID != sc.ownerID && now.Before(cur.ExpiresAt) {
			return false
		}
	}
	ttl := 25 * time.Second
	if sc.interval > 10*time.Second {
		ttl = sc.interval + 15*time.Second
	}
	next := schedulerLease{
		OwnerID:   sc.ownerID,
		PID:       os.Getpid(),
		ExpiresAt: now.Add(ttl),
	}
	return writeJSONAtomic(leasePath, next) == nil
}

func (sc *Scheduler) releaseLease() {
	if sc.manager == nil || sc.manager.store == nil {
		return
	}
	lock, err := sc.lockLease()
	if err != nil {
		return
	}
	defer lock.Close()

	leasePath := filepath.Join(sc.manager.store.Root(), schedulerLeaseFile)
	raw, err := os.ReadFile(leasePath)
	if err != nil {
		return
	}
	var cur schedulerLease
	if json.Unmarshal(raw, &cur) == nil && cur.OwnerID == sc.ownerID {
		_ = os.Remove(leasePath)
	}
}

// Start launches the scheduler loop until Stop or parent ctx cancellation.
func (sc *Scheduler) Start(ctx context.Context) {
	sc.mu.Lock()
	if sc.cancel != nil {
		sc.mu.Unlock()
		return
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	sc.cancel = cancel
	sc.done = done
	sc.mu.Unlock()

	go func() {
		defer close(done)
		ticker := time.NewTicker(sc.interval)
		defer ticker.Stop()
		for {
			select {
			case <-runCtx.Done():
				return
			case now := <-ticker.C:
				sc.EvaluateAt(now)
			}
		}
	}()
}

// Stop stops the background scheduler goroutine and waits for exit.
func (sc *Scheduler) Stop() {
	sc.mu.Lock()
	cancel := sc.cancel
	done := sc.done
	sc.cancel = nil
	sc.done = nil
	sc.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
	if sc.manager != nil {
		sc.manager.stopGoals()
	}
	sc.releaseLease()
}

// EvaluateAt checks all enabled cron automations, one-shot reminders, and local
// event triggers against now (deduplicated per minute and single-writer leased).
// Exported for deterministic unit testing without wall-clock sleeps.
func (sc *Scheduler) EvaluateAt(now time.Time) int {
	if sc.manager == nil {
		return 0
	}
	sc.manager.SyncAllSidecars()
	botsList := sc.manager.Bots()
	triggered := 0
	// A lease holder may predate a newly created bot. Goal reservations
	// coordinate per bot on disk, independent of the automation lease.
	for _, b := range botsList {
		if sc.manager.scheduleGoal(b.ID, now) {
			triggered++
		}
	}
	if !sc.acquireOrRenewLease(now) {
		return triggered
	}
	minuteKey := now.Unix() / 60
	for _, b := range botsList {
		if b.Paused {
			continue
		}
		for _, au := range b.Automations {
			if !au.Enabled {
				continue
			}
			// One-shot reminder (--once --by): fire once when due, then delete.
			if au.Once && !au.RunAt.IsZero() {
				if now.Before(au.RunAt) {
					continue
				}
				key := b.ID + "::once::" + au.ID
				sc.mu.Lock()
				already := sc.lastTick[key] != 0
				if !already {
					sc.lastTick[key] = minuteKey
				}
				sc.mu.Unlock()
				if already {
					continue
				}
				if _, err := sc.manager.RunAutomation(b.ID, au.ID, false); err == nil {
					sc.clearRuleError(key)
					_ = sc.manager.DeleteAutomation(b.ID, au.ID)
					triggered++
				} else {
					// Clear lastTick on error so transient failures never permanently poison a one-shot reminder.
					sc.mu.Lock()
					delete(sc.lastTick, key)
					sc.mu.Unlock()
					sc.reportRuleError(b.Slug, key, "Reminder · "+au.Title, fmt.Sprintf("One-shot reminder %q failed to start: %v", au.Title, err))
				}
				continue
			}
			// Local polling event trigger (--on github.review_requested | github.ci_failed | linear.assigned).
			if strings.TrimSpace(au.EventSource) != "" {
				if !au.LastPollAt.IsZero() && now.Sub(au.LastPollAt) < 2*time.Minute {
					continue
				}
				poller := sc.eventPoller
				if poller == nil {
					poller = func(ctx context.Context, bot *Bot, rule Automation) ([]ExternalTriggerEvent, error) {
						return sc.manager.PollExternalEvents(ctx, nil, bot, rule)
					}
				}
				pollCtx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
				events, err := poller(pollCtx, b, au)
				cancel()
				_, _ = sc.manager.UpdateAutomation(b.ID, au.ID, func(a *Automation) {
					a.LastPollAt = now
				})
				pollErrKey := b.ID + "::poll::" + au.ID
				if err != nil {
					sc.reportRuleError(b.Slug, pollErrKey, "Event Poll · "+au.Title, fmt.Sprintf("Event poll failed (%s): %v", au.EventSource, err))
					continue
				}
				sc.clearRuleError(pollErrKey)
				if len(events) == 0 {
					continue
				}
				seen := make(map[string]bool, len(au.SeenEvents))
				for _, id := range au.SeenEvents {
					seen[id] = true
				}
				var fresh []ExternalTriggerEvent
				var nextSeen []string
				nextSeen = append(nextSeen, au.SeenEvents...)
				for _, ev := range events {
					if ev.ID == "" || seen[ev.ID] {
						continue
					}
					seen[ev.ID] = true
					fresh = append(fresh, ev)
					nextSeen = append(nextSeen, ev.ID)
				}
				if len(nextSeen) > 100 {
					nextSeen = nextSeen[len(nextSeen)-100:]
				}
				if len(fresh) == 0 {
					continue
				}
				var evSummary strings.Builder
				evSummary.WriteString("Triggered by new external event(s):\n")
				for _, ev := range fresh {
					evSummary.WriteString("- ")
					evSummary.WriteString(ev.Summary)
					evSummary.WriteByte('\n')
				}
				if _, err := sc.manager.runAutomation(b.ID, au.ID, false, evSummary.String(), nextSeen); err == nil {
					triggered++
				}
				continue
			}
			if strings.TrimSpace(au.CronExpr) == "" {
				continue
			}
			cronErrKey := b.ID + "::cron::" + au.ID
			parsed, err := ParseCron(au.CronExpr)
			if err != nil {
				sc.reportRuleError(b.Slug, cronErrKey, "Schedule · "+au.Title, fmt.Sprintf("Invalid cron expression %q: %v", au.CronExpr, err))
				continue
			}
			sc.clearRuleError(cronErrKey)
			if !parsed.Matches(now) {
				continue
			}
			key := b.ID + "::" + au.ID
			sc.mu.Lock()
			already := sc.lastTick[key] == minuteKey
			if !already {
				sc.lastTick[key] = minuteKey
			}
			sc.mu.Unlock()
			if already {
				continue
			}
			if _, err := sc.manager.RunAutomation(b.ID, au.ID, false); err == nil {
				sc.clearRuleError(b.ID + "::run::" + au.ID)
				triggered++
			} else {
				sc.reportRuleError(b.Slug, b.ID+"::run::"+au.ID, "Schedule · "+au.Title, fmt.Sprintf("Scheduled automation %q failed to start: %v", au.Title, err))
			}
		}

		// Nightly Memory Tidy-up at 03:00 local time, with catch-up after missed runs
		// (e.g. desktop app closed or laptop asleep across 03:00).
		if b.TidyUp {
			dueAt := nightlyTidyDueAt(now)
			exactTick := now.Hour() == 3 && now.Minute() == 0
			missedRun := len(b.Memories) >= 2 &&
				!b.CreatedAt.IsZero() && b.CreatedAt.Before(dueAt) &&
				b.LastTidyAt.Before(dueAt)
			if exactTick || missedRun {
				dayKey := dueAt.Format("2006-01-02")
				key := b.ID + "::nightly-tidy"
				sc.mu.Lock()
				already := sc.lastTidyDay[key] == dayKey
				if !already && now.Before(sc.tidyRetryAfter[b.ID]) {
					already = true
				}
				if !already {
					sc.lastTidyDay[key] = dayKey
				}
				sc.mu.Unlock()
				if !already {
					bid := b.ID
					evalAt := now
					// Run semantic tidy-up off the tick loop when a live executor is attached;
					// stay synchronous in offline/test mode so deterministic assertions see results immediately.
					if sc.manager.getMemoryExecutor() != nil {
						go func() {
							ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
							defer cancel()
							if _, err := sc.manager.tidyUpBotMemoryAt(ctx, bid, evalAt); err != nil {
								sc.mu.Lock()
								delete(sc.lastTidyDay, key)
								sc.tidyRetryAfter[bid] = evalAt.Add(tidyFailureBackoff)
								sc.mu.Unlock()
							}
						}()
					} else {
						_, _ = sc.manager.tidyUpBotMemoryAt(context.Background(), bid, evalAt)
					}
					triggered++
				}
			}
		}

		// Configurable idle / daily auto-reset: distill + handover before resetting stale chats.
		autoResetChats := map[string]bool{}
		if resetMode := NormalizeAutoResetMode(b.AutoResetMode); resetMode != AutoResetOff {
			dailyBoundary := dailyResetDueAt(now)
			for _, ch := range b.Chats {
				if !ch.HasActiveContextSinceReset() || ch.HasStreamingMessage() {
					continue
				}
				lastUserAt := ch.EffectiveLastUserMsgAt()
				if lastUserAt.IsZero() {
					continue
				}
				due := false
				triggerKind := TriggerIdleReset
				switch resetMode {
				case AutoResetIdle4h:
					due = now.Sub(lastUserAt) >= 4*time.Hour
				case AutoResetIdle12h:
					due = now.Sub(lastUserAt) >= 12*time.Hour
				case AutoResetDaily:
					due = lastUserAt.Before(dailyBoundary)
					triggerKind = TriggerDailyReset
				}
				if !due {
					continue
				}
				rKey := b.ID + "::" + ch.ID
				stamp := lastUserAt.UnixNano()
				sc.mu.Lock()
				already := sc.lastResetUserAt[rKey] == stamp
				if !already {
					sc.lastResetUserAt[rKey] = stamp
				}
				sc.mu.Unlock()
				if already {
					continue
				}
				autoResetChats[ch.ID] = true
				bid, cid, trig := b.ID, ch.ID, triggerKind
				if b.AutoMemory && sc.manager.getMemoryExecutor() != nil {
					go func() {
						ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
						defer cancel()
						_, _ = sc.manager.AutoResetChatSession(ctx, bid, cid, trig)
					}()
				} else {
					_, _ = sc.manager.AutoResetChatSession(context.Background(), bid, cid, trig)
				}
				triggered++
			}
		}

		// Idle auto-distill: extract durable memories once a chat has gone quiet
		// (default 4h since the last real user message), instead of running on every turn.
		if b.AutoMemory && sc.manager.getMemoryExecutor() != nil {
			idleAfter := sc.idleDistillAfter
			if idleAfter <= 0 {
				idleAfter = defaultIdleDistillAfter
			}
			for _, ch := range b.Chats {
				if autoResetChats[ch.ID] || ch.HasStreamingMessage() {
					continue
				}
				pending, lastMsgID, userCount := collectUndistilledMessages(ch, 0)
				if userCount == 0 || len(pending) < 2 || lastMsgID == "" {
					continue
				}
				lastUserAt := ch.EffectiveLastUserMsgAt()
				if lastUserAt.IsZero() || now.Sub(lastUserAt) < idleAfter {
					continue
				}
				dKey := b.ID + "::" + ch.ID
				sc.mu.Lock()
				already := sc.lastIdleDistill[dKey] == lastMsgID
				if !already {
					sc.lastIdleDistill[dKey] = lastMsgID
				}
				sc.mu.Unlock()
				if already {
					continue
				}
				bid, cid := b.ID, ch.ID
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
					defer cancel()
					if _, _, err := sc.manager.DistillChatMemories(ctx, bid, cid); err != nil {
						sc.mu.Lock()
						if sc.lastIdleDistill[dKey] == lastMsgID {
							delete(sc.lastIdleDistill, dKey)
						}
						sc.mu.Unlock()
					}
				}()
				triggered++
			}
		}

		// Look-around heartbeat every 30 minutes when enabled and a live executor is attached.
		if b.LookAround && (now.Minute() == 0 || now.Minute() == 30) && sc.manager.getExecutor() != nil {
			key := b.ID + "::look-around"
			sc.mu.Lock()
			already := sc.lastTick[key] == minuteKey
			if !already {
				sc.lastTick[key] = minuteKey
			}
			sc.mu.Unlock()
			if !already {
				_ = sc.manager.RunLookAround(b.ID)
				triggered++
			}
		}
	}
	return triggered
}
