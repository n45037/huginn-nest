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

package auth

import (
	"math"
	"sync"
	"time"
)

const limiterCleanupThreshold = 10000

type rateWindow struct {
	count int
	reset time.Time
}

type limiter struct {
	mu      sync.Mutex
	now     func() time.Time
	windows map[string]rateWindow
}

func newLimiter(now func() time.Time) *limiter {
	return &limiter{
		now:     now,
		windows: make(map[string]rateWindow),
	}
}

// allow counts one hit and reports whether it is under the fixed-window limit.
// A non-positive limit disables the check.
func (l *limiter) allow(key string, limit int, period time.Duration) (bool, int) {
	if limit <= 0 {
		return true, 0
	}
	if l == nil {
		return true, 0
	}

	now := l.now().UTC()
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(l.windows) > limiterCleanupThreshold {
		for candidate, window := range l.windows {
			if !now.Before(window.reset) {
				delete(l.windows, candidate)
			}
		}
	}

	window, ok := l.windows[key]
	if !ok || !now.Before(window.reset) {
		window = rateWindow{reset: now.Add(period)}
	}
	if window.count >= limit {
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

func (s *Service) allow(source, action string, limit int, period time.Duration) error {
	if limit <= 0 {
		return nil
	}
	allowed, retry := s.limiter.allow(action+"|source|"+source, limit, period)
	if allowed {
		return nil
	}
	return rateLimitError(retry)
}

func (s *Service) allowKey(publicKey, action string, limit int, period time.Duration) error {
	if limit <= 0 {
		return nil
	}
	allowed, retry := s.limiter.allow(action+"|key|"+publicKey, limit, period)
	if allowed {
		return nil
	}
	return rateLimitError(retry)
}

func rateLimitError(retryAfter int) *Error {
	return &Error{
		Code:       "rate_limited",
		Status:     429,
		Message:    "Too many authentication attempts.",
		Details:    map[string]any{"retry_after": retryAfter},
		RetryAfter: retryAfter,
	}
}
