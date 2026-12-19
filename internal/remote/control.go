package remote

import (
	"sync"
	"time"
)

const defaultControlLeaseTTL = 5 * time.Minute

// ThreadController identifies the client currently holding soft write control
// over a thread so concurrent remote clients can coordinate without silent clobbering.
type ThreadController struct {
	ThreadID   string    `json:"thread_id"`
	DeviceID   string    `json:"device_id"`
	DeviceName string    `json:"device_name"`
	AcquiredAt time.Time `json:"acquired_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
}

// ControlConflict is returned when a soft-controlled write collides with
// another client's active control lease on the same thread.
type ControlConflict struct {
	Controller ThreadController `json:"controller"`
}

type controlTracker struct {
	mu     sync.Mutex
	ttl    time.Duration
	now    func() time.Time
	leases map[string]ThreadController
}

func newControlTracker() *controlTracker {
	return &controlTracker{
		ttl:    defaultControlLeaseTTL,
		now:    func() time.Time { return time.Now().UTC() },
		leases: make(map[string]ThreadController),
	}
}

func (c *controlTracker) pruneLocked(now time.Time) {
	for id, lease := range c.leases {
		if now.Sub(lease.LastSeenAt) > c.ttl {
			delete(c.leases, id)
		}
	}
}

// CheckOrAcquire checks whether deviceID can write to threadID.
// When soft is true and force is false, a live lease held by a different device
// returns a ControlConflict instead of silently overriding it.
func (c *controlTracker) CheckOrAcquire(threadID, deviceID, deviceName string, soft, force bool) (ThreadController, *ControlConflict, bool) {
	if threadID == "" || deviceID == "" {
		return ThreadController{}, nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	c.pruneLocked(now)

	if cur, ok := c.leases[threadID]; ok && cur.DeviceID != deviceID {
		if soft && !force {
			return cur, &ControlConflict{Controller: cur}, false
		}
	}
	prev, had := c.leases[threadID]
	changed := !had || prev.DeviceID != deviceID
	acq := now
	if had && prev.DeviceID == deviceID {
		acq = prev.AcquiredAt
	}
	next := ThreadController{
		ThreadID:   threadID,
		DeviceID:   deviceID,
		DeviceName: deviceName,
		AcquiredAt: acq,
		LastSeenAt: now,
	}
	c.leases[threadID] = next
	return next, nil, changed
}

// TakeControl transfers the soft control lease of threadID to deviceID.
func (c *controlTracker) TakeControl(threadID, deviceID, deviceName string) (ThreadController, bool) {
	ctrl, _, changed := c.CheckOrAcquire(threadID, deviceID, deviceName, false, true)
	return ctrl, changed
}

// Release frees the lease on threadID if deviceID owns it.
func (c *controlTracker) Release(threadID, deviceID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	cur, ok := c.leases[threadID]
	if !ok || cur.DeviceID != deviceID {
		return false
	}
	delete(c.leases, threadID)
	return true
}

// ClearThread drops any control lease associated with a deleted thread.
func (c *controlTracker) ClearThread(threadID string) {
	c.mu.Lock()
	delete(c.leases, threadID)
	c.mu.Unlock()
}

// Snapshot returns a copy of all active thread control leases.
func (c *controlTracker) Snapshot() map[string]ThreadController {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.pruneLocked(c.now())
	out := make(map[string]ThreadController, len(c.leases))
	for k, v := range c.leases {
		out[k] = v
	}
	return out
}
