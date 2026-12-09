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
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"testing"

	"github.com/huginn/huginn-nest/internal/metrics"
)

func TestHTTPMetricsMiddleware(t *testing.T) {
	registry := metrics.New(metrics.Sources{}, "test", "1.0.0-rc.1")
	app := New(Options{
		Name:    "Test",
		Store:   pingerFunc(func(ctx context.Context) error { return nil }),
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Metrics: registry,
	})
	resp, err := app.Test(httptest.NewRequest("GET", "/healthz", nil))
	if err != nil {
		t.Fatalf("request: %v", err)
	}
	_ = resp.Body.Close()

	families, err := registry.Registry().Gather()
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}
	found := false
	for _, family := range families {
		if family.GetName() != "nest_http_requests_total" {
			continue
		}
		for _, metric := range family.Metric {
			labels := map[string]string{}
			for _, pair := range metric.Label {
				labels[pair.GetName()] = pair.GetValue()
			}
			if labels["route"] == "/healthz" && labels["method"] == "GET" && labels["status"] == "200" {
				found = true
			}
		}
	}
	if !found {
		t.Fatal("healthz request metric missing")
	}
}
