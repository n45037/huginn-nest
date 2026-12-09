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

package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"sync"
	"text/tabwriter"
	"time"

	"github.com/huginn/huginn-nest/internal/domain"
	"github.com/huginn/huginn-nest/internal/gateway"
	nesthttp "github.com/huginn/huginn-nest/internal/http"
	"github.com/huginn/huginn-nest/internal/id"
	luart "github.com/huginn/huginn-nest/internal/lua"
	"github.com/huginn/huginn-nest/internal/permissions"
	"github.com/huginn/huginn-nest/internal/protocol"
	"github.com/huginn/huginn-nest/internal/retention"
	"github.com/huginn/huginn-nest/internal/store"
)

const luaUsage = `usage:
  nest lua add --name <name> --file <path> [--capabilities messages.read,messages.send]
      [--owner usr_...] [--enable]
  nest lua list
  nest lua enable <name|id>
  nest lua disable <name|id>
  nest lua logs [--limit 50] <name|id>
  nest lua remove <name|id>`

const scriptSendLimitPerMinute = 60

func luaCommand(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, luaUsage)
		return 2
	}
	switch args[0] {
	case "add":
		return luaAdd(args[1:])
	case "list":
		return luaList(args[1:])
	case "enable":
		return luaSetEnabled(args[1:], true)
	case "disable":
		return luaSetEnabled(args[1:], false)
	case "logs":
		return luaLogs(args[1:])
	case "remove":
		return luaRemove(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "nest lua: unknown command %q\n%s\n", args[0], luaUsage)
		return 2
	}
}

func luaAdd(args []string) int {
	fs := flag.NewFlagSet("nest lua add", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	name := fs.String("name", "", "unique script name")
	path := fs.String("file", "", "path to the Lua source file")
	capabilities := fs.String("capabilities", "", "comma-separated capability manifest")
	owner := fs.String("owner", "", "owner user ID; defaults to the first nest owner")
	enable := fs.Bool("enable", false, "enable the script immediately")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "nest lua add: unexpected arguments: %v\n", fs.Args())
		return 2
	}
	if strings.TrimSpace(*name) == "" || strings.TrimSpace(*path) == "" {
		fmt.Fprintln(os.Stderr, "nest lua add: --name and --file are required")
		return 2
	}
	if err := luart.ValidateName(*name); err != nil {
		fmt.Fprintf(os.Stderr, "nest lua add: invalid name: %v\n", err)
		return 2
	}

	sourceBytes, err := os.ReadFile(*path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest lua add: read source: %v\n", err)
		return 1
	}
	source := string(sourceBytes)
	if err := luart.ValidateSource(source); err != nil {
		fmt.Fprintf(os.Stderr, "nest lua add: %v\n", err)
		return 2
	}
	manifest, err := luart.NormalizeCapabilities(strings.Split(*capabilities, ","))
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest lua add: %v\n", err)
		return 2
	}
	capabilityJSON, err := luart.MarshalCapabilities(manifest)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest lua add: %v\n", err)
		return 1
	}

	cfg, code := loadCLIConfig()
	if code != 0 {
		return code
	}
	validationConfig := luart.DefaultConfig()
	validationConfig.Enabled = true
	validationConfig.Timeout = time.Duration(cfg.Lua.TimeoutMS) * time.Millisecond
	validationConfig.MemoryMB = cfg.Lua.MemoryMB
	executable, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest lua add: resolve executable: %v\n", err)
		return 1
	}
	runner := luart.NewRunner(executable, "lua-worker")
	validation, err := luart.ValidateSourceScript(context.Background(), validationConfig, runner, *name, source, manifest)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest lua add: script rejected: %v\n", err)
		return 1
	}

	st, code := openCLIStore(cfg)
	if code != 0 {
		return code
	}
	defer closeCLIStore(st)
	ctx := context.Background()

	count, err := st.CountLuaScripts(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest lua add: %v\n", err)
		return 1
	}
	if count >= int64(luart.MaxScripts) {
		fmt.Fprintf(os.Stderr, "nest lua add: maximum of %d scripts reached\n", luart.MaxScripts)
		return 1
	}

	var ownerUser store.User
	if strings.TrimSpace(*owner) != "" {
		ownerUser, err = st.UserByID(ctx, strings.TrimSpace(*owner))
	} else {
		ownerUser, err = st.FirstOwner(ctx)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest lua add: owner: %v\n", err)
		return 1
	}

	scriptID, err := id.New("scr")
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest lua add: %v\n", err)
		return 1
	}
	now := time.Now().UTC().Truncate(time.Millisecond)
	script := store.LuaScript{
		ID:           scriptID,
		Name:         *name,
		Source:       source,
		Capabilities: capabilityJSON,
		Enabled:      *enable,
		OwnerID:      ownerUser.ID,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if _, err := st.CreateLuaScript(ctx, script); err != nil {
		fmt.Fprintf(os.Stderr, "nest lua add: %v\n", err)
		return 1
	}

	fmt.Printf("id %s\n", script.ID)
	fmt.Printf("name %s\n", script.Name)
	fmt.Printf("enabled %t\n", script.Enabled)
	fmt.Printf("owner %s\n", script.OwnerID)
	fmt.Printf("capabilities %s\n", strings.Join(manifest, ","))
	fmt.Printf("hooks %s\n", strings.Join(validation.Hooks, ","))
	fmt.Printf("commands %s\n", strings.Join(validation.Commands, ","))
	if !script.Enabled {
		fmt.Fprintln(os.Stderr, "nest lua add: script is disabled; enable it with `nest lua enable "+script.Name+"`")
	}
	return 0
}

