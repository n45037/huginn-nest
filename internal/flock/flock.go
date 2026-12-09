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

// Package flock implements the nest side of the signed flock directory
// contract. It discovers a flock through its well-known document, obtains a
// single-use challenge, signs the canonical bytes with the nest identity key,
// and submits register, update, delete, and status requests.
package flock

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	canonicalPrefix = "huginn-flock-v1"
	maxDocumentSize = 1 << 20
	defaultTimeout  = 10 * time.Second
	timestampLayout = "2006-01-02T15:04:05.000Z"
)

// Signer is the nest identity key surface required by the flock contract.
type Signer interface {
	Sign([]byte) []byte
	PublicKeyBase64() string
}

// Config configures a flock client.
type Config struct {
	NestID     string
	PublicURL  string
	Signer     Signer
	HTTPClient *http.Client
	AllowHTTP  bool
	Now        func() time.Time
}

// Service performs signed flock actions for one nest.
type Service struct {
	nestID    string
	publicURL string
	signer    Signer
	http      *http.Client
	allowHTTP bool
	now       func() time.Time
}

// Result is the public, JSON-friendly outcome of a directory action.
type Result struct {
	FlockURL string   `json:"flock_url"`
	Action   string   `json:"action"`
	Found    bool     `json:"found"`
	Listing  *Listing `json:"listing,omitempty"`
}

