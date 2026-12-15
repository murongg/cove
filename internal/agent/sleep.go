package agent

import (
	"context"
	"log"
	"sync"
)

// Track turns, not CLI processes: pooled agents can stay alive while idle.
type sleepGuard struct {
	mu      sync.Mutex
	enabled bool
	active  int
	cancel  context.CancelFunc
	inhibit func(context.Context) error
}

// SetPreventSleep applies to both current and future turns.
func (r *ExecRunner) SetPreventSleep(enabled bool) {
	g := &r.sleep
	g.mu.Lock()
	defer g.mu.Unlock()
	g.enabled = enabled
	g.update()
}

func (g *sleepGuard) track(done <-chan struct{}) {
	g.mu.Lock()
	g.active++
	g.update()
	g.mu.Unlock()
	go func() {
		<-done
		g.mu.Lock()
		defer g.mu.Unlock()
		g.active--
		g.update()
	}()
}

func (g *sleepGuard) update() {
	if !g.enabled || g.active == 0 {
		if g.cancel != nil {
			g.cancel()
			g.cancel = nil
		}
		return
	}
	if g.cancel == nil {
		ctx, cancel := context.WithCancel(context.Background())
		g.cancel = cancel
		go func() {
			if err := g.inhibit(ctx); err != nil && ctx.Err() == nil {
				log.Printf("prevent sleep: %v", err)
			}
		}()
	}
}
