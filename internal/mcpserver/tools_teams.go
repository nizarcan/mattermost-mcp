package mcpserver

import (
	"context"
	"fmt"
	"sort"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func (a *App) registerTeams(srv *mcp.Server) {
	addRead(a, srv, toolSpec{
		Name:        "list_teams",
		Title:       "List my teams",
		Description: "List teams you are a member of (filtered by the allowlist). Accepts limit and offset (default limit 50, max 200).",
		Idempotent:  true,
	}, a.toolListTeams)
	addRead(a, srv, toolSpec{
		Name:        "get_team",
		Title:       "Get team",
		Description: "Get a team by team_id or team_name (slug).",
		Idempotent:  true,
	}, a.toolGetTeam)
	addRead(a, srv, toolSpec{
		Name:        "get_team_members",
		Title:       "Get team members",
		Description: "List members of a team by team_id or team_name, with page/limit (default limit 50, max 200).",
		Idempotent:  true,
	}, a.toolGetTeamMembers)
}

type listTeamsArgs struct {
	Limit  int `json:"limit,omitempty" jsonschema:"Maximum teams to return (default 50, max 200)"`
	Offset int `json:"offset,omitempty" jsonschema:"Number of teams to skip (default 0)"`
}

func (a *App) toolListTeams(ctx context.Context, args listTeamsArgs) (any, error) {
	limit, capped, err := limitValue(args.Limit, defaultLimit)
	if err != nil {
		return nil, err
	}
	if args.Offset < 0 {
		return nil, fmt.Errorf("offset must be 0 or greater")
	}
	teams, err := a.Client.GetMyTeams(ctx)
	if err != nil {
		return nil, err
	}
	allowed := make([]map[string]any, 0, len(teams))
	sort.SliceStable(teams, func(i, j int) bool {
		if teams[i].DisplayName != teams[j].DisplayName {
			return teams[i].DisplayName < teams[j].DisplayName
		}
		return teams[i].Name < teams[j].Name
	})
	for i := range teams {
		if err := a.Guard.CheckTeam(ctx, &teams[i]); err != nil {
			continue
		}
		allowed = append(allowed, teamView(&teams[i]))
	}
	total := len(allowed)
	if args.Offset >= total {
		allowed = nil
	} else {
		allowed = allowed[args.Offset:]
	}
	truncated := false
	if len(allowed) > limit {
		allowed = allowed[:limit]
		truncated = true
	}
	out := map[string]any{
		"teams":     allowed,
		"count":     len(allowed),
		"total":     total,
		"offset":    args.Offset,
		"limit":     limit,
		"truncated": truncated,
	}
	if capped {
		out["limit_capped"] = true
	}
	return out, nil
}

type getTeamArgs struct {
	TeamRef
}

func (a *App) toolGetTeam(ctx context.Context, args getTeamArgs) (any, error) {
	team, err := a.resolveAllowedTeam(ctx, args.TeamRef)
	if err != nil {
		return nil, err
	}
	return map[string]any{"team": teamView(team)}, nil
}

type getTeamMembersArgs struct {
	TeamRef
	Limit int `json:"limit,omitempty" jsonschema:"Maximum members to return (default 50, max 200)"`
	Page  int `json:"page,omitempty" jsonschema:"Page number (default 0)"`
}

func (a *App) toolGetTeamMembers(ctx context.Context, args getTeamMembersArgs) (any, error) {
	team, err := a.resolveAllowedTeam(ctx, args.TeamRef)
	if err != nil {
		return nil, err
	}
	limit, capped, err := limitValue(args.Limit, defaultLimit)
	if err != nil {
		return nil, err
	}
	page, err := pageValue(args.Page)
	if err != nil {
		return nil, err
	}
	members, err := a.Client.GetTeamMembers(ctx, team.ID, page, limit)
	if err != nil {
		return nil, err
	}
	if len(members) > limit {
		members = members[:limit]
	}
	out := map[string]any{
		"team":     teamView(team),
		"members":  members,
		"count":    len(members),
		"page":     page,
		"limit":    limit,
		"has_more": len(members) == limit,
	}
	if capped {
		out["limit_capped"] = true
	}
	return out, nil
}
