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

package admin

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"

	"github.com/huginn/huginn-nest/internal/metrics"
)

func adminRequest(t *testing.T, app *fiber.App, path, token string) (int, string) {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("request %s: %v", path, err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp.StatusCode, string(body)
}

func TestAdminRequiresBearerToken(t *testing.T) {
	app := New(Options{Token: "0123456789abcdef"})
	if status, _ := adminRequest(t, app, "/healthz", ""); status != fiber.StatusUnauthorized {
		t.Fatalf("no token status = %d", status)
	}
	if status, _ := adminRequest(t, app, "/healthz", "wrong-token"); status != fiber.StatusUnauthorized {
		t.Fatalf("wrong token status = %d", status)
	}
	if status, _ := adminRequest(t, app, "/healthz", "0123456789abcdef"); status != fiber.StatusOK {
		t.Fatalf("good token status = %d", status)
	}
}

func TestAdminMetrics(t *testing.T) {
	registry := metrics.New(metrics.Sources{}, "test-version", "1.0.0-rc.1")
	registry.ObserveHTTP("GET", "/healthz", 200, 0)
	app := New(Options{Metrics: registry})
	status, body := adminRequest(t, app, "/metrics", "")
	if status != fiber.StatusOK {
		t.Fatalf("status = %d", status)
	}
	for _, want := range []string{
		"nest_build_info",
		"go_goroutines",
		"nest_http_requests_total",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("metrics missing %q", want)
		}
	}
}

func TestAdminPprofGate(t *testing.T) {
	disabled := New(Options{})
	if status, _ := adminRequest(t, disabled, "/debug/pprof/", ""); status != fiber.StatusNotFound {
		t.Fatalf("disabled pprof status = %d", status)
	}

	enabled := New(Options{Pprof: true})
	status, body := adminRequest(t, enabled, "/debug/pprof/", "")
	if status != fiber.StatusOK {
		t.Fatalf("pprof status = %d", status)
	}
	if !strings.Contains(body, "goroutine") {
		t.Fatalf("pprof index body = %q", body)
	}
}
