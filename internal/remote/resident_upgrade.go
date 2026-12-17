package remote

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"cove/internal/updater"
)

// Workspace compatibility is independent of the v1 run journal protocol.
const workspaceProtocol = 1

func (st SyncStatus) shouldUpgrade(desktop string) bool {
	return st.DesktopManaged && !updater.IsDevVersion(st.ServiceVersion) && updater.IsNewer(st.ServiceVersion, desktop)
}

func (c *DesktopClient) prepareWorkspace(ctx context.Context, version string) error {
	if err := c.ensure(ctx); err != nil {
		return err
	}
	st, err := c.Sync(ctx, nil)
	if err != nil {
		return err
	}
	if c.executable != "" && st.shouldUpgrade(version) {
		stopped, err := c.requestUpgrade(ctx, st.ServiceVersion)
		if err != nil {
			return err
		}
		if stopped {
			if err := c.restart(ctx); err != nil {
				return err
			}
			st, err = c.Sync(ctx, nil)
			if err != nil {
				return err
			}
		}
	}
	if st.WorkspaceProtocol != workspaceProtocol {
		return fmt.Errorf("%w: service %s has workspace protocol %d, desktop requires %d", errDesktopProtocol, st.ServiceVersion, st.WorkspaceProtocol, workspaceProtocol)
	}
	return nil
}

func (c *DesktopClient) requestUpgrade(ctx context.Context, version string) (bool, error) {
	return c.requestUpgradeWithForce(ctx, version, false)
}

func (c *DesktopClient) requestUpgradeWithForce(ctx context.Context, version string, force bool) (bool, error) {
	path := "/upgrade?from=" + url.QueryEscape(version)
	if force {
		path += "&force=1"
	}
	resp, err := c.request(ctx, http.MethodPost, path, nil)
	if err != nil {
		return false, err
	}
	if resp.StatusCode == http.StatusConflict {
		// Keep compatible busy services until the next idle desktop launch.
		resp.Body.Close()
		return false, nil
	}
	err = checkDesktopResponse(resp, nil)
	return err == nil, err
}

func (c *DesktopClient) restart(ctx context.Context) error {
	// A stop acknowledgement precedes the final workspace flush. Wait for
	// the service lock to be released before asking launchd to start again.
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
		// A concurrent desktop may have launched a replacement first.
		// The retiring process stops advertising health before replying.
		if c.ping(ctx) == nil {
			return nil
		}
		if lock, err := acquireService(c.root); err == nil {
			lock.Close()
			return c.ensure(ctx)
		}
	}
}

// prepareUpdate runs after desktop shutdown, while the original bundle still
// exists. A busy (unless stopRuns is explicitly requested) or independently
// managed service must keep its executable.
func (c *DesktopClient) prepareUpdate(ctx context.Context, stopRuns bool) error {
	// Wait briefly for the resident's async yamux detach goroutine to clear
	// h.session after the desktop process exits; otherwise an immediate
	// /upgrade call races with socket EOF and receives a spurious 409 Conflict.
	detachDeadline := time.Now().Add(3 * time.Second)
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()

	var lastErr error
	for {
		if lock, err := acquireService(c.root); err == nil {
			return lock.Close()
		}
		st, err := c.Sync(ctx, nil)
		if err != nil {
			// The service may already be shutting down and closing its socket.
			lastErr = err
		} else {
			if !st.DesktopManaged {
				return fmt.Errorf("Cove service is managed externally")
			}
			if !stopRuns && st.ActiveRuns > 0 {
				return fmt.Errorf("Cove service has %d active agent turns", st.ActiveRuns)
			}
			if !st.Attached {
				stopped, err := c.requestUpgradeWithForce(ctx, st.ServiceVersion, stopRuns)
				if err != nil {
					lastErr = err
				} else if stopped {
					break
				} else {
					lastErr = fmt.Errorf("Cove service is busy or managed externally")
				}
			} else {
				lastErr = fmt.Errorf("desktop session is still attached to Cove service")
			}
			if !time.Now().Before(detachDeadline) {
				return lastErr
			}
		}
		select {
		case <-ctx.Done():
			if lastErr != nil {
				return lastErr
			}
			return ctx.Err()
		case <-ticker.C:
		}
	}

	// The upgrade acknowledgement precedes the final workspace flush and
	// active-run cancellation cleanup.
	for {
		if lock, err := acquireService(c.root); err == nil {
			return lock.Close()
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}
