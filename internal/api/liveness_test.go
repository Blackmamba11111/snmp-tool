package api

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"snmptool/internal/mib"
	"snmptool/internal/snmpcli"
)

var liveStart = time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)

func TestLivenessStartupTimeout(t *testing.T) {
	l := NewLiveness(120*time.Second, 35*time.Second, liveStart)
	if stop, _ := l.Tick(liveStart.Add(119 * time.Second)); stop {
		t.Fatal("stopped before the UI had its full startup window")
	}
	if stop, reason := l.Tick(liveStart.Add(120 * time.Second)); !stop || reason == "" {
		t.Fatalf("expected startup timeout stop at 120s, got stop=%v reason=%q", stop, reason)
	}
}

func TestLivenessHeartbeatKeepsAlive(t *testing.T) {
	l := NewLiveness(120*time.Second, 35*time.Second, liveStart)
	for i := 0; i < 30; i++ {
		now := liveStart.Add(time.Duration(i) * 10 * time.Second)
		l.Touch(now)
		if stop, reason := l.Tick(now.Add(5 * time.Second)); stop {
			t.Fatalf("stopped while UI was active at step %d: %s", i, reason)
		}
	}
}

func TestLivenessStopsAfterPageGone(t *testing.T) {
	l := NewLiveness(120*time.Second, 35*time.Second, liveStart)
	last := liveStart.Add(time.Second)
	l.Touch(last)
	// First gap over the idle limit is tolerated (may be sleep/resume).
	if stop, _ := l.Tick(last.Add(36 * time.Second)); stop {
		t.Fatal("stopped on the first missed check")
	}
	// Second consecutive missed check means the page is really gone.
	if stop, reason := l.Tick(last.Add(71 * time.Second)); !stop || reason == "" {
		t.Fatalf("expected stop on second missed check, got stop=%v reason=%q", stop, reason)
	}
}

func TestLivenessResumeFromSleep(t *testing.T) {
	l := NewLiveness(120*time.Second, 35*time.Second, liveStart)
	l.Touch(liveStart.Add(time.Second))
	// Laptop wakes after 8 hours: one missed check, then the page ticks again.
	if stop, _ := l.Tick(liveStart.Add(8 * time.Hour)); stop {
		t.Fatal("first tick after resume must not stop")
	}
	l.Touch(liveStart.Add(8*time.Hour + 2*time.Second))
	if stop, _ := l.Tick(liveStart.Add(8*time.Hour + 7*time.Second)); stop {
		t.Fatal("monitor did not reset after the page ticked again")
	}
}

func TestHandlePingTouchesLiveness(t *testing.T) {
	l := NewLiveness(time.Second, time.Second, time.Now())
	srv := &Server{Liveness: l}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/ping", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /api/ping = %d %s", rec.Code, rec.Body.String())
	}
	// A touched monitor is past its startup phase; a single idle gap must not
	// be reported as a startup timeout.
	if stop, reason := l.Tick(time.Now().Add(10 * time.Second)); stop {
		t.Fatalf("ping did not register as UI activity: %s", reason)
	}
}

func TestTrapStreamTouchesLiveness(t *testing.T) {
	store := mib.NewStore()
	l := NewLiveness(time.Second, time.Second, time.Now())
	srv := &Server{Store: store, Recv: snmpcli.NewTrapReceiver(store), Liveness: l}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/api/trap/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stream status = %d", resp.StatusCode)
	}
	if _, err := bufio.NewReader(resp.Body).ReadString('\n'); err != nil {
		t.Fatalf("read stream greeting: %v", err)
	}
	// An open event stream counts as UI activity: even a single idle gap later
	// must not be mistaken for a startup failure or a closed page.
	if stop, reason := l.Tick(time.Now().Add(5 * time.Second)); stop {
		t.Fatalf("stream connection did not register as activity: %s", reason)
	}
}

func TestLivenessTouchWithinLimitResetsMisses(t *testing.T) {
	l := NewLiveness(120*time.Second, 35*time.Second, liveStart)
	last := liveStart.Add(time.Second)
	l.Touch(last)
	if stop, _ := l.Tick(last.Add(40 * time.Second)); stop {
		t.Fatal("unexpected stop on first miss")
	}
	l.Touch(last.Add(41 * time.Second))
	if stop, _ := l.Tick(last.Add(70 * time.Second)); stop {
		t.Fatal("miss counter was not reset by a late touch")
	}
}
