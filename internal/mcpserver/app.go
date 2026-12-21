// Package mcpserver wires the Mattermost client and policy guardrails into an
// MCP server.
package mcpserver

import (
	"context"
	"io"
	"log/slog"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nizarcan/mattermost-mcp/internal/config"
	"github.com/nizarcan/mattermost-mcp/internal/mm"
	"github.com/nizarcan/mattermost-mcp/internal/policy"
)

type toolClass int

const (
	readTool toolClass = iota
	writeTool
	destructiveTool
)

type toolSpec struct {
	Name        string
	Title       string
	Description string
	Class       toolClass
	Idempotent  bool
	// ReadOnlyOverride, when non-nil, overrides annotateReadOnly (used by
	// download_file, which writes only a local file but no Mattermost state).
	ReadOnlyOverride *bool
}

// App holds the shared runtime for the MCP server.
type App struct {
	Cfg     *config.Config
	Client  *mm.Client
	Guard   *policy.Guard
	Logger  *slog.Logger
	Version string
}

// NewApp builds the Mattermost client and guard from resolved configuration.
func NewApp(cfg *config.Config, logger *slog.Logger, version string) (*App, error) {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	allow, err := policy.ParseAllowlist(cfg.AllowlistRaw, cfg.TeamAllowlist, cfg.ChannelAllowlist)
	if err != nil {
		return nil, err
	}
	client, err := mm.NewClient(mm.Options{
		BaseURL:      cfg.ServerURL,
		AuthMode:     cfg.AuthMode,
		Token:        cfg.Token,
		Username:     cfg.Username,
		Password:     cfg.Password,
		MFAToken:     cfg.MFAToken,
		Cookie:       cfg.Cookie,
		CSRF:         cfg.CSRF,
		UserID:       cfg.UserID,
		Timeout:      cfg.Timeout,
		MaxRetries:   cfg.MaxRetries,
		VerifySSL:    cfg.VerifySSL,
		ExtraCACerts: cfg.ExtraCACerts,
		CacheTTL:     cfg.CacheTTL,
		Logger:       logger,
		UserAgent:    "mattermost-mcp/" + version,
	})
	if err != nil {
		return nil, err
	}
	guard := policy.NewGuard(client, policy.Options{
		Allowlist:          allow,
		WriteEnabled:       cfg.WriteEnabled,
		DestructiveEnabled: cfg.DestructiveEnabled,
		ShowEmails:         cfg.ShowEmails,
		MaxMessageLen:      cfg.MaxMessageLen,
		WriteLimit:         cfg.WriteLimit,
		WriteWindow:        cfg.WriteWindow,
	})
	return &App{Cfg: cfg, Client: client, Guard: guard, Logger: logger, Version: version}, nil
}

func (a *App) visible(class toolClass) bool {
	switch class {
	case readTool:
		return true
	case writeTool:
		return a.Cfg.WriteEnabled
	case destructiveTool:
		return a.Cfg.WriteEnabled && a.Cfg.DestructiveEnabled
	default:
		return false
	}
}

func annotationsFor(spec toolSpec) *mcp.ToolAnnotations {
	ro := spec.Class == readTool
	if spec.ReadOnlyOverride != nil {
		ro = *spec.ReadOnlyOverride
	}
	destructive := spec.Class == destructiveTool
	openWorld := true
	return &mcp.ToolAnnotations{
		Title:           spec.Title,
		ReadOnlyHint:    ro,
		DestructiveHint: &destructive,
		IdempotentHint:  spec.Idempotent,
		OpenWorldHint:   &openWorld,
	}
}

type handlerFn[In any] func(context.Context, In) (any, error)

func addTool[In any](a *App, srv *mcp.Server, spec toolSpec, fn handlerFn[In]) {
	if !a.visible(spec.Class) {
		return
	}
	mcp.AddTool(srv, &mcp.Tool{
		Name:        spec.Name,
		Title:       spec.Title,
		Description: spec.Description,
		Annotations: annotationsFor(spec),
	}, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, any, error) {
		out, err := fn(ctx, in)
		if err != nil {
			return nil, nil, err
		}
		if out == nil {
			out = map[string]any{"ok": true}
		}
		return nil, out, nil
	})
}

func addRead[In any](a *App, srv *mcp.Server, spec toolSpec, fn handlerFn[In]) {
	spec.Class = readTool
	addTool(a, srv, spec, fn)
}

func addWrite[In any](a *App, srv *mcp.Server, spec toolSpec, fn handlerFn[In]) {
	spec.Class = writeTool
	addTool(a, srv, spec, fn)
}

func addDestructive[In any](a *App, srv *mcp.Server, spec toolSpec, fn handlerFn[In]) {
	spec.Class = destructiveTool
	addTool(a, srv, spec, fn)
}

// NewServer creates a fresh MCP server with the tools allowed by the current
// guardrail configuration. Read tools are always registered; write tools only
// when writes are enabled; destructive tools only when writes and destructive
// operations are both enabled.
func (a *App) NewServer() *mcp.Server {
	srv := mcp.NewServer(&mcp.Implementation{
		Name:        "mattermost-mcp",
		Title:       "Mattermost MCP",
		Description: "Standalone Mattermost MCP server with read-only defaults and layered guardrails",
		Version:     a.Version,
	}, &mcp.ServerOptions{
		Instructions: a.instructions(),
		Logger:       a.Logger,
	})
	a.registerMe(srv)
	a.registerTeams(srv)
	a.registerChannels(srv)
	a.registerMessages(srv)
	a.registerUsers(srv)
	a.registerFiles(srv)
	a.registerBookmarks(srv)
	return srv
}

func (a *App) instructions() string {
	mode := "READ-ONLY (mutating tools are not registered)"
	if a.Cfg.WriteEnabled {
		if a.Cfg.DestructiveEnabled {
			mode = "READ-WRITE with destructive tools enabled (confirm: true required)"
		} else {
			mode = "READ-WRITE (non-destructive tools only)"
		}
	}
	scope := "unrestricted"
	if a.Guard.Allowlist().Restricted() {
		scope = "restricted by allowlist"
	}
	return "Mattermost MCP server for " + a.Cfg.ServerURL + ". Mode: " + mode + "; access scope: " + scope + ". " +
		"Channels accept channel_id or channel_name (+ team_id/team_name; default team may be configured); teams accept team_id or team_name; users accept user_id or username. " +
		"Mutating tools are rate limited and messages mentioning @all/@channel/@here are refused. User emails are hidden unless configured."
}
