package mcpserver

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nizarcan/mattermost-mcp/internal/mm"
)

func (a *App) registerChannels(srv *mcp.Server) {
	addRead(a, srv, toolSpec{Name: "list_channels", Title: "List my channels",
		Description: "List your channels (with unread/mention counts, mute state, sidebar category, DM/group channels). Filters: team_id/team_name, only_unread, include_dms (default true), muted (true=only muted, false=exclude muted), limit/offset.",
		Idempotent:  true}, a.toolListChannels)
	addRead(a, srv, toolSpec{Name: "list_public_channels", Title: "List public channels in a team",
		Description: "List public channels of a team (team_id or team_name), filtered by the allowlist, with page/limit (default limit 50, max 200).",
		Idempotent:  true}, a.toolListPublicChannels)
	addRead(a, srv, toolSpec{Name: "get_channel", Title: "Get channel",
		Description: "Get channel metadata (display name, header, purpose) by channel_id or channel_name (+ team_id/team_name if needed).",
		Idempotent:  true}, a.toolGetChannel)
	addWrite(a, srv, toolSpec{Name: "create_channel", Title: "Create channel",
		Description: "Create a public (O, default) or private (P) channel in a team. Requires team-level allowlist access when an allowlist is configured.",
		Idempotent:  false}, a.toolCreateChannel)
	addWrite(a, srv, toolSpec{Name: "join_channel", Title: "Join channel",
		Description: "Join a public channel as the current user.",
		Idempotent:  true}, a.toolJoinChannel)
	addWrite(a, srv, toolSpec{Name: "leave_channel", Title: "Leave channel",
		Description: "Leave a channel (removes your own membership).",
		Idempotent:  true}, a.toolLeaveChannel)
	addDestructive(a, srv, toolSpec{Name: "archive_channel", Title: "Archive channel",
		Description: "Archive (soft-delete) a channel. Destructive: requires confirm=true and destructive tools enabled.",
		Idempotent:  true}, a.toolArchiveChannel)
	addRead(a, srv, toolSpec{Name: "get_channel_members", Title: "Get channel members",
		Description: "List members of a channel with page/limit (default limit 50, max 200).",
		Idempotent:  true}, a.toolGetChannelMembers)
	addWrite(a, srv, toolSpec{Name: "add_member", Title: "Add member to channel",
		Description: "Add a user (user_id or username) to a channel.",
		Idempotent:  true}, a.toolAddMember)
	addDestructive(a, srv, toolSpec{Name: "remove_member", Title: "Remove member from channel",
		Description: "Remove a user (user_id or username) from a channel. Destructive: requires confirm=true and destructive tools enabled.",
		Idempotent:  true}, a.toolRemoveMember)
	addWrite(a, srv, toolSpec{Name: "mark_channel_read", Title: "Mark channel read",
		Description: "Mark a channel as read for the current user.",
		Idempotent:  true}, a.toolMarkChannelRead)
	addRead(a, srv, toolSpec{Name: "get_unreads", Title: "Get unread counts",
		Description: "List channels with unread message and mention counts. By default muted channels are skipped (set skip_muted=false to include them).",
		Idempotent:  true}, a.toolGetUnreads)
	addWrite(a, srv, toolSpec{Name: "create_dm", Title: "Create or get direct message channel",
		Description: "Create (or fetch) the direct message channel with a user (user_id or username).",
		Idempotent:  true}, a.toolCreateDM)
}

type listChannelsArgs struct {
	TeamRef
	OnlyUnread bool  `json:"only_unread,omitempty" jsonschema:"Only return channels with unread messages or mentions"`
	IncludeDMs *bool `json:"include_dms,omitempty" jsonschema:"Include direct and group message channels (default true)"`
	Muted      *bool `json:"muted,omitempty" jsonschema:"Filter by mute state: true = only muted channels, false = exclude muted channels, omit for all"`
	Limit      int   `json:"limit,omitempty" jsonschema:"Maximum channels to return (default 50, max 200)"`
	Offset     int   `json:"offset,omitempty" jsonschema:"Number of filtered channels to skip (default 0)"`
}

