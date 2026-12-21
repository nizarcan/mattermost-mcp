package mcpserver

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (a *App) registerMe(srv *mcp.Server) {
	addRead(a, srv, toolSpec{
		Name:        "get_me",
		Title:       "Get current user and server mode",
		Description: "Return the authenticated Mattermost user, server URL, auth mode, write/destructive state, and your teams (best effort).",
		Idempotent:  true,
	}, a.toolGetMe)
	addRead(a, srv, toolSpec{
		Name:        "get_server_info",
		Title:       "Get Mattermost server info",
		Description: "Return the configured Mattermost server URL, /api/v4/system/ping result, and server version when available.",
		Idempotent:  true,
	}, a.toolGetServerInfo)
}

func (a *App) toolGetMe(ctx context.Context, _ EmptyArgs) (any, error) {
	me, err := a.resolveMe(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"server_url":           a.Cfg.ServerURL,
		"auth_mode":            a.Cfg.AuthMode,
		"write_enabled":        a.Cfg.WriteEnabled,
		"destructive_enabled":  a.Cfg.DestructiveEnabled,
		"read_only":            !a.Cfg.WriteEnabled,
		"show_emails":          a.Guard.ShowEmails(),
		"allowlist_restricted": a.Guard.Allowlist().Restricted(),
		"user":                 a.Guard.UserView(me),
	}
	if a.Cfg.DefaultTeamID != "" {
		out["default_team_id"] = a.Cfg.DefaultTeamID
	}
	teams, err := a.Client.GetMyTeams(ctx)
	if err != nil {
		out["teams"] = []any{}
		out["teams_error"] = err.Error()
	} else {
		list := make([]map[string]any, 0, len(teams))
		for i := range teams {
			if err := a.Guard.CheckTeam(ctx, &teams[i]); err != nil {
				continue
			}
			list = append(list, map[string]any{
				"id":           teams[i].ID,
				"name":         teams[i].Name,
				"display_name": teams[i].DisplayName,
			})
		}
		out["teams"] = list
	}
	return out, nil
}

func (a *App) toolGetServerInfo(ctx context.Context, _ EmptyArgs) (any, error) {
	ping, err := a.Client.Ping(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string]any{
		"server_url":          a.Cfg.ServerURL,
		"ping":                ping,
		"auth_mode":           a.Cfg.AuthMode,
		"write_enabled":       a.Cfg.WriteEnabled,
		"destructive_enabled": a.Cfg.DestructiveEnabled,
		"mcp_server_version":  a.Version,
	}
	if cc, err := a.Client.ClientConfig(ctx); err == nil && cc != nil {
		if cc.Version != "" {
			out["server_version"] = cc.Version
		}
		if cc.BuildNumber != "" {
			out["build_number"] = cc.BuildNumber
		}
		if cc.BuildHash != "" {
			out["build_hash"] = cc.BuildHash
		}
		if cc.SiteURL != "" {
			out["site_url"] = cc.SiteURL
		}
	}
	return out, nil
}