func luaList(args []string) int {
	fs := flag.NewFlagSet("nest lua list", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "nest lua list: unexpected arguments: %v\n", fs.Args())
		return 2
	}

	cfg, code := loadCLIConfig()
	if code != 0 {
		return code
	}
	st, code := openCLIStore(cfg)
	if code != 0 {
		return code
	}
	defer closeCLIStore(st)

	scripts, err := st.ListLuaScripts(context.Background())
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest lua list: %v\n", err)
		return 1
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "ID\tNAME\tENABLED\tCAPABILITIES\tOWNER\tUPDATED")
	for _, script := range scripts {
		_, _ = fmt.Fprintf(w, "%s\t%s\t%t\t%s\t%s\t%s\n",
			script.ID,
			script.Name,
			script.Enabled,
			script.Capabilities,
			script.OwnerID,
			protocol.FormatTimestamp(script.UpdatedAt),
		)
	}
	if err := w.Flush(); err != nil {
		fmt.Fprintf(os.Stderr, "nest lua list: %v\n", err)
		return 1
	}
	return 0
}

func luaSetEnabled(args []string, enabled bool) int {
	action := "enable"
	if !enabled {
		action = "disable"
	}
	if len(args) != 1 {
		fmt.Fprintf(os.Stderr, "nest lua %s: exactly one script name or ID is required\n", action)
		return 2
	}
	cfg, code := loadCLIConfig()
	if code != 0 {
		return code
	}
	st, code := openCLIStore(cfg)
	if code != 0 {
		return code
	}
	defer closeCLIStore(st)

	script, err := resolveLuaScript(context.Background(), st, args[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest lua %s: %v\n", action, err)
		return 1
	}
	if err := st.SetLuaScriptEnabled(context.Background(), script.ID, enabled, time.Now().UTC().Truncate(time.Millisecond)); err != nil {
		fmt.Fprintf(os.Stderr, "nest lua %s: %v\n", action, err)
		return 1
	}
	fmt.Printf("name %s\nenabled %t\n", script.Name, enabled)
	return 0
}

func luaLogs(args []string) int {
	ref := ""
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		ref = args[0]
		args = args[1:]
	}
	fs := flag.NewFlagSet("nest lua logs", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	limit := fs.Int("limit", 50, "maximum log lines, 1-1000")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if ref == "" && fs.NArg() == 1 {
		ref = fs.Arg(0)
	} else if fs.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "nest lua logs: unexpected arguments: %v\n", fs.Args())
		return 2
	}
	if ref == "" {
		fmt.Fprintln(os.Stderr, "nest lua logs: exactly one script name or ID is required")
		return 2
	}
	if *limit < 1 || *limit > 1000 {
		fmt.Fprintln(os.Stderr, "nest lua logs: --limit must be between 1 and 1000")
		return 2
	}

	cfg, code := loadCLIConfig()
	if code != 0 {
		return code
	}
	st, code := openCLIStore(cfg)
	if code != 0 {
		return code
	}
	defer closeCLIStore(st)

	ctx := context.Background()
	script, err := resolveLuaScript(ctx, st, ref)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest lua logs: %v\n", err)
		return 1
	}
	logs, err := st.ListLuaLogs(ctx, script.ID, *limit)
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest lua logs: %v\n", err)
		return 1
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	_, _ = fmt.Fprintln(w, "TIME\tLEVEL\tMESSAGE")
	for _, entry := range logs {
		message := strings.ReplaceAll(entry.Message, "\n", " ")
		_, _ = fmt.Fprintf(w, "%s\t%s\t%s\n",
			protocol.FormatTimestamp(entry.CreatedAt),
			entry.Level,
			message,
		)
	}
	if err := w.Flush(); err != nil {
		fmt.Fprintf(os.Stderr, "nest lua logs: %v\n", err)
		return 1
	}
	return 0
}

