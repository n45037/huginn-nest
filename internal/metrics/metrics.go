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

// Package metrics exposes Prometheus collectors for the nest.
package metrics

import (
	"bytes"
	"context"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/common/expfmt"

	"github.com/huginn/huginn-nest/internal/gateway"
	"github.com/huginn/huginn-nest/internal/lua"
	"github.com/huginn/huginn-nest/internal/media"
	"github.com/huginn/huginn-nest/internal/store"
)

// StoreSource supplies database counters.
type StoreSource interface {
	MetricsSnapshot(ctx context.Context) (store.MetricsSnapshot, error)
}

// GatewaySource supplies session counters.
type GatewaySource interface {
	Stats() gateway.Stats
}

// LuaSource supplies scripting counters.
type LuaSource interface {
	Stats() lua.Stats
}

// MediaSource supplies voice counters.
type MediaSource interface {
	Stats() media.Stats
}

// Sources are the live components scraped by the nest collector.
type Sources struct {
	Store   StoreSource
	Gateway GatewaySource
	Lua     LuaSource
	Media   MediaSource
}

// Metrics owns the Prometheus registry and HTTP observations.
type Metrics struct {
	registry     *prometheus.Registry
	sources      Sources
	httpRequests *prometheus.CounterVec
	httpDuration *prometheus.HistogramVec
	httpInFlight prometheus.Gauge
	scrapeErrors prometheus.Counter
}

// New builds a registry with Go/process collectors and nest metrics. version and
// specVersion label the build info series.
func New(sources Sources, version, specVersion string) *Metrics {
	m := &Metrics{
		registry: prometheus.NewRegistry(),
		sources:  sources,
		httpRequests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "nest_http_requests_total",
			Help: "Public HTTP requests by method, route, and status.",
		}, []string{"method", "route", "status"}),
		httpDuration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "nest_http_request_duration_seconds",
			Help:    "Public HTTP request latency by method and route.",
			Buckets: prometheus.DefBuckets,
		}, []string{"method", "route"}),
		httpInFlight: prometheus.NewGauge(prometheus.GaugeOpts{
			Name: "nest_http_in_flight_requests",
			Help: "Public HTTP requests currently being served.",
		}),
		scrapeErrors: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "nest_metrics_scrape_errors_total",
			Help: "Metric source reads that failed during a scrape.",
		}),
	}
	buildInfo := prometheus.NewGaugeVec(prometheus.GaugeOpts{
		Name: "nest_build_info",
		Help: "Nest build and pinned protocol version.",
	}, []string{"version", "spec_version"})
	buildInfo.WithLabelValues(version, specVersion).Set(1)

	m.registry.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
		m.httpRequests,
		m.httpDuration,
		m.httpInFlight,
		m.scrapeErrors,
		buildInfo,
		&nestCollector{metrics: m},
	)
	return m
}

// Registry returns the Prometheus gatherer.
func (m *Metrics) Registry() *prometheus.Registry {
	if m == nil {
		return prometheus.NewRegistry()
	}
	return m.registry
}

// ObserveHTTP records one completed public request.
func (m *Metrics) ObserveHTTP(method, route string, status int, duration time.Duration) {
	if m == nil {
		return
	}
	if route == "" {
		route = "unmatched"
	}
	m.httpRequests.WithLabelValues(method, route, strconv.Itoa(status)).Inc()
	m.httpDuration.WithLabelValues(method, route).Observe(duration.Seconds())
}

// InFlight increments or decrements the in-flight gauge.
func (m *Metrics) InFlight(delta float64) {
	if m == nil {
		return
	}
	m.httpInFlight.Add(delta)
}

// Handler serves the Prometheus text exposition.
func (m *Metrics) Handler() fiber.Handler {
	return func(c fiber.Ctx) error {
		families, err := m.Registry().Gather()
		if err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "metrics unavailable")
		}
		format := expfmt.NewFormat(expfmt.TypeTextPlain)
		var buffer bytes.Buffer
		encoder := expfmt.NewEncoder(&buffer, format)
		for _, family := range families {
			if err := encoder.Encode(family); err != nil {
				return fiber.NewError(fiber.StatusInternalServerError, "metrics unavailable")
			}
		}
		c.Set(fiber.HeaderContentType, string(format))
		c.Set(fiber.HeaderCacheControl, "no-store")
		return c.Send(buffer.Bytes())
	}
}

type nestCollector struct {
	metrics *Metrics
}

func (c *nestCollector) Describe(ch chan<- *prometheus.Desc) {
	for _, desc := range nestDescs {
		ch <- desc
	}
}

