package mcpserver

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nizarcan/mattermost-mcp/internal/mm"
)

func (a *App) registerUsers(srv *mcp.Server) {
	addRead(a, srv, toolSpec{Name: "get_user", Title: "Get user",
		Description: "Get a user by user_id or username (leading @ ignored). Email addresses are omitted unless MATTERMOST_SHOW_EMAILS=1.",
		Idempotent:  true}, a.toolGetUser)
	addRead(a, srv, toolSpec{Name: "search_users", Title: "Search users",
		Description: "Search users by term, optionally filtered by team_id/team_name, not_in_team_name, and in_channel_name/in_channel_id. Emails are omitted unless MATTERMOST_SHOW_EMAILS=1.",
		Idempotent:  true}, a.toolSearchUsers)
	addRead(a, srv, toolSpec{Name: "get_user_status", Title: "Get user status",
		Description: "Get a user's presence status (online, away, dnd, offline) by user_id or username.",
		Idempotent:  true}, a.toolGetUserStatus)
	addWrite(a, srv, toolSpec{Name: "set_status", Title: "Set my status",
		Description: "Set your own presence status: online, away, dnd, or offline.",
		Idempotent:  true}, a.toolSetStatus)
	addWrite(a, srv, toolSpec{Name: "set_custom_status", Title: "Set my custom status",
		Description: "Set your own custom status (emoji and text, optional duration/expires_at).",
		Idempotent:  true}, a.toolSetCustomStatus)
}

type getUserArgs struct {
	UserID   string `json:"user_id,omitempty" jsonschema:"User ID; takes precedence over username"`
	Username string `json:"username,omitempty" jsonschema:"Username (leading @ ignored)"`
}

func (a *App) toolGetUser(ctx context.Context, args getUserArgs) (any, error) {
	u, err := a.resolveUser(ctx, args.UserID, args.Username)
	if err != nil {
		return nil, err
	}
	return map[string]any{"user": a.Guard.UserView(u)}, nil
}

type searchUsersArgs struct {
	Term          string `json:"term" jsonschema:"Search term matched against username, full name, nickname, and email"`
	TeamID        string `json:"team_id,omitempty" jsonschema:"Only search users on this team ID"`
	TeamName      string `json:"team_name,omitempty" jsonschema:"Only search users on this team (slug/name)"`
	NotInTeamName string `json:"not_in_team_name,omitempty" jsonschema:"Only search users not on this team (slug/name)"`
	NotInTeamID   string `json:"not_in_team_id,omitempty" jsonschema:"Only search users not on this team ID"`
	InChannelName string `json:"in_channel_name,omitempty" jsonschema:"Only search users in this channel (slug/name; resolves within the team filter, default team, or unique channel)"`
	InChannelID   string `json:"in_channel_id,omitempty" jsonschema:"Only search users in this channel ID"`
	Limit         int    `json:"limit,omitempty" jsonschema:"Maximum users to return (default 50, max 200)"`
}

func (a *App) toolSearchUsers(ctx context.Context, args searchUsersArgs) (any, error) {
	term := strings.TrimSpace(args.Term)
	if term == "" {
		return nil, fmt.Errorf("term is required")
	}
	limit, capped, err := limitValue(args.Limit, defaultLimit)
	if err != nil {
		return nil, err
	}
	req := mm.SearchUsersRequest{Term: term, Limit: limit}
	teamRef := TeamRef{TeamID: args.TeamID, TeamName: args.TeamName}
	teamName := ""
	if args.TeamID != "" || args.TeamName != "" {
		team, err := a.resolveAllowedTeam(ctx, teamRef)
		if err != nil {
			return nil, err
		}
		req.TeamID = team.ID
		teamName = team.Name
		teamRef = TeamRef{TeamID: team.ID}
	}
	if args.NotInTeamID != "" {
		req.NotInTeam = args.NotInTeamID
	} else if args.NotInTeamName != "" {
		team, err := a.resolveTeam(ctx, TeamRef{TeamName: args.NotInTeamName})
		if err != nil {
			return nil, err
		}
		req.NotInTeam = team.ID
	}
	if args.InChannelID != "" || args.InChannelName != "" {
		ch, err := a.resolveAllowedChannel(ctx, ChannelRef{ChannelID: args.InChannelID, ChannelName: args.InChannelName}, teamRef)
		if err != nil {
			return nil, err
		}
		req.InChannel = ch.ID
	}
	users, err := a.Client.SearchUsers(ctx, req)
	if err != nil {
		return nil, err
	}
	if len(users) > limit {
		users = users[:limit]
	}
	views := make([]map[string]any, 0, len(users))
	for i := range users {
		views = append(views, a.Guard.UserView(&users[i]))
	}
	out := map[string]any{
		"users": views, "count": len(views), "limit": limit,
		"has_more": len(views) == limit,
	}
	if req.TeamID != "" {
		out["team_id"] = req.TeamID
		out["team_name"] = teamName
	}
	if req.InChannel != "" {
		out["in_channel_id"] = req.InChannel
	}
	if req.NotInTeam != "" {
		out["not_in_team_id"] = req.NotInTeam
	}
	if capped {
		out["limit_capped"] = true
	}
	return out, nil
}

