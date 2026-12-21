package api

import (
	"fmt"
	"sync"
	"time"
)

// Liveness turns UI activity (page heartbeat requests and the live event
// stream) into a shutdown decision. The SNMP engine plus local HTTP server run
// in the GUI process, so a process whose page is gone - window closed, fallback
// browser tab closed, or native window creation never completed - would
// otherwise linger in the background as a windowless process.
type Liveness struct {
	mu           sync.Mutex
	started      time.Time
	lastSeen     time.Time
	sawAny       bool
	misses       int
	startTimeout time.Duration
	idleTimeout  time.Duration
}

// NewLiveness arms a monitor that gives the UI startTimeout to check in for the
// first time and then expects activity at least once every idleTimeout. Two
// consecutive missed checks are required before stopping, so a sleeping laptop
// resuming right before its page ticks again is not mistaken for a closed UI.
func NewLiveness(startTimeout, idleTimeout time.Duration, now time.Time) *Liveness {
	return &Liveness{started: now, startTimeout: startTimeout, idleTimeout: idleTimeout}
}

// Touch records UI activity (heartbeat request or live event stream traffic).
func (l *Liveness) Touch(now time.Time) {
	l.mu.Lock()
	l.sawAny = true
	l.lastSeen = now
	l.misses = 0
	l.mu.Unlock()
}

// Tick evaluates the monitor. stop is true once the UI is considered gone; the
// returned reason is written to the diagnostic log.
func (l *Liveness) Tick(now time.Time) (stop bool, reason string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.sawAny {
		if l.startTimeout > 0 && now.Sub(l.started) >= l.startTimeout {
			return true, fmt.Sprintf("界面在 %s 内未建立连接（窗口未加载），进程自动退出", l.startTimeout)
		}
		return false, ""
	}
	if gap := now.Sub(l.lastSeen); gap > l.idleTimeout {
		l.misses++
		if l.misses >= 2 {
			return true, fmt.Sprintf("界面已关闭：%s 内无心跳，进程自动退出", gap.Truncate(time.Second))
		}
		return false, ""
	}
	l.misses = 0
	return false, ""
}
