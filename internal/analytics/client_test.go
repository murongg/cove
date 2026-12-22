package analytics

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestDeliveryFailureDropsEventsAndRecovers(t *testing.T) {
	for _, failure := range []string{"offline", "timeout", "rate-limit", "unavailable", "panic"} {
		t.Run(failure, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c := New("https://example.test/track", "td_pub_mock", "v1.2.3")
				defer c.Stop()
				calls := 0
				c.http.Transport = transport(func(r *http.Request) (*http.Response, error) {
					calls++
					if calls == 1 {
						switch failure {
						case "offline":
							return nil, errors.New("offline")
						case "timeout":
							<-r.Context().Done()
							return nil, r.Context().Err()
						case "rate-limit":
							return &http.Response{StatusCode: 429, Body: http.NoBody}, nil
						case "unavailable":
							return &http.Response{StatusCode: 503, Body: http.NoBody}, nil
						case "panic":
							panic("mock transport failure")
						}
					}
					body, err := io.ReadAll(r.Body)
					if err != nil || strings.Contains(string(body), "dropped") {
						t.Error("replayed an event from the outage")
					}
					return &http.Response{StatusCode: 202, Body: http.NoBody}, nil
				})
				c.Track("dropped", "en", Turn{})
				<-time.After(6 * time.Second)
				for range 200 {
					c.Track("dropped", "en", Turn{})
				}
				<-time.After(30 * time.Second)
				synctest.Wait()
				if calls != 1 {
					t.Fatalf("got %d requests during outage", calls)
				}
				<-time.After(time.Minute)
				c.Track("repo_added", "en", Turn{})
				<-time.After(2 * time.Second)
				synctest.Wait()
				if calls != 2 {
					t.Fatalf("expected one fresh request after recovery, got %d requests", calls)
				}
			})
		})
	}
}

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
