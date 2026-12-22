package analytics

import (
	"net/http"
	"testing"
	"testing/synctest"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestStopDiscardsEvents(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		send := transport(func(r *http.Request) (*http.Response, error) {
			calls++
			<-r.Context().Done()
			return nil, r.Context().Err()
		})
		for _, inFlight := range []bool{false, true} {
			c := New("https://example.test/track", "td_pub_mock", "v1.2.3")
			c.http.Transport = send
			c.Track("app_opened", "en", Turn{})
			if inFlight {
				synctest.Wait()
				<-time.After(time.Second)
				synctest.Wait()
			}
			for range 200 {
				c.Track("repo_added", "en", Turn{})
			}
			c.Stop()
			synctest.Wait()
			if !inFlight && calls != 0 {
				t.Fatal("sent events after opt-out")
			}
		}
		if calls != 1 {
			t.Fatalf("sent %d requests", calls)
		}
	})
}