func (a *App) toolListChannels(ctx context.Context, args listChannelsArgs) (any, error) {
	limit, capped, err := limitValue(args.Limit, defaultLimit)
	if err != nil {
		return nil, err
	}
	if args.Offset < 0 {
		return nil, fmt.Errorf("offset must be 0 or greater")
	}
	includeDMs := true
	if args.IncludeDMs != nil {
		includeDMs = *args.IncludeDMs
	}
	teamFilter := ""
	teamLabel := ""
	if args.TeamID != "" || args.TeamName != "" {
		team, err := a.resolveAllowedTeam(ctx, args.TeamRef)
		if err != nil {
			return nil, err
		}
		teamFilter = team.ID
		teamLabel = team.Name
	}
	g, err := a.gatherMyChannels(ctx, includeDMs)
	if err != nil {
		return nil, err
	}
	candidates := make([]*mm.Channel, 0, len(g.channels))
	for _, ch := range g.channels {
		if teamFilter != "" {
			if ch.TeamID != teamFilter {
				continue
			}
		} else if !includeDMs && (ch.Type == "D" || ch.Type == "G") {
			continue
		}
		if err := a.Guard.CheckChannel(ctx, ch); err != nil {
			continue
		}
		candidates = append(candidates, ch)
	}
	unreads := a.fetchUnreads(ctx, g.me.ID, candidates)

	type row struct {
		view         map[string]any
		teamName     string
		categoryName string
		muted        bool
		display      string
	}
	rows := make([]row, 0, len(candidates))
	for _, ch := range candidates {
		member := g.members[ch.ID]
		muted := member.Muted()
		unreadCount, mentionCount := int64(0), int64(0)
		if u := unreads[ch.ID]; u != nil {
			unreadCount, mentionCount = u.MsgCount, u.MentionCount
		} else {
			mentionCount = member.MentionCount
			if ch.TotalMsgCount > member.MsgCount {
				unreadCount = ch.TotalMsgCount - member.MsgCount
			}
		}
		if args.OnlyUnread && unreadCount == 0 && mentionCount == 0 {
			continue
		}
		if args.Muted != nil && *args.Muted != muted {
			continue
		}
		teamName := g.teamNames[ch.TeamID]
		entry := map[string]any{
			"id":            ch.ID,
			"team_id":       ch.TeamID,
			"team_name":     teamName,
			"type":          ch.Type,
			"name":          ch.Name,
			"display_name":  ch.DisplayName,
			"unread_count":  unreadCount,
			"mention_count": mentionCount,
			"muted":         muted,
			"last_post_at":  ch.LastPostAt,
		}
		catName := ""
		if cat, ok := g.categories[ch.ID]; ok {
			entry["category_id"] = cat.ID
			entry["category_name"] = cat.Name
			entry["category_type"] = cat.Type
			catName = cat.Name
		}
		rows = append(rows, row{view: entry, teamName: teamName, categoryName: catName, muted: muted, display: strings.ToLower(ch.DisplayName + "\x00" + ch.Name)})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].teamName != rows[j].teamName {
			return rows[i].teamName < rows[j].teamName
		}
		if rows[i].categoryName != rows[j].categoryName {
			return rows[i].categoryName < rows[j].categoryName
		}
		return rows[i].display < rows[j].display
	})
	total := len(rows)
	totalUnread, totalMentions := int64(0), int64(0)
	for _, r := range rows {
		totalUnread += int64(r.view["unread_count"].(int64))
		totalMentions += int64(r.view["mention_count"].(int64))
	}
	if args.Offset >= total {
		rows = nil
	} else {
		rows = rows[args.Offset:]
	}
	truncated := false
	if len(rows) > limit {
		rows = rows[:limit]
		truncated = true
	}
	channels := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		channels = append(channels, r.view)
	}
	out := map[string]any{
		"channels":       channels,
		"count":          len(channels),
		"total":          total,
		"offset":         args.Offset,
		"limit":          limit,
		"truncated":      truncated,
		"total_unread":   totalUnread,
		"total_mentions": totalMentions,
		"include_dms":    includeDMs,
		"only_unread":    args.OnlyUnread,
	}
	if teamFilter != "" {
		out["team"] = teamLabel
	}
	if args.Muted != nil {
		out["muted_filter"] = *args.Muted
	}
	if capped {
		out["limit_capped"] = true
	}
	return out, nil
}