type getUserStatusArgs struct {
	UserID   string `json:"user_id,omitempty" jsonschema:"User ID; takes precedence over username"`
	Username string `json:"username,omitempty" jsonschema:"Username (leading @ ignored)"`
}

func (a *App) toolGetUserStatus(ctx context.Context, args getUserStatusArgs) (any, error) {
	u, err := a.resolveUser(ctx, args.UserID, args.Username)
	if err != nil {
		return nil, err
	}
	st, err := a.Client.GetUserStatus(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"user": a.Guard.UserView(u), "status": st}, nil
}

type setStatusArgs struct {
	Status     string `json:"status" jsonschema:"Your presence status: online, away, dnd, or offline"`
	DndEndTime int64  `json:"dnd_end_time,omitempty" jsonschema:"Optional epoch seconds at which a dnd status expires"`
}

func (a *App) toolSetStatus(ctx context.Context, args setStatusArgs) (any, error) {
	if err := a.Guard.CheckWrite(); err != nil {
		return nil, err
	}
	status := strings.ToLower(strings.TrimSpace(args.Status))
	switch status {
	case "online", "away", "dnd", "offline":
	default:
		return nil, fmt.Errorf("invalid status %q: expected online, away, dnd, or offline", args.Status)
	}
	if args.DndEndTime < 0 {
		return nil, fmt.Errorf("dnd_end_time must be 0 or a positive epoch-seconds timestamp")
	}
	me, err := a.resolveMe(ctx)
	if err != nil {
		return nil, err
	}
	if err := a.Guard.RecordWrite(); err != nil {
		return nil, err
	}
	st, err := a.Client.UpdateUserStatus(ctx, me.ID, status, args.DndEndTime)
	if err != nil {
		return nil, err
	}
	return map[string]any{"user_id": me.ID, "status": st, "updated": true}, nil
}

type setCustomStatusArgs struct {
	Emoji     string `json:"emoji" jsonschema:"Emoji name or emoji (for example 'house' or '🏠'); empty string clears the emoji"`
	Text      string `json:"text" jsonschema:"Custom status text; empty string clears the text"`
	Duration  string `json:"duration,omitempty" jsonschema:"Optional duration: thirty_minutes, one_hour, four_hours, today, this_week, or date_and_time"`
	ExpiresAt string `json:"expires_at,omitempty" jsonschema:"Optional ISO/RFC3339 expiry timestamp (with date_and_time)"`
}

func (a *App) toolSetCustomStatus(ctx context.Context, args setCustomStatusArgs) (any, error) {
	if err := a.Guard.CheckWrite(); err != nil {
		return nil, err
	}
	duration := strings.TrimSpace(args.Duration)
	switch duration {
	case "", "thirty_minutes", "one_hour", "four_hours", "today", "this_week", "date_and_time":
	default:
		return nil, fmt.Errorf("invalid duration %q: expected thirty_minutes, one_hour, four_hours, today, this_week, or date_and_time", args.Duration)
	}
	expiresAt := strings.TrimSpace(args.ExpiresAt)
	if expiresAt != "" {
		if _, err := time.Parse(time.RFC3339, expiresAt); err != nil {
			if _, err2 := time.Parse(time.RFC3339Nano, expiresAt); err2 != nil {
				return nil, fmt.Errorf("invalid expires_at %q: expected RFC3339 timestamp", args.ExpiresAt)
			}
		}
	}
	me, err := a.resolveMe(ctx)
	if err != nil {
		return nil, err
	}
	if err := a.Guard.RecordWrite(); err != nil {
		return nil, err
	}
	req := mm.CustomStatusRequest{Emoji: args.Emoji, Text: args.Text, Duration: duration, ExpiresAt: expiresAt}
	if err := a.Client.UpdateCustomStatus(ctx, me.ID, req); err != nil {
		return nil, err
	}
	out := map[string]any{
		"user_id": me.ID, "emoji": args.Emoji, "text": args.Text,
		"updated": true,
	}
	if duration != "" {
		out["duration"] = duration
	}
	if expiresAt != "" {
		out["expires_at"] = expiresAt
	}
	return out, nil
}