// Listing is the subset of a public flock listing shown by the operator page.
type Listing struct {
	NestID     string `json:"nest_id"`
	URL        string `json:"url"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	VerifiedAt string `json:"verified_at"`
	LastSeenAt string `json:"last_seen_at"`
}

// APIError is a non-2xx flock response.
type APIError struct {
	Status  int
	Code    string
	Message string
	Details any
}

func (e *APIError) Error() string {
	if e == nil {
		return "flock request failed"
	}
	if e.Code == "" {
		return fmt.Sprintf("flock returned status %d", e.Status)
	}
	return fmt.Sprintf("flock returned %d %s: %s", e.Status, e.Code, e.Message)
}

// New validates the nest identity inputs and builds a client.
func New(cfg Config) (*Service, error) {
	if strings.TrimSpace(cfg.NestID) == "" {
		return nil, errors.New("flock: nest id is required")
	}
	if strings.TrimSpace(cfg.PublicURL) == "" {
		return nil, errors.New("flock: public URL is required")
	}
	if cfg.Signer == nil {
		return nil, errors.New("flock: signer is required")
	}
	client := cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultTimeout}
	}
	now := cfg.Now
	if now == nil {
		now = time.Now
	}
	return &Service{
		nestID:    cfg.NestID,
		publicURL: strings.TrimRight(cfg.PublicURL, "/"),
		signer:    cfg.Signer,
		http:      client,
		allowHTTP: cfg.AllowHTTP,
		now:       now,
	}, nil
}

// Register submits a signed registration. A listing that already exists
// returns 409 conflict; use Update for that case.
func (s *Service) Register(ctx context.Context, flockURL string) (Result, error) {
	return s.mutate(ctx, flockURL, "register")
}

// Update replaces an existing signed listing.
func (s *Service) Update(ctx context.Context, flockURL string) (Result, error) {
	return s.mutate(ctx, flockURL, "update")
}

// Delete removes an existing signed listing.
func (s *Service) Delete(ctx context.Context, flockURL string) (Result, error) {
	return s.mutate(ctx, flockURL, "delete")
}

// Status fetches the public listing for this nest. A 404 means the nest is not
// currently listed; it is not an error.
func (s *Service) Status(ctx context.Context, flockURL string) (Result, error) {
	base, err := s.resolve(ctx, flockURL)
	if err != nil {
		return Result{}, err
	}
	target := joinURL(base, "nests", s.nestID)
	var listing Listing
	status, err := s.doJSON(ctx, http.MethodGet, target, nil, &listing)
	if err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
			return Result{FlockURL: flockURL, Action: "status", Found: false}, nil
		}
		return Result{}, err
	}
	if status != http.StatusOK {
		return Result{}, fmt.Errorf("flock: unexpected status %d", status)
	}
	return Result{FlockURL: flockURL, Action: "status", Found: true, Listing: &listing}, nil
}

func (s *Service) mutate(ctx context.Context, flockURL, action string) (Result, error) {
	base, err := s.resolve(ctx, flockURL)
	if err != nil {
		return Result{}, err
	}
	challenge, err := s.challenge(ctx, base, action)
	if err != nil {
		return Result{}, err
	}
	timestamp := s.now().UTC().Format(timestampLayout)
	canonical := strings.Join([]string{
		canonicalPrefix,
		action,
		s.nestID,
		s.publicURL,
		challenge.Challenge,
		timestamp,
	}, "\n")
	signature := s.signer.Sign([]byte(canonical))
	body := signedAction{
		NestID:    s.nestID,
		Action:    action,
		URL:       s.publicURL,
		PublicKey: s.signer.PublicKeyBase64(),
		Challenge: challenge.Challenge,
		Timestamp: timestamp,
		Signature: base64.RawURLEncoding.EncodeToString(signature),
	}
	method := http.MethodPost
	target := joinURL(base, "nests")
	switch action {
	case "update":
		method = http.MethodPut
		target = joinURL(base, "nests", s.nestID)
	case "delete":
		method = http.MethodDelete
		target = joinURL(base, "nests", s.nestID)
	}
	status, err := s.doJSON(ctx, method, target, body, nil)
	if err != nil {
		return Result{}, err
	}
	if status != http.StatusCreated && status != http.StatusOK && status != http.StatusNoContent {
		return Result{}, fmt.Errorf("flock: unexpected status %d", status)
	}
	result := Result{FlockURL: flockURL, Action: action, Found: action != "delete"}
	if action == "delete" {
		return result, nil
	}
	// Registration and update both return the listing. The operator page only
	// needs a follow-up status read, which keeps this shape stable.
	if listed, lookupErr := s.Status(ctx, flockURL); lookupErr == nil {
		result.Found = listed.Found
		result.Listing = listed.Listing
	}
	return result, nil
}

type challengeRequest struct {
	NestID string `json:"nest_id"`
	Action string `json:"action"`
	URL    string `json:"url"`
}

type challengeResponse struct {
	NestID    string `json:"nest_id"`
	Action    string `json:"action"`
	URL       string `json:"url"`
	Challenge string `json:"challenge"`
	ExpiresAt string `json:"expires_at"`
}

type signedAction struct {
	NestID    string `json:"nest_id"`
	Action    string `json:"action"`
	URL       string `json:"url"`
	PublicKey string `json:"public_key"`
	Challenge string `json:"challenge"`
	Timestamp string `json:"timestamp"`
	Signature string `json:"signature"`
}

func (s *Service) challenge(ctx context.Context, base *url.URL, action string) (challengeResponse, error) {
	var response challengeResponse
	status, err := s.doJSON(ctx, http.MethodPost, joinURL(base, "challenges"), challengeRequest{
		NestID: s.nestID,
		Action: action,
		URL:    s.publicURL,
	}, &response)
	if err != nil {
		return challengeResponse{}, err
	}
	if status != http.StatusCreated && status != http.StatusOK {
		return challengeResponse{}, fmt.Errorf("flock: challenge returned status %d", status)
	}
	if response.Challenge == "" {
		return challengeResponse{}, errors.New("flock: challenge response is missing the challenge")
	}
	return response, nil
}

func (s *Service) resolve(ctx context.Context, raw string) (*url.URL, error) {
	flockURL, err := parseFlockURL(raw, s.allowHTTP)
	if err != nil {
		return nil, err
	}
	wellKnown := *flockURL
	wellKnown.Path = strings.TrimRight(wellKnown.Path, "/") + "/.well-known/huginn-flock.json"
	var document struct {
		SpecVersion string `json:"spec_version"`
		API         struct {
			Versions []string `json:"versions"`
			BaseURL  string   `json:"base_url"`
		} `json:"api"`
	}
	status, err := s.doJSON(ctx, http.MethodGet, wellKnown.String(), nil, &document)
	if err != nil {
		return nil, fmt.Errorf("flock well-known: %w", err)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("flock well-known returned status %d", status)
	}
	if document.SpecVersion == "" || len(document.API.Versions) == 0 {
		return nil, errors.New("flock well-known is missing version metadata")
	}
	if !containsString(document.API.Versions, APIVersion) {
		return nil, fmt.Errorf("flock does not advertise API %s", APIVersion)
	}
	base, err := parseFlockURL(document.API.BaseURL, s.allowHTTP)
	if err != nil {
		return nil, fmt.Errorf("flock api base_url: %w", err)
	}
	if base.Scheme != flockURL.Scheme || !strings.EqualFold(base.Host, flockURL.Host) {
		return nil, errors.New("flock api base_url must use the flock origin")
	}
	return base, nil
}

// APIVersion is the REST path version this client speaks.
const APIVersion = "v1"

func parseFlockURL(raw string, allowHTTP bool) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("flock URL is required")
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("flock URL is invalid: %w", err)
	}
	if parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, errors.New("flock URL must not contain userinfo, query, or fragment")
	}
	parsed.Path = strings.TrimRight(parsed.Path, "/")
	switch parsed.Scheme {
	case "https":
	case "http":
		if !allowHTTP {
			return nil, errors.New("flock URL must use HTTPS")
		}
		if !isLoopbackHost(parsed.Hostname()) {
			return nil, errors.New("plain HTTP is allowed only for a loopback flock")
		}
	default:
		return nil, errors.New("flock URL must use HTTPS")
	}
	if parsed.Host == "" {
		return nil, errors.New("flock URL must include a host")
	}
	return parsed, nil
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func joinURL(base *url.URL, parts ...string) string {
	copied := *base
	copied.Path = strings.TrimRight(copied.Path, "/") + "/" + strings.Join(parts, "/")
	return copied.String()
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func (s *Service) doJSON(ctx context.Context, method, target string, body, out any) (int, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, fmt.Errorf("encode flock request: %w", err)
		}
		reader = bytes.NewReader(raw)
	}
	request, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return 0, fmt.Errorf("build flock request: %w", err)
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	request.Header.Set("Accept", "application/json")
	response, err := s.http.Do(request)
	if err != nil {
		return 0, fmt.Errorf("flock request failed: %w", err)
	}
	defer func() {
		_ = response.Body.Close()
	}()
	raw, err := io.ReadAll(io.LimitReader(response.Body, maxDocumentSize+1))
	if err != nil {
		return response.StatusCode, fmt.Errorf("read flock response: %w", err)
	}
	if len(raw) > maxDocumentSize {
		return response.StatusCode, errors.New("flock response is too large")
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		var envelope struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
				Details any    `json:"details"`
			} `json:"error"`
		}
		if json.Unmarshal(raw, &envelope) == nil && envelope.Error.Code != "" {
			return response.StatusCode, &APIError{
				Status:  response.StatusCode,
				Code:    envelope.Error.Code,
				Message: envelope.Error.Message,
				Details: envelope.Error.Details,
			}
		}
		return response.StatusCode, &APIError{Status: response.StatusCode}
	}
	if out != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return response.StatusCode, fmt.Errorf("decode flock response: %w", err)
		}
	}
	return response.StatusCode, nil
}