type listPublicChannelsArgs struct {
	TeamRef
	Limit int `json:"limit,omitempty" jsonschema:"Maximum channels to return (default 50, max 200)"`
	Page  int `json:"page,omitempty" jsonschema:"Page number (default 0)"`
}

func (a *App) toolListPublicChannels(ctx context.Context, args listPublicChannelsArgs) (any, error) {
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
	channels, err := a.Client.GetPublicChannelsForTeam(ctx, team.ID, page, limit)
	if err != nil {
		return nil, err
	}
	views := make([]map[string]any, 0, len(channels))
	filteredOut := 0
	for i := range channels {
		ch := &channels[i]
		if err := a.Guard.CheckChannel(ctx, ch); err != nil {
			filteredOut++
			continue
		}
		views = append(views, channelView(ch))
	}
	sort.SliceStable(views, func(i, j int) bool {
		di, _ := views[i]["display_name"].(string)
		dj, _ := views[j]["display_name"].(string)
		if di != dj {
			return di < dj
		}
		ni, _ := views[i]["name"].(string)
		nj, _ := views[j]["name"].(string)
		return ni < nj
	})
	if len(views) > limit {
		views = views[:limit]
	}
	out := map[string]any{
		"team":     teamView(team),
		"channels": views,
		"count":    len(views),
		"page":     page,
		"limit":    limit,
		"has_more": len(channels) == limit,
	}
	if filteredOut > 0 {
		out["filtered_out"] = filteredOut
	}
	if capped {
		out["limit_capped"] = true
	}
	return out, nil
}

type getChannelArgs struct {
	TeamChannelArgs
}

func (a *App) toolGetChannel(ctx context.Context, args getChannelArgs) (any, error) {
	ch, err := a.resolveAllowedChannel(ctx, args.ChannelRef, args.TeamRef)
	if err != nil {
		return nil, err
	}
	out := map[string]any{"channel": channelView(ch)}
	if ch.TeamID != "" {
		if t, err := a.Client.GetTeam(ctx, ch.TeamID); err == nil {
			out["team_name"] = t.Name
		}
	}
	return out, nil
}

type createChannelArgs struct {
	TeamRef
	Name        string `json:"name" jsonschema:"Channel slug/name (lowercase letters, numbers, hyphens/underscores; no spaces)"`
	DisplayName string `json:"display_name" jsonschema:"Channel display name"`
	Type        string `json:"type,omitempty" jsonschema:"Channel type: O (public, default) or P (private)"`
	Purpose     string `json:"purpose,omitempty" jsonschema:"Optional channel purpose"`
	Header      string `json:"header,omitempty" jsonschema:"Optional channel header (Markdown)"`
}