func luaRemove(args []string) int {
	if len(args) != 1 {
		fmt.Fprintln(os.Stderr, "nest lua remove: exactly one script name or ID is required")
		return 2
	}
	cfg, code := loadCLIConfig()
	if code != 0 {
		return code
	}
	st, code := openCLIStore(cfg)
	if code != 0 {
		return code
	}
	defer closeCLIStore(st)

	ctx := context.Background()
	script, err := resolveLuaScript(ctx, st, args[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "nest lua remove: %v\n", err)
		return 1
	}
	if err := st.DeleteLuaScript(ctx, script.ID); err != nil {
		fmt.Fprintf(os.Stderr, "nest lua remove: %v\n", err)
		return 1
	}
	fmt.Printf("removed %s (%s)\n", script.Name, script.ID)
	return 0
}

func resolveLuaScript(ctx context.Context, st *store.Store, ref string) (store.LuaScript, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return store.LuaScript{}, errors.New("script reference must not be empty")
	}
	if strings.HasPrefix(ref, "scr_") {
		return st.LuaScriptByID(ctx, ref)
	}
	return st.LuaScriptByName(ctx, ref)
}

// luaHost performs script side effects against the nest. Every call re-checks
// the script owner's live account state and permissions.
type luaHost struct {
	community   *domain.Community
	members     *domain.Members
	users       *store.Store
	permissions *permissions.Resolver
	gateway     *gateway.Hub
	retention   *retention.Worker
	sends       *scriptSendLimiter
}

func newLuaHost(
	community *domain.Community,
	members *domain.Members,
	users *store.Store,
	permissionResolver *permissions.Resolver,
	hub *gateway.Hub,
	retentionWorker *retention.Worker,
) *luaHost {
	return &luaHost{
		community:   community,
		members:     members,
		users:       users,
		permissions: permissionResolver,
		gateway:     hub,
		retention:   retentionWorker,
		sends:       &scriptSendLimiter{windows: map[string]sendWindow{}},
	}
}

func (h *luaHost) SendMessage(ctx context.Context, script luart.Script, channelID, content string, replyTo *string) (string, error) {
	user, err := h.users.UserByID(ctx, script.OwnerID)
	if err != nil {
		return "", fmt.Errorf("script owner unavailable: %w", err)
	}
	if user.Banned(time.Now().UTC()) {
		return "", errors.New("script owner is banned")
	}
	allowed, err := h.permissions.Has(ctx, user.ID, user.IsOwner, channelID, permissions.SendMessages)
	if err != nil {
		return "", fmt.Errorf("resolve permissions: %w", err)
	}
	if !allowed {
		return "", errors.New("script owner lacks SEND_MESSAGES")
	}
	if !h.sends.allow(script.ID) {
		return "", errors.New("script message rate limit exceeded")
	}
	nonce, err := id.New("lua")
	if err != nil {
		return "", err
	}
	message, _, err := h.community.CreateMessage(ctx, channelID, domain.CreateMessageInput{
		Content: content,
		Nonce:   nonce,
		ReplyTo: replyTo,
	}, user, false)
	if err != nil {
		return "", err
	}
	if h.retention != nil {
		h.retention.Notify()
	}
	if h.gateway != nil {
		if err := h.gateway.PublishChannel(channelID, "message.create", nesthttp.MessagePayload(message)); err != nil {
			return message.ID, nil
		}
	}
	return message.ID, nil
}

func (h *luaHost) GetMember(ctx context.Context, userID string) (any, error) {
	member, err := h.members.Get(ctx, userID)
	if err != nil {
		return nil, err
	}
	return nesthttp.MemberPayload(member), nil
}

func (h *luaHost) CanViewChannel(ctx context.Context, script luart.Script, channelID string) (bool, error) {
	user, err := h.users.UserByID(ctx, script.OwnerID)
	if err != nil {
		return false, err
	}
	if user.Banned(time.Now().UTC()) {
		return false, nil
	}
	return h.permissions.CanViewChannel(ctx, user.ID, user.IsOwner, channelID)
}

type sendWindow struct {
	count int
	reset time.Time
}

type scriptSendLimiter struct {
	mu      sync.Mutex
	windows map[string]sendWindow
}

func (l *scriptSendLimiter) allow(scriptID string) bool {
	now := time.Now().UTC()
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.windows) > 1000 {
		for key, window := range l.windows {
			if !now.Before(window.reset) {
				delete(l.windows, key)
			}
		}
	}
	window, ok := l.windows[scriptID]
	if !ok || !now.Before(window.reset) {
		window = sendWindow{reset: now.Add(time.Minute)}
	}
	if window.count >= scriptSendLimitPerMinute {
		return false
	}
	window.count++
	l.windows[scriptID] = window
	return true
}

// voiceEventPublisher forwards voice events to the gateway and to Lua hooks.
type voiceEventPublisher struct {
	hub     *gateway.Hub
	runtime *luart.Runtime
}

func (p voiceEventPublisher) PublishChannel(channelID, event string, data any) error {
	if p.runtime != nil && event == "voice.state" {
		p.runtime.NotifyVoice(channelID, data)
	}
	if p.hub == nil {
		return nil
	}
	return p.hub.PublishChannel(channelID, event, data)
}
