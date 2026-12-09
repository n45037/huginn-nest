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

package metrics

import (
	"context"
	"testing"

	dto "github.com/prometheus/client_model/go"

	"github.com/huginn/huginn-nest/internal/gateway"
	"github.com/huginn/huginn-nest/internal/lua"
	"github.com/huginn/huginn-nest/internal/media"
	"github.com/huginn/huginn-nest/internal/store"
)

type fakeStore struct{}

func (fakeStore) MetricsSnapshot(context.Context) (store.MetricsSnapshot, error) {
	return store.MetricsSnapshot{Messages: 12, Attachments: 3, PendingDeletions: 2}, nil
}

type fakeGateway struct{}

func (fakeGateway) Stats() gateway.Stats { return gateway.Stats{Sessions: 4, Online: 2} }

type fakeLua struct{}

func (fakeLua) Stats() lua.Stats {
	return lua.Stats{Scripts: 2, Dropped: 1, Runs: 9, Failures: 3}
}

type fakeMedia struct{}

func (fakeMedia) Stats() media.Stats {
	return media.Stats{Participants: 3, Channels: 1, AudioPackets: 100, VideoPackets: 40}
}

func gather(t *testing.T, m *Metrics) map[string]*dto.MetricFamily {
	t.Helper()
	families, err := m.Registry().Gather()
	if err != nil {
		t.Fatalf("Gather: %v", err)
	}
	result := make(map[string]*dto.MetricFamily, len(families))
	for _, family := range families {
		result[family.GetName()] = family
	}
	return result
}

func sampleValue(t *testing.T, families map[string]*dto.MetricFamily, name string) float64 {
	t.Helper()
	family, ok := families[name]
	if !ok || len(family.Metric) == 0 {
		t.Fatalf("metric %q missing", name)
	}
	metric := family.Metric[0]
	switch {
	case metric.Gauge != nil:
		return metric.Gauge.GetValue()
	case metric.Counter != nil:
		return metric.Counter.GetValue()
	default:
		t.Fatalf("metric %q has no value", name)
		return 0
	}
}

func TestNestCollector(t *testing.T) {
	m := New(Sources{
		Store:   fakeStore{},
		Gateway: fakeGateway{},
		Lua:     fakeLua{},
		Media:   fakeMedia{},
	}, "v-test", "1.0.0-rc.1")

	families := gather(t, m)
	cases := map[string]float64{
		"nest_messages":                      12,
		"nest_attachments":                   3,
		"nest_pending_file_deletions":        2,
		"nest_gateway_sessions":              4,
		"nest_gateway_online":                2,
		"nest_lua_scripts":                   2,
		"nest_lua_events_dropped_total":      1,
		"nest_lua_runs_total":                9,
		"nest_lua_failures_total":            3,
		"nest_voice_participants":            3,
		"nest_voice_channels":                1,
		"nest_voice_rtp_audio_packets_total": 100,
		"nest_voice_rtp_video_packets_total": 40,
	}
	for name, want := range cases {
		if got := sampleValue(t, families, name); got != want {
			t.Errorf("%s = %v, want %v", name, got, want)
		}
	}
	if _, ok := families["nest_build_info"]; !ok {
		t.Fatal("nest_build_info missing")
	}
}

func TestObserveHTTP(t *testing.T) {
	m := New(Sources{}, "v-test", "1.0.0-rc.1")
	m.ObserveHTTP("GET", "/api/v1/nest", 200, 0)
	families := gather(t, m)
	got := sampleValue(t, families, "nest_http_requests_total")
	if got != 1 {
		t.Fatalf("requests = %v", got)
	}
}