func (a *App) toolCreateChannel(ctx context.Context, args createChannelArgs) (any, error) {
	if err := a.Guard.CheckWrite(); err != nil {
		return nil, err
	}
	team, err := a.resolveTeam(ctx, args.TeamRef)
	if err != nil {
		return nil, err
	}
	if err := a.Guard.CheckTeamCreate(ctx, team); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(strings.TrimPrefix(args.Name, "~"))
	displayName := strings.TrimSpace(args.DisplayName)
	if name == "" {
		return nil, fmt.Errorf("name is required")
	}
	if strings.ContainsAny(name, " \t\r\n/") {
		return nil, fmt.Errorf("invalid channel name %q: names cannot contain spaces or slashes", args.Name)
	}
	if displayName == "" {
		displayName = name
	}
	typ := strings.ToUpper(strings.TrimSpace(args.Type))
	if typ == "" {
		typ = "O"
	}
	if typ != "O" && typ != "P" {
		return nil, fmt.Errorf("invalid channel type %q: expected O (public) or P (private)", args.Type)
	}
	if err := a.Guard.RecordWrite(); err != nil {
		return nil, err
	}
	ch, err := a.Client.CreateChannel(ctx, mm.CreateChannelRequest{
		TeamID:      team.ID,
		Name:        name,
		DisplayName: displayName,
		Type:        typ,
		Purpose:     args.Purpose,
		Header:      args.Header,
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"channel": channelView(ch), "team": teamView(team)}, nil
}

type joinChannelArgs struct {
	TeamChannelArgs
}

func (a *App) toolJoinChannel(ctx context.Context, args joinChannelArgs) (any, error) {
	if err := a.Guard.CheckWrite(); err != nil {
		return nil, err
	}
	ch, err := a.resolveAllowedChannel(ctx, args.ChannelRef, args.TeamRef)
	if err != nil {
		return nil, err
	}
	if ch.Type == "D" || ch.Type == "G" {
		return nil, fmt.Errorf("cannot join a direct or group message channel; use create_dm for direct messages")
	}
	me, err := a.resolveMe(ctx)
	if err != nil {
		return nil, err
	}
	if err := a.Guard.RecordWrite(); err != nil {
		return nil, err
	}
	member, err := a.Client.AddChannelMember(ctx, ch.ID, me.ID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"joined": true, "channel": channelView(ch), "member": memberView(member)}, nil
}

type leaveChannelArgs struct {
	TeamChannelArgs
}

func (a *App) toolLeaveChannel(ctx context.Context, args leaveChannelArgs) (any, error) {
	if err := a.Guard.CheckWrite(); err != nil {
		return nil, err
	}
	ch, err := a.resolveAllowedChannel(ctx, args.ChannelRef, args.TeamRef)
	if err != nil {
		return nil, err
	}
	me, err := a.resolveMe(ctx)
	if err != nil {
		return nil, err
	}
	if err := a.Guard.RecordWrite(); err != nil {
		return nil, err
	}
	if err := a.Client.RemoveChannelMember(ctx, ch.ID, me.ID); err != nil {
		return nil, err
	}
	return map[string]any{"left": true, "channel_id": ch.ID, "channel_name": ch.Name, "user_id": me.ID}, nil
}

type archiveChannelArgs struct {
	TeamChannelArgs
	Confirm bool `json:"confirm" jsonschema:"Must be true to confirm archiving this channel"`
}

func (a *App) toolArchiveChannel(ctx context.Context, args archiveChannelArgs) (any, error) {
	if err := a.Guard.CheckDestructive(args.Confirm); err != nil {
		return nil, err
	}
	ch, err := a.resolveAllowedChannel(ctx, args.ChannelRef, args.TeamRef)
	if err != nil {
		return nil, err
	}
	if ch.Type == "D" || ch.Type == "G" {
		return nil, fmt.Errorf("direct and group message channels cannot be archived")
	}
	if err := a.Guard.RecordWrite(); err != nil {
		return nil, err
	}
	if err := a.Client.ArchiveChannel(ctx, ch.ID); err != nil {
		return nil, err
	}
	return map[string]any{"archived": true, "channel_id": ch.ID, "channel_name": ch.Name}, nil
}

type getChannelMembersArgs struct {
	TeamChannelArgs
	Limit int `json:"limit,omitempty" jsonschema:"Maximum members to return (default 50, max 200)"`
	Page  int `json:"page,omitempty" jsonschema:"Page number (default 0)"`
}

func (a *App) toolGetChannelMembers(ctx context.Context, args getChannelMembersArgs) (any, error) {
	ch, err := a.resolveAllowedChannel(ctx, args.ChannelRef, args.TeamRef)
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
	members, err := a.Client.GetChannelMembers(ctx, ch.ID, page, limit)
	if err != nil {
		return nil, err
	}
	if len(members) > limit {
		members = members[:limit]
	}
	views := make([]map[string]any, 0, len(members))
	for i := range members {
		views = append(views, memberView(&members[i]))
	}
	out := map[string]any{
		"channel_id":   ch.ID,
		"channel_name": ch.Name,
		"members":      views,
		"count":        len(views),
		"page":         page,
		"limit":        limit,
		"has_more":     len(views) == limit,
	}
	if capped {
		out["limit_capped"] = true
	}
	return out, nil
}

type addMemberArgs struct {
	TeamChannelArgs
	UserID   string `json:"user_id,omitempty" jsonschema:"User ID; takes precedence over username"`
	Username string `json:"username,omitempty" jsonschema:"Username (leading @ ignored)"`
}

func (a *App) toolAddMember(ctx context.Context, args addMemberArgs) (any, error) {
	if err := a.Guard.CheckWrite(); err != nil {
		return nil, err
	}
	ch, err := a.resolveAllowedChannel(ctx, args.ChannelRef, args.TeamRef)
	if err != nil {
		return nil, err
	}
	if ch.Type == "D" || ch.Type == "G" {
		return nil, fmt.Errorf("cannot add members to a direct or group message channel")
	}
	user, err := a.resolveUser(ctx, args.UserID, args.Username)
	if err != nil {
		return nil, err
	}
	if err := a.Guard.RecordWrite(); err != nil {
		return nil, err
	}
	member, err := a.Client.AddChannelMember(ctx, ch.ID, user.ID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"channel_id": ch.ID, "channel_name": ch.Name, "user": a.Guard.UserView(user), "member": memberView(member)}, nil
}

type removeMemberArgs struct {
	TeamChannelArgs
	UserID   string `json:"user_id,omitempty" jsonschema:"User ID; takes precedence over username"`
	Username string `json:"username,omitempty" jsonschema:"Username (leading @ ignored)"`
	Confirm  bool   `json:"confirm" jsonschema:"Must be true to confirm removing this member"`
}

func (a *App) toolRemoveMember(ctx context.Context, args removeMemberArgs) (any, error) {
	if err := a.Guard.CheckDestructive(args.Confirm); err != nil {
		return nil, err
	}
	ch, err := a.resolveAllowedChannel(ctx, args.ChannelRef, args.TeamRef)
	if err != nil {
		return nil, err
	}
	user, err := a.resolveUser(ctx, args.UserID, args.Username)
	if err != nil {
		return nil, err
	}
	if err := a.Guard.RecordWrite(); err != nil {
		return nil, err
	}
	if err := a.Client.RemoveChannelMember(ctx, ch.ID, user.ID); err != nil {
		return nil, err
	}
	return map[string]any{"removed": true, "channel_id": ch.ID, "channel_name": ch.Name, "user_id": user.ID, "username": user.Username}, nil
}

type markChannelReadArgs struct {
	TeamChannelArgs
}

func (a *App) toolMarkChannelRead(ctx context.Context, args markChannelReadArgs) (any, error) {
	if err := a.Guard.CheckWrite(); err != nil {
		return nil, err
	}
	ch, err := a.resolveAllowedChannel(ctx, args.ChannelRef, args.TeamRef)
	if err != nil {
		return nil, err
	}
	me, err := a.resolveMe(ctx)
	if err != nil {
		return nil, err
	}
	if err := a.Guard.RecordWrite(); err != nil {
		return nil, err
	}
	if err := a.Client.MarkChannelsRead(ctx, me.ID, []string{ch.ID}); err != nil {
		return nil, err
	}
	return map[string]any{"channel_id": ch.ID, "channel_name": ch.Name, "marked_read": true}, nil
}

type getUnreadsArgs struct {
	TeamRef
	SkipMuted *bool `json:"skip_muted,omitempty" jsonschema:"Skip muted channels (default true); set false to include muted channels"`
	Limit     int   `json:"limit,omitempty" jsonschema:"Maximum channels to return (default 50, max 200)"`
}

func (a *App) toolGetUnreads(ctx context.Context, args getUnreadsArgs) (any, error) {
	limit, capped, err := limitValue(args.Limit, defaultLimit)
	if err != nil {
		return nil, err
	}
	skipMuted := true
	if args.SkipMuted != nil {
		skipMuted = *args.SkipMuted
	}
	teamFilter := ""
	if args.TeamID != "" || args.TeamName != "" {
		team, err := a.resolveAllowedTeam(ctx, args.TeamRef)
		if err != nil {
			return nil, err
		}
		teamFilter = team.ID
	}
	g, err := a.gatherMyChannels(ctx, true)
	if err != nil {
		return nil, err
	}
	candidates := make([]*mm.Channel, 0, len(g.channels))
	for _, ch := range g.channels {
		if teamFilter != "" && ch.TeamID != teamFilter {
			continue
		}
		if err := a.Guard.CheckChannel(ctx, ch); err != nil {
			continue
		}
		candidates = append(candidates, ch)
	}
	unreads := a.fetchUnreads(ctx, g.me.ID, candidates)
	type row struct {
		view     map[string]any
		unread   int64
		mentions int64
		display  string
		teamName string
	}
	rows := make([]row, 0, len(candidates))
	skippedMuted := 0
	for _, ch := range candidates {
		u := unreads[ch.ID]
		unread, mentions := int64(0), int64(0)
		if u != nil {
			unread, mentions = u.MsgCount, u.MentionCount
		} else if m, ok := g.members[ch.ID]; ok {
			mentions = m.MentionCount
			if ch.TotalMsgCount > m.MsgCount {
				unread = ch.TotalMsgCount - m.MsgCount
			}
		}
		if unread == 0 && mentions == 0 {
			continue
		}
		muted := g.members[ch.ID].Muted()
		if skipMuted && muted {
			skippedMuted++
			continue
		}
		teamName := g.teamNames[ch.TeamID]
		entry := map[string]any{
			"id":            ch.ID,
			"team_id":       ch.TeamID,
			"team_name":     teamName,
			"type":          ch.Type,
			"name":          ch.Name,
			"display_name":  ch.DisplayName,
			"unread_count":  unread,
			"mention_count": mentions,
			"muted":         muted,
		}
		rows = append(rows, row{view: entry, unread: unread, mentions: mentions, display: strings.ToLower(ch.DisplayName + "\x00" + ch.Name), teamName: teamName})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].mentions != rows[j].mentions {
			return rows[i].mentions > rows[j].mentions
		}
		if rows[i].unread != rows[j].unread {
			return rows[i].unread > rows[j].unread
		}
		if rows[i].teamName != rows[j].teamName {
			return rows[i].teamName < rows[j].teamName
		}
		return rows[i].display < rows[j].display
	})
	totalUnread, totalMentions := int64(0), int64(0)
	for _, r := range rows {
		totalUnread += r.unread
		totalMentions += r.mentions
	}
	total := len(rows)
	truncated := false
	if len(rows) > limit {
		rows = rows[:limit]
		truncated = true
	}
	views := make([]map[string]any, 0, len(rows))
	for _, r := range rows {
		views = append(views, r.view)
	}
	out := map[string]any{
		"unreads":        views,
		"count":          len(views),
		"total_channels": total,
		"total_unread":   totalUnread,
		"total_mentions": totalMentions,
		"skip_muted":     skipMuted,
		"skipped_muted":  skippedMuted,
		"limit":          limit,
		"truncated":      truncated,
	}
	if capped {
		out["limit_capped"] = true
	}
	return out, nil
}

