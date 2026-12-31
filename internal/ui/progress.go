package coveui

import (
	"fmt"
	"strings"
	"time"

	"cove/internal/components"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// bindLiveElapsed anchors a whole-second elapsed ticker at startedAt and writes
// formatted durations into the returned signal. It mirrors the UI-clock pattern
// of renderRunningStatusPill so headless ui.Tester.Advance stays deterministic:
// the wall-clock anchor is captured once against the UI clock, then each tick
// aligns to the next whole-second boundary. Ticks stop permanently once live()
// returns false; the Watch re-anchors automatically when startedAt changes
// again (for example on a new turn reusing the same header row).
func bindLiveElapsed(track func(), startedAt func() time.Time, live func() bool) *ui.Signal[string] {
	c := ui.Current()
	sig := ui.NewSignal("")
	ui.Watch(func() time.Time {
		if track != nil {
			track()
		}
		return startedAt()
	}, func(started, _ time.Time) {
		if started.IsZero() {
			sig.Set("")
			return
		}
		baseElapsed := max(0, time.Since(started))
		anchorUI := c.Now()
		var cancel func()
		stopped := false
		var tick func()
		tick = func() {
			if stopped || (live != nil && !live()) {
				return
			}
			elapsed := baseElapsed + max(0, c.Now().Sub(anchorUI))
			sig.Set(formatRunningElapsed(elapsed))
			// Align each tick to the next whole-second boundary to avoid drift.
			delay := time.Second - (elapsed % time.Second)
			if delay <= 0 {
				delay = time.Second
			}
			cancel = c.After(delay, tick)
		}
		tick()
		ui.OnCleanup(func() {
			stopped = true
			if cancel != nil {
				cancel()
				cancel = nil
			}
		})
	})
	return sig
}

// formatFreshness renders a compact "Ns" / "Nm Ms" duration for
// last-activity indicators where "0m 05s" would be too wide.
func formatFreshness(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	sec := max(1, int(d/time.Second))
	if sec < 60 {
		return fmt.Sprintf("%ds", sec)
	}
	return formatRunningElapsed(d)
}

// firstDetailLine returns the first non-empty line of a streamed tool detail
// so long sub-agent transcripts stay on one shimmering header line.
func firstDetailLine(detail string) string {
	detail = strings.TrimSpace(detail)
	if i := strings.IndexByte(detail, '\n'); i >= 0 {
		detail = strings.TrimSpace(detail[:i])
	}
	return detail
}

// bindFreshnessSecs ticks the age of the last activity once per second while
// live() holds, reporting whole elapsed seconds (0 while unknown). The anchor
// is re-read on every tick so newer events reset the counter.
func bindFreshnessSecs(track func(), at func() time.Time, live func() bool) *ui.Signal[int] {
	c := ui.Current()
	sig := ui.NewSignal(0)
	ui.Watch(func() time.Time {
		if track != nil {
			track()
		}
		return at()
	}, func(atT, _ time.Time) {
		if atT.IsZero() {
			sig.Set(0)
			return
		}
		var cancel func()
		stopped := false
		var tick func()
		tick = func() {
			if stopped || (live != nil && !live()) {
				return
			}
			cur := at()
			if cur.IsZero() {
				sig.Set(0)
			} else {
				sig.Set(max(1, int(time.Since(cur)/time.Second)))
			}
			cancel = c.After(time.Second, tick)
		}
		tick()
		ui.OnCleanup(func() {
			stopped = true
			if cancel != nil {
				cancel()
				cancel = nil
			}
		})
	})
	return sig
}

const freshnessStaleSecs = 30

// renderWorkFreshness renders the trailing "last activity Ns ago" indicator
// for live turns; stretches without events dim to muted ink after 30s.
func (a *App) renderWorkFreshness(pal components.Palette, freshSig *ui.Signal[int]) {
	ui.Dynamic(func() {
		_ = a.sig.locale.Get()
		secs := freshSig.Get()
		if secs <= 0 {
			return
		}
		col := pal.Success
		if secs >= freshnessStaleSecs {
			col = pal.TextMuted
		}
		ui.Row().Key("work-freshness").Style(style.Gap(5), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			ui.Box().Style(style.Width(5), style.Height(5), style.Radius(components.RadiusPill), style.Background(col), style.NoShrink(true))
			ui.Text(a.tf("chat.lastActivityAgo", map[string]any{"duration": formatFreshness(time.Duration(secs) * time.Second)})).
				Style(style.FontSize(11), style.FontFeatures(components.TabularNums), style.TextColor(col), style.SingleLine(true))
		})
	})
}
