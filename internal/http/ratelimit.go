// Huginn Nest — a self-hosted, single-binary, Discord-like community server for the Huginn network.
// Copyright (C) 2026 Artemii Fedotov (n45037)
//
// This program is free software: you can redistribute it and/or modify
// it under the terms of the GNU Affero General Public License as published
// by the Free Software Foundation, either version 3 of the License, or
// (at your option) any later version.
//
// This program is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
// GNU Affero General Public License for more details.
//
// You should have received a copy of the GNU Affero General Public License
// along with this program.  If not, see <https://www.gnu.org/licenses/>.

package http

import (
	"math"
	"sync"
	"time"
)

const (
	messageRateLimit  = 120
	messageRatePeriod = time.Minute
)

type fixedWindow struct {
	count int
	reset time.Time
}

type fixedWindowLimiter struct {
	mu      sync.Mutex
	now     func() time.Time
	limit   int
	period  time.Duration
	windows map[string]fixedWindow
}

func newFixedWindowLimiter(limit int, period time.Duration) *fixedWindowLimiter {
	return &fixedWindowLimiter{
		now:     time.Now,
		limit:   limit,
		period:  period,
		windows: make(map[string]fixedWindow),
	}
}

func (l *fixedWindowLimiter) allow(key string) (bool, int) {
	if l == nil || l.limit <= 0 {
		return true, 0
	}
	now := l.now().UTC()
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(l.windows) > 10000 {
		for candidate, window := range l.windows {
			if !now.Before(window.reset) {
				delete(l.windows, candidate)
			}
		}
	}
	window, ok := l.windows[key]
	if !ok || !now.Before(window.reset) {
		window = fixedWindow{reset: now.Add(l.period)}
	}
	if window.count >= l.limit {
		retry := int(math.Ceil(window.reset.Sub(now).Seconds()))
		if retry < 1 {
			retry = 1
		}
		return false, retry
	}
	window.count++
	l.windows[key] = window
	return true, 0
}