type createDMArgs struct {
	UserID   string `json:"user_id,omitempty" jsonschema:"Target user ID; takes precedence over username"`
	Username string `json:"username,omitempty" jsonschema:"Target username (leading @ ignored)"`
}

func (a *App) toolCreateDM(ctx context.Context, args createDMArgs) (any, error) {
	if err := a.Guard.CheckWrite(); err != nil {
		return nil, err
	}
	target, err := a.resolveUser(ctx, args.UserID, args.Username)
	if err != nil {
		return nil, err
	}
	me, err := a.resolveMe(ctx)
	if err != nil {
		return nil, err
	}
	if target.ID == me.ID {
		return nil, fmt.Errorf("cannot create a direct message channel with yourself")
	}
	existing, err := a.dmChannelPlan(ctx, me.ID, target)
	if err != nil {
		return nil, err
	}
	if err := a.Guard.RecordWrite(); err != nil {
		return nil, err
	}
	ch := existing
	if ch == nil {
		ch, err = a.Client.CreateDirectChannel(ctx, []string{me.ID, target.ID})
		if err != nil {
			return nil, err
		}
	}
	if err := a.Guard.CheckChannel(ctx, ch); err != nil {
		return nil, err
	}
	return map[string]any{"channel": channelView(ch), "user": a.Guard.UserView(target)}, nil
}