func (c *nestCollector) Collect(ch chan<- prometheus.Metric) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if source := c.metrics.sources.Store; source != nil {
		if snapshot, err := source.MetricsSnapshot(ctx); err == nil {
			ch <- prometheus.MustNewConstMetric(descMessages, prometheus.GaugeValue, float64(snapshot.Messages))
			ch <- prometheus.MustNewConstMetric(descAttachments, prometheus.GaugeValue, float64(snapshot.Attachments))
			ch <- prometheus.MustNewConstMetric(descPendingDeletions, prometheus.GaugeValue, float64(snapshot.PendingDeletions))
		} else {
			c.metrics.scrapeErrors.Inc()
		}
	}
	if source := c.metrics.sources.Gateway; source != nil {
		stats := source.Stats()
		ch <- prometheus.MustNewConstMetric(descGatewaySessions, prometheus.GaugeValue, float64(stats.Sessions))
		ch <- prometheus.MustNewConstMetric(descGatewayOnline, prometheus.GaugeValue, float64(stats.Online))
	}
	if source := c.metrics.sources.Lua; source != nil {
		stats := source.Stats()
		ch <- prometheus.MustNewConstMetric(descLuaScripts, prometheus.GaugeValue, float64(stats.Scripts))
		ch <- prometheus.MustNewConstMetric(descLuaDropped, prometheus.CounterValue, float64(stats.Dropped))
		ch <- prometheus.MustNewConstMetric(descLuaRuns, prometheus.CounterValue, float64(stats.Runs))
		ch <- prometheus.MustNewConstMetric(descLuaFailures, prometheus.CounterValue, float64(stats.Failures))
	}
	if source := c.metrics.sources.Media; source != nil {
		stats := source.Stats()
		ch <- prometheus.MustNewConstMetric(descVoiceParticipants, prometheus.GaugeValue, float64(stats.Participants))
		ch <- prometheus.MustNewConstMetric(descVoiceChannels, prometheus.GaugeValue, float64(stats.Channels))
		ch <- prometheus.MustNewConstMetric(descVoiceAudioPackets, prometheus.CounterValue, float64(stats.AudioPackets))
		ch <- prometheus.MustNewConstMetric(descVoiceVideoPackets, prometheus.CounterValue, float64(stats.VideoPackets))
	}
}

var (
	descMessages = prometheus.NewDesc(
		"nest_messages",
		"Messages currently stored in the nest.",
		nil, nil,
	)
	descAttachments = prometheus.NewDesc(
		"nest_attachments",
		"Attachment metadata rows currently stored.",
		nil, nil,
	)
	descPendingDeletions = prometheus.NewDesc(
		"nest_pending_file_deletions",
		"Attachment files waiting for the cleanup worker.",
		nil, nil,
	)
	descGatewaySessions = prometheus.NewDesc(
		"nest_gateway_sessions",
		"Active gateway sessions.",
		nil, nil,
	)
	descGatewayOnline = prometheus.NewDesc(
		"nest_gateway_online",
		"Online gateway users.",
		nil, nil,
	)
	descLuaScripts = prometheus.NewDesc(
		"nest_lua_scripts",
		"Enabled Lua scripts loaded by the runtime.",
		nil, nil,
	)
	descLuaDropped = prometheus.NewDesc(
		"nest_lua_events_dropped_total",
		"Lua events dropped because the queue was full.",
		nil, nil,
	)
	descLuaRuns = prometheus.NewDesc(
		"nest_lua_runs_total",
		"Sandbox hook invocations.",
		nil, nil,
	)
	descLuaFailures = prometheus.NewDesc(
		"nest_lua_failures_total",
		"Sandbox invocations that returned an error or limit failure.",
		nil, nil,
	)
	descVoiceParticipants = prometheus.NewDesc(
		"nest_voice_participants",
		"Active voice participants.",
		nil, nil,
	)
	descVoiceChannels = prometheus.NewDesc(
		"nest_voice_channels",
		"Voice channels with at least one participant.",
		nil, nil,
	)
	descVoiceAudioPackets = prometheus.NewDesc(
		"nest_voice_rtp_audio_packets_total",
		"Audio RTP packets forwarded to subscribers.",
		nil, nil,
	)
	descVoiceVideoPackets = prometheus.NewDesc(
		"nest_voice_rtp_video_packets_total",
		"Video RTP packets forwarded to subscribers.",
		nil, nil,
	)
	nestDescs = []*prometheus.Desc{
		descMessages, descAttachments, descPendingDeletions,
		descGatewaySessions, descGatewayOnline,
		descLuaScripts, descLuaDropped, descLuaRuns, descLuaFailures,
		descVoiceParticipants, descVoiceChannels, descVoiceAudioPackets, descVoiceVideoPackets,
	}
)
