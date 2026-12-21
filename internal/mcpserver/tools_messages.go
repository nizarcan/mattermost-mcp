package mcpserver

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nizarcan/mattermost-mcp/internal/mm"
	"github.com/nizarcan/mattermost-mcp/internal/policy"
)

func (a *App) registerMessages(srv *mcp.Server) {
	addWrite(a, srv, toolSpec{Name: "post_message", Title: "Post message",
		Description: "Post a message to a channel (or thread with root_id). Optional file_ids, props, and attachments. Refuses @all/@channel/@here and enforces the length limit and write rate limit.",
		Idempotent:  false}, a.toolPostMessage)
	addRead(a, srv, toolSpec{Name: "get_channel_posts", Title: "Get channel posts",
		Description: "Get posts in a channel, newest first. Supports limit, page, per_page, since (RFC3339 or epoch ms), before_post_id, and unread_only.",
		Idempotent:  true}, a.toolGetChannelPosts)
	addRead(a, srv, toolSpec{Name: "get_thread", Title: "Get post thread",
		Description: "Get a post thread by any post_id in the thread (root or reply).",
		Idempotent:  true}, a.toolGetThread)
	addRead(a, srv, toolSpec{Name: "get_post", Title: "Get post",
		Description: "Get a single post by post_id.",
		Idempotent:  true}, a.toolGetPost)
	addRead(a, srv, toolSpec{Name: "search_posts", Title: "Search posts",
		Description: "Search posts with Mattermost search syntax. team_id/team_name scopes the search (default team if configured, otherwise all teams); optional channel_id/channel_name scopes to one channel; skip_muted defaults to true.",
		Idempotent:  true}, a.toolSearchPosts)
	addWrite(a, srv, toolSpec{Name: "edit_post", Title: "Edit own post",
		Description: "Edit the message of your own post. Refuses posts authored by other users. Refuses @all/@channel/@here.",
		Idempotent:  true}, a.toolEditPost)
	addDestructive(a, srv, toolSpec{Name: "delete_post", Title: "Delete post",
		Description: "Delete a post. Destructive: requires confirm=true and destructive tools enabled.",
		Idempotent:  true}, a.toolDeletePost)
	addWrite(a, srv, toolSpec{Name: "send_dm", Title: "Send direct message",
		Description: "Send a direct message to a user (user_id or username), creating/fetching the DM channel as needed.",
		Idempotent:  false}, a.toolSendDM)
	addWrite(a, srv, toolSpec{Name: "send_group_message", Title: "Send group message",
		Description: "Send a group message to 2-7 distinct other users (user_ids and/or usernames; do not include yourself), creating/fetching the group channel as needed.",
		Idempotent:  false}, a.toolSendGroupMessage)
	addWrite(a, srv, toolSpec{Name: "pin_post", Title: "Pin post",
		Description: "Pin a post to its channel.",
		Idempotent:  true}, a.toolPinPost)
	addWrite(a, srv, toolSpec{Name: "unpin_post", Title: "Unpin post",
		Description: "Unpin a post from its channel.",
		Idempotent:  true}, a.toolUnpinPost)
	addRead(a, srv, toolSpec{Name: "get_pinned_posts", Title: "Get pinned posts",
		Description: "List pinned posts in a channel.",
		Idempotent:  true}, a.toolGetPinnedPosts)
	addRead(a, srv, toolSpec{Name: "get_mentions", Title: "Get mentions",
		Description: "Find unread mentions of you (or unread channel-wide mentions) across accessible channels. Optional since (RFC3339 or epoch ms) scans a time range. Muted channels are included.",
		Idempotent:  true}, a.toolGetMentions)
	addRead(a, srv, toolSpec{Name: "get_direct_messages", Title: "Get direct messages",
		Description: "Get recent direct messages with a user (user_id or username). Supports since, before_post_id, and limit.",
		Idempotent:  true}, a.toolGetDirectMessages)
	addWrite(a, srv, toolSpec{Name: "add_reaction", Title: "Add reaction",
		Description: "Add an emoji reaction to a post by post_id. Pass emoji_name without colons (for example 'thumbsup').",
		Idempotent:  true}, a.toolAddReaction)
	addWrite(a, srv, toolSpec{Name: "remove_reaction", Title: "Remove reaction",
		Description: "Remove your own emoji reaction from a post. Idempotent: an absent reaction is reported as already_absent without error.",
		Idempotent:  true}, a.toolRemoveReaction)
	addRead(a, srv, toolSpec{Name: "list_reactions", Title: "List reactions",
		Description: "List emoji reactions on a post.",
		Idempotent:  true}, a.toolListReactions)
}

type postMessageArgs struct {
	TeamChannelArgs
	Message     string         `json:"message" jsonschema:"Message text (Markdown). Must not contain @all, @channel, or @here"`
	RootID      string         `json:"root_id,omitempty" jsonschema:"Optional root post ID to reply in a thread"`
	FileIDs     []string       `json:"file_ids,omitempty" jsonschema:"Optional file IDs from upload_file (maximum 5)"`
	Props       map[string]any `json:"props,omitempty" jsonschema:"Optional post props (for example custom attachments)"`
	Attachments any            `json:"attachments,omitempty" jsonschema:"Optional Mattermost message attachments (array of attachment objects), merged into props.attachments"`
}

func (a *App) toolPostMessage(ctx context.Context, args postMessageArgs) (any, error) {
	if err := a.Guard.CheckWrite(); err != nil {
		return nil, err
	}
	if err := a.Guard.ValidateMessage(args.Message, true); err != nil {
		return nil, err
	}
	if err := a.Guard.ValidateAttachments(args.Attachments); err != nil {
		return nil, err
	}
	if len(args.FileIDs) > 5 {
		return nil, fmt.Errorf("too many file_ids: Mattermost allows at most 5 files per post")
	}
	ch, err := a.resolveAllowedChannel(ctx, args.ChannelRef, args.TeamRef)
	if err != nil {
		return nil, err
	}
	rootID := strings.TrimSpace(args.RootID)
	if rootID != "" {
		root, err := a.Client.GetPost(ctx, rootID)
		if err != nil {
			return nil, fmt.Errorf("root_id %q: %w", rootID, err)
		}
		if root.ChannelID != ch.ID {
			return nil, fmt.Errorf("root_id %q belongs to a different channel than the target channel", rootID)
		}
	}
	if err := a.Guard.RecordWrite(); err != nil {
		return nil, err
	}
	post, err := a.Client.CreatePost(ctx, mm.CreatePostRequest{
		ChannelID: ch.ID,
		Message:   args.Message,
		RootID:    rootID,
		FileIDs:   args.FileIDs,
		Props:     mergeProps(args.Props, args.Attachments),
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"post": postView(post), "channel_id": ch.ID, "channel_name": ch.Name}, nil
}

type getChannelPostsArgs struct {
	TeamChannelArgs
	Limit        int    `json:"limit,omitempty" jsonschema:"Maximum posts to return (default 50, max 200)"`
	Page         int    `json:"page,omitempty" jsonschema:"Page number when before_post_id is not used (default 0)"`
	PerPage      int    `json:"per_page,omitempty" jsonschema:"Posts fetched per page (defaults to limit, max 200)"`
	Since        any    `json:"since,omitempty" jsonschema:"Only return posts at/after this time: RFC3339 timestamp string or epoch milliseconds number"`
	BeforePostID string `json:"before_post_id,omitempty" jsonschema:"Return posts before this post ID"`
	UnreadOnly   bool   `json:"unread_only,omitempty" jsonschema:"Only return unread posts (newer than your last viewed position in this channel)"`
}

func (a *App) toolGetChannelPosts(ctx context.Context, args getChannelPostsArgs) (any, error) {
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
	sinceMs, err := parseSinceMs(args.Since)
	if err != nil {
		return nil, err
	}
	perPage := limit
	perPageCapped := false
	if args.PerPage > 0 {
		perPage, perPageCapped, err = limitValue(args.PerPage, limit)
		if err != nil {
			return nil, err
		}
	}
	before := strings.TrimSpace(args.BeforePostID)

	if args.UnreadOnly {
		me, err := a.resolveMe(ctx)
		if err != nil {
			return nil, err
		}
		unread, err := a.Client.GetChannelUnread(ctx, me.ID, ch.ID)
		if err != nil {
			return nil, err
		}
		if unread.MsgCount == 0 && unread.MentionCount == 0 {
			return map[string]any{
				"channel_id": ch.ID, "channel_name": ch.Name,
				"posts": []any{}, "count": 0, "limit": limit, "unread_only": true,
				"unread_count": 0, "mention_count": 0, "truncated": false,
			}, nil
		}
		member, err := a.Client.GetChannelMember(ctx, ch.ID, me.ID)
		if err != nil {
			return nil, err
		}
		cutoff := member.LastViewedAt
		if sinceMs > cutoff {
			cutoff = sinceMs
		}
		pl, err := a.Client.GetChannelPosts(ctx, ch.ID, 0, perPage, cutoff, before)
		if err != nil {
			return nil, err
		}
		ordered := mm.OrderedPosts(pl.Order, pl.Posts)
		filtered := make([]*mm.Post, 0, len(ordered))
		for _, p := range ordered {
			if member.LastViewedAt > 0 && p.CreateAt <= member.LastViewedAt {
				continue
			}
			if sinceMs > 0 && p.CreateAt < sinceMs {
				continue
			}
			filtered = append(filtered, p)
		}
		truncated := len(filtered) > limit
		if len(filtered) > limit {
			filtered = filtered[:limit]
		}
		out := map[string]any{
			"channel_id": ch.ID, "channel_name": ch.Name,
			"posts": postsView(filtered), "count": len(filtered),
			"limit": limit, "per_page": perPage, "unread_only": true,
			"unread_count": unread.MsgCount, "mention_count": unread.MentionCount,
			"truncated": truncated, "has_more": truncated || pl.HasNext || pl.NextPostID != "" || pl.PrevPostID != "",
			"next_post_id": pl.NextPostID, "prev_post_id": pl.PrevPostID,
		}
		if sinceMs > 0 {
			out["since_ms"] = sinceMs
		}
		if capped || perPageCapped {
			out["limit_capped"] = true
		}
		return out, nil
	}

	pl, err := a.Client.GetChannelPosts(ctx, ch.ID, page, perPage, sinceMs, before)
	if err != nil {
		return nil, err
	}
	ordered := mm.OrderedPosts(pl.Order, pl.Posts)
	totalReturned := len(ordered)
	truncated := totalReturned > limit
	if truncated {
		ordered = ordered[:limit]
	}
	out := map[string]any{
		"channel_id": ch.ID, "channel_name": ch.Name,
		"posts": postsView(ordered), "count": len(ordered),
		"limit": limit, "page": page, "per_page": perPage,
		"truncated": truncated, "has_more": truncated || pl.HasNext || pl.NextPostID != "" || pl.PrevPostID != "",
		"next_post_id": pl.NextPostID, "prev_post_id": pl.PrevPostID,
	}
	if before != "" {
		out["before_post_id"] = before
	}
	if sinceMs > 0 {
		out["since_ms"] = sinceMs
	}
	if capped || perPageCapped {
		out["limit_capped"] = true
	}
	return out, nil
}

type getThreadArgs struct {
	PostID string `json:"post_id" jsonschema:"Any post ID in the thread (root or reply)"`
	Limit  int    `json:"limit,omitempty" jsonschema:"Maximum posts to return (default 50, max 200)"`
}

func (a *App) toolGetThread(ctx context.Context, args getThreadArgs) (any, error) {
	post, ch, err := a.resolveAllowedPost(ctx, args.PostID)
	if err != nil {
		return nil, err
	}
	limit, capped, err := limitValue(args.Limit, defaultLimit)
	if err != nil {
		return nil, err
	}
	threadID := post.ID
	if post.RootID != "" {
		threadID = post.RootID
	}
	pl, err := a.Client.GetPostThread(ctx, threadID, limit)
	if err != nil {
		return nil, err
	}
	ordered := mm.OrderedPosts(pl.Order, pl.Posts)
	truncated := len(ordered) > limit
	if truncated {
		ordered = ordered[:limit]
	}
	out := map[string]any{
		"thread_id": threadID, "channel_id": ch.ID, "channel_name": ch.Name,
		"posts": postsView(ordered), "count": len(ordered), "limit": limit,
		"truncated": truncated, "has_more": truncated || pl.HasNext || pl.NextPostID != "" || pl.PrevPostID != "",
		"next_post_id": pl.NextPostID, "prev_post_id": pl.PrevPostID,
	}
	if capped {
		out["limit_capped"] = true
	}
	return out, nil
}

type getPostArgs struct {
	PostID string `json:"post_id" jsonschema:"Post ID"`
}

func (a *App) toolGetPost(ctx context.Context, args getPostArgs) (any, error) {
	post, ch, err := a.resolveAllowedPost(ctx, args.PostID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"post": postView(post), "channel_id": ch.ID, "channel_name": ch.Name}, nil
}

type searchPostsArgs struct {
	TeamRef
	Terms       string `json:"terms" jsonschema:"Mattermost search terms; supports search syntax such as from:username, in:channel, before:, after:"`
	ChannelID   string `json:"channel_id,omitempty" jsonschema:"Optional channel ID to scope results to one channel"`
	ChannelName string `json:"channel_name,omitempty" jsonschema:"Optional channel name to scope results to one channel"`
	IsOrSearch  bool   `json:"is_or_search,omitempty" jsonschema:"Use OR semantics between terms (default false = AND)"`
	SkipMuted   *bool  `json:"skip_muted,omitempty" jsonschema:"Exclude results from muted channels (default true; ignored when a channel filter is supplied)"`
	Limit       int    `json:"limit,omitempty" jsonschema:"Maximum posts to return (default 50, max 200)"`
	Page        int    `json:"page,omitempty" jsonschema:"Search result page (default 0)"`
}

func (a *App) toolSearchPosts(ctx context.Context, args searchPostsArgs) (any, error) {
	terms := strings.TrimSpace(args.Terms)
	if terms == "" {
		return nil, fmt.Errorf("terms is required")
	}
	limit, capped, err := limitValue(args.Limit, defaultLimit)
	if err != nil {
		return nil, err
	}
	page, err := pageValue(args.Page)
	if err != nil {
		return nil, err
	}
	skipMuted := true
	if args.SkipMuted != nil {
		skipMuted = *args.SkipMuted
	}
	var channelFilter *mm.Channel
	teamID := ""
	teamName := ""
	effectiveTerms := terms
	explicitChannel := strings.TrimSpace(args.ChannelID) != "" || strings.TrimSpace(args.ChannelName) != ""
	if explicitChannel {
		ch, err := a.resolveAllowedChannel(ctx, ChannelRef{ChannelID: args.ChannelID, ChannelName: args.ChannelName}, args.TeamRef)
		if err != nil {
			return nil, err
		}
		channelFilter = ch
		if ch.TeamID != "" {
			team, err := a.Client.GetTeam(ctx, ch.TeamID)
			if err != nil {
				return nil, err
			}
			// Channel access was already enforced by resolveAllowedChannel; do
			// not require team-level allowlist access for a channel-scoped search
			// (for example when only a channel ID is allowlisted).
			teamID, teamName = team.ID, team.Name
			if ch.Type != "D" && ch.Type != "G" && ch.Name != "" {
				inToken := "in:" + strings.ToLower(ch.Name)
				hasIn := false
				for _, f := range strings.Fields(terms) {
					if strings.ToLower(f) == inToken {
						hasIn = true
						break
					}
				}
				if !hasIn {
					effectiveTerms = terms + " in:" + ch.Name
				}
			}
		} else {
			teamName = ""
		}
	} else if args.TeamID != "" || args.TeamName != "" {
		team, err := a.resolveAllowedTeam(ctx, args.TeamRef)
		if err != nil {
			return nil, err
		}
		teamID, teamName = team.ID, team.Name
	} else if a.Cfg.DefaultTeamID != "" {
		team, err := a.resolveAllowedTeam(ctx, TeamRef{})
		if err != nil {
			return nil, err
		}
		teamID, teamName = team.ID, team.Name
	}

	muted := make(map[string]bool)
	if skipMuted && !explicitChannel {
		if g, err := a.gatherMyChannels(ctx, false); err == nil {
			for id, m := range g.members {
				if m.Muted() {
					muted[id] = true
				}
			}
		}
	}

	res, err := a.Client.SearchPosts(ctx, teamID, mm.SearchPostsRequest{
		Terms:      effectiveTerms,
		IsOrSearch: args.IsOrSearch,
		Page:       page,
		PerPage:    limit,
	})
	if err != nil {
		return nil, err
	}
	ordered := mm.OrderedPosts(res.Order, res.Posts)
	channelCache := make(map[string]*mm.Channel)
	channelAllowed := func(cid string) (*mm.Channel, bool) {
		if ch, ok := channelCache[cid]; ok {
			if ch == nil {
				return nil, false
			}
			return ch, true
		}
		ch, err := a.Client.GetChannel(ctx, cid)
		if err != nil {
			channelCache[cid] = nil
			return nil, false
		}
		if err := a.Guard.CheckChannel(ctx, ch); err != nil {
			channelCache[cid] = nil
			return nil, false
		}
		channelCache[cid] = ch
		return ch, true
	}

	kept := make([]*mm.Post, 0, len(ordered))
	filteredOut := 0
	skippedMuted := 0
	for _, p := range ordered {
		if channelFilter != nil && p.ChannelID != channelFilter.ID {
			filteredOut++
			continue
		}
		if skipMuted && !explicitChannel && muted[p.ChannelID] {
			skippedMuted++
			continue
		}
		if _, ok := channelAllowed(p.ChannelID); !ok {
			filteredOut++
			continue
		}
		kept = append(kept, p)
	}
	totalMatched := len(kept)
	truncated := totalMatched > limit
	if truncated {
		kept = kept[:limit]
	}
	matches := make(map[string][]string)
	if len(res.Matches) > 0 {
		for _, p := range kept {
			if m, ok := res.Matches[p.ID]; ok {
				matches[p.ID] = m
			}
		}
	}
	out := map[string]any{
		"posts": postsView(kept), "count": len(kept), "limit": limit, "page": page,
		"terms_effective": effectiveTerms, "is_or_search": args.IsOrSearch,
		"skip_muted": skipMuted && !explicitChannel,
		"truncated":  truncated, "has_more": truncated, "total_matched": totalMatched,
	}
	if len(matches) > 0 {
		out["matches"] = matches
	}
	if filteredOut > 0 {
		out["filtered_out"] = filteredOut
	}
	if skippedMuted > 0 {
		out["skipped_muted"] = skippedMuted
	}
	if teamID != "" {
		out["team_id"] = teamID
		out["team_name"] = teamName
	}
	if channelFilter != nil {
		out["channel_id"] = channelFilter.ID
		out["channel_name"] = channelFilter.Name
	}
	if capped {
		out["limit_capped"] = true
	}
	return out, nil
}

type editPostArgs struct {
	PostID  string `json:"post_id" jsonschema:"Post ID to edit"`
	Message string `json:"message" jsonschema:"New message text. Must not contain @all, @channel, or @here"`
}

func (a *App) toolEditPost(ctx context.Context, args editPostArgs) (any, error) {
	if err := a.Guard.CheckWrite(); err != nil {
		return nil, err
	}
	if err := a.Guard.ValidateMessage(args.Message, true); err != nil {
		return nil, err
	}
	post, ch, err := a.resolveAllowedPost(ctx, args.PostID)
	if err != nil {
		return nil, err
	}
	me, err := a.resolveMe(ctx)
	if err != nil {
		return nil, err
	}
	if post.UserID != me.ID {
		return nil, fmt.Errorf("refusing to edit post %s: you can only edit your own posts (post author %s, current user %s)", post.ID, post.UserID, me.ID)
	}
	if err := a.Guard.RecordWrite(); err != nil {
		return nil, err
	}
	updated, err := a.Client.UpdatePost(ctx, post.ID, args.Message)
	if err != nil {
		return nil, err
	}
	return map[string]any{"post": postView(updated), "channel_id": ch.ID}, nil
}

type deletePostArgs struct {
	PostID  string `json:"post_id" jsonschema:"Post ID to delete"`
	Confirm bool   `json:"confirm" jsonschema:"Must be true to confirm deleting this post"`
}

func (a *App) toolDeletePost(ctx context.Context, args deletePostArgs) (any, error) {
	if err := a.Guard.CheckDestructive(args.Confirm); err != nil {
		return nil, err
	}
	post, ch, err := a.resolveAllowedPost(ctx, args.PostID)
	if err != nil {
		return nil, err
	}
	if err := a.Guard.RecordWrite(); err != nil {
		return nil, err
	}
	if err := a.Client.DeletePost(ctx, post.ID); err != nil {
		return nil, err
	}
	return map[string]any{"deleted": true, "post_id": post.ID, "channel_id": ch.ID}, nil
}

type sendDMArgs struct {
	UserID      string         `json:"user_id,omitempty" jsonschema:"Target user ID; takes precedence over username"`
	Username    string         `json:"username,omitempty" jsonschema:"Target username (leading @ ignored)"`
	Message     string         `json:"message" jsonschema:"Message text. Must not contain @all, @channel, or @here"`
	Props       map[string]any `json:"props,omitempty" jsonschema:"Optional post props"`
	Attachments any            `json:"attachments,omitempty" jsonschema:"Optional Mattermost message attachments, merged into props.attachments"`
}

func (a *App) toolSendDM(ctx context.Context, args sendDMArgs) (any, error) {
	if err := a.Guard.CheckWrite(); err != nil {
		return nil, err
	}
	if err := a.Guard.ValidateMessage(args.Message, true); err != nil {
		return nil, err
	}
	if err := a.Guard.ValidateAttachments(args.Attachments); err != nil {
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
		return nil, fmt.Errorf("cannot send a direct message to yourself; use post_message in a channel instead")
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
	post, err := a.Client.CreatePost(ctx, mm.CreatePostRequest{
		ChannelID: ch.ID,
		Message:   args.Message,
		Props:     mergeProps(args.Props, args.Attachments),
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"post": postView(post), "channel": channelView(ch), "to": a.Guard.UserView(target)}, nil
}

type sendGroupMessageArgs struct {
	UserIDs     []string       `json:"user_ids,omitempty" jsonschema:"Distinct user IDs of the other participants (do not include yourself)"`
	Usernames   []string       `json:"usernames,omitempty" jsonschema:"Distinct usernames of the other participants (leading @ ignored; do not include yourself)"`
	Message     string         `json:"message" jsonschema:"Message text. Must not contain @all, @channel, or @here"`
	Props       map[string]any `json:"props,omitempty" jsonschema:"Optional post props"`
	Attachments any            `json:"attachments,omitempty" jsonschema:"Optional Mattermost message attachments, merged into props.attachments"`
}

func (a *App) toolSendGroupMessage(ctx context.Context, args sendGroupMessageArgs) (any, error) {
	if err := a.Guard.CheckWrite(); err != nil {
		return nil, err
	}
	if err := a.Guard.ValidateMessage(args.Message, true); err != nil {
		return nil, err
	}
	if err := a.Guard.ValidateAttachments(args.Attachments); err != nil {
		return nil, err
	}
	if len(args.UserIDs) == 0 && len(args.Usernames) == 0 {
		return nil, fmt.Errorf("provide 2 to 7 distinct other users via user_ids and/or usernames")
	}
	me, err := a.resolveMe(ctx)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	participants := make([]*mm.User, 0, len(args.UserIDs)+len(args.Usernames))
	for _, id := range args.UserIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		u, err := a.resolveUser(ctx, id, "")
		if err != nil {
			return nil, err
		}
		if u.ID == me.ID {
			return nil, fmt.Errorf("do not include your own account (%s) in user_ids; you are added to the group channel automatically", me.Username)
		}
		if !seen[u.ID] {
			seen[u.ID] = true
			participants = append(participants, u)
		}
	}
	for _, name := range args.Usernames {
		name = strings.TrimPrefix(strings.TrimSpace(name), "@")
		if name == "" {
			continue
		}
		u, err := a.resolveUser(ctx, "", name)
		if err != nil {
			return nil, err
		}
		if u.ID == me.ID {
			return nil, fmt.Errorf("do not include your own account (%s) in usernames; you are added to the group channel automatically", me.Username)
		}
		if !seen[u.ID] {
			seen[u.ID] = true
			participants = append(participants, u)
		}
	}
	if len(participants) < 2 || len(participants) > 7 {
		return nil, fmt.Errorf("group messages require 2 to 7 distinct other users (got %d)", len(participants))
	}
	names := make([]string, 0, len(participants))
	for _, u := range participants {
		names = append(names, u.Username)
	}
	if err := a.Guard.CheckGroupUsernames(ctx, names); err != nil {
		return nil, err
	}
	if err := a.Guard.RecordWrite(); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(participants)+1)
	ids = append(ids, me.ID)
	for _, u := range participants {
		ids = append(ids, u.ID)
	}
	ch, err := a.Client.CreateGroupChannel(ctx, ids)
	if err != nil {
		return nil, err
	}
	if err := a.Guard.CheckChannel(ctx, ch); err != nil {
		return nil, err
	}
	post, err := a.Client.CreatePost(ctx, mm.CreatePostRequest{
		ChannelID: ch.ID,
		Message:   args.Message,
		Props:     mergeProps(args.Props, args.Attachments),
	})
	if err != nil {
		return nil, err
	}
	participantViews := make([]map[string]any, 0, len(participants))
	for _, u := range participants {
		participantViews = append(participantViews, a.Guard.UserView(u))
	}
	return map[string]any{"post": postView(post), "channel": channelView(ch), "participants": participantViews}, nil
}

type postRefArgs struct {
	PostID string `json:"post_id" jsonschema:"Post ID"`
}

func (a *App) toolPinPost(ctx context.Context, args postRefArgs) (any, error) {
	if err := a.Guard.CheckWrite(); err != nil {
		return nil, err
	}
	post, ch, err := a.resolveAllowedPost(ctx, args.PostID)
	if err != nil {
		return nil, err
	}
	if err := a.Guard.RecordWrite(); err != nil {
		return nil, err
	}
	if err := a.Client.PinPost(ctx, post.ID); err != nil {
		return nil, err
	}
	return map[string]any{"pinned": true, "post_id": post.ID, "channel_id": ch.ID}, nil
}

func (a *App) toolUnpinPost(ctx context.Context, args postRefArgs) (any, error) {
	if err := a.Guard.CheckWrite(); err != nil {
		return nil, err
	}
	post, ch, err := a.resolveAllowedPost(ctx, args.PostID)
	if err != nil {
		return nil, err
	}
	if err := a.Guard.RecordWrite(); err != nil {
		return nil, err
	}
	if err := a.Client.UnpinPost(ctx, post.ID); err != nil {
		return nil, err
	}
	return map[string]any{"unpinned": true, "post_id": post.ID, "channel_id": ch.ID}, nil
}

type getPinnedPostsArgs struct {
	TeamChannelArgs
	Limit int `json:"limit,omitempty" jsonschema:"Maximum pinned posts to return (default 50, max 200)"`
}

func (a *App) toolGetPinnedPosts(ctx context.Context, args getPinnedPostsArgs) (any, error) {
	ch, err := a.resolveAllowedChannel(ctx, args.ChannelRef, args.TeamRef)
	if err != nil {
		return nil, err
	}
	limit, capped, err := limitValue(args.Limit, defaultLimit)
	if err != nil {
		return nil, err
	}
	pl, err := a.Client.GetPinnedPosts(ctx, ch.ID)
	if err != nil {
		return nil, err
	}
	ordered := mm.OrderedPosts(pl.Order, pl.Posts)
	total := len(ordered)
	truncated := total > limit
	if truncated {
		ordered = ordered[:limit]
	}
	out := map[string]any{
		"channel_id": ch.ID, "channel_name": ch.Name,
		"posts": postsView(ordered), "count": len(ordered), "total": total,
		"limit": limit, "truncated": truncated,
	}
	if capped {
		out["limit_capped"] = true
	}
	return out, nil
}

type getMentionsArgs struct {
	Since any `json:"since,omitempty" jsonschema:"Scan mentions since this time: RFC3339 timestamp or epoch milliseconds. Omit to scan unread mentions only."`
	Limit int `json:"limit,omitempty" jsonschema:"Maximum mentions to return (default 20, max 200)"`
}

type mentionCandidate struct {
	post     *mm.Post
	channel  *mm.Channel
	teamName string
	muted    bool
	unread   int64
	mentions int64
}

func (a *App) toolGetMentions(ctx context.Context, args getMentionsArgs) (any, error) {
	limit, capped, err := limitValue(args.Limit, 20)
	if err != nil {
		return nil, err
	}
	sinceMs, err := parseSinceMs(args.Since)
	if err != nil {
		return nil, err
	}
	me, err := a.resolveMe(ctx)
	if err != nil {
		return nil, err
	}
	g, err := a.gatherMyChannels(ctx, true)
	if err != nil {
		return nil, err
	}
	allowed := make([]*mm.Channel, 0, len(g.channels))
	for _, ch := range g.channels {
		if err := a.Guard.CheckChannel(ctx, ch); err != nil {
			continue
		}
		allowed = append(allowed, ch)
	}
	unreads := a.fetchUnreads(ctx, me.ID, allowed)
	fetchPerPage := limit * 3
	if fetchPerPage < 20 {
		fetchPerPage = 20
	}
	if fetchPerPage > maxLimit {
		fetchPerPage = maxLimit
	}

	var mu sync.Mutex
	var candidates []mentionCandidate
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for _, ch := range allowed {
		u := unreads[ch.ID]
		unread, mentionCount := int64(0), int64(0)
		if u != nil {
			unread, mentionCount = u.MsgCount, u.MentionCount
		} else if m, ok := g.members[ch.ID]; ok {
			mentionCount = m.MentionCount
			if ch.TotalMsgCount > m.MsgCount {
				unread = ch.TotalMsgCount - m.MsgCount
			}
		}
		// Without an explicit since, only channels reporting mention counts
		// are scanned.
		if sinceMs == 0 && mentionCount == 0 {
			continue
		}
		member, hasMember := g.members[ch.ID]
		if !hasMember {
			if m, ok := a.fetchChannelMember(ctx, ch, me.ID, g.members); ok {
				member, hasMember = m, true
			}
		}
		cutoff := sinceMs
		if cutoff == 0 {
			cutoff = member.LastViewedAt
		}
		if cutoff < 0 {
			cutoff = 0
		}
		wg.Add(1)
		go func(channel *mm.Channel, member mm.ChannelMember, hasMember bool, cutoffMs, unreadCnt, mentionCnt int64) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			pl, err := a.Client.GetChannelPosts(ctx, channel.ID, 0, fetchPerPage, cutoffMs, "")
			if err != nil {
				return
			}
			var found []*mm.Post
			for _, p := range mm.OrderedPosts(pl.Order, pl.Posts) {
				if p == nil || p.UserID == me.ID || strings.HasPrefix(p.Type, "system_") {
					continue
				}
				if sinceMs > 0 {
					if p.CreateAt < sinceMs {
						continue
					}
				} else if hasMember && member.LastViewedAt > 0 && p.CreateAt <= member.LastViewedAt {
					continue
				}
				if messageMentionsUser(p.Message, me.Username) || policy.FindForbiddenMention(p.Message) != "" {
					found = append(found, p)
				}
			}
			if len(found) == 0 {
				return
			}
			mu.Lock()
			for _, p := range found {
				candidates = append(candidates, mentionCandidate{
					post: p, channel: channel, teamName: g.teamNames[channel.TeamID],
					muted: member.Muted(), unread: unreadCnt, mentions: mentionCnt,
				})
			}
			mu.Unlock()
		}(ch, member, hasMember, cutoff, unread, mentionCount)
	}
	wg.Wait()

	// Deduplicate by post ID and sort newest first.
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].post.CreateAt != candidates[j].post.CreateAt {
			return candidates[i].post.CreateAt > candidates[j].post.CreateAt
		}
		return candidates[i].post.ID < candidates[j].post.ID
	})
	seen := make(map[string]bool, len(candidates))
	dedup := candidates[:0]
	for _, c := range candidates {
		if seen[c.post.ID] {
			continue
		}
		seen[c.post.ID] = true
		dedup = append(dedup, c)
	}
	totalFound := len(dedup)
	truncated := totalFound > limit
	if truncated {
		dedup = dedup[:limit]
	}
	views := make([]map[string]any, 0, len(dedup))
	for _, c := range dedup {
		entry := map[string]any{
			"post": postView(c.post),
			"channel": map[string]any{
				"id": c.channel.ID, "team_id": c.channel.TeamID, "team_name": c.teamName,
				"type": c.channel.Type, "name": c.channel.Name, "display_name": c.channel.DisplayName,
			},
			"muted":            c.muted,
			"channel_unread":   c.unread,
			"channel_mentions": c.mentions,
		}
		views = append(views, entry)
	}
	out := map[string]any{
		"mentions": views, "count": len(views), "total_found": totalFound,
		"limit": limit, "truncated": truncated, "since_ms": sinceMs,
	}
	if capped {
		out["limit_capped"] = true
	}
	return out, nil
}

type getDirectMessagesArgs struct {
	UserID       string `json:"user_id,omitempty" jsonschema:"Other user's ID; takes precedence over username"`
	Username     string `json:"username,omitempty" jsonschema:"Other user's username (leading @ ignored)"`
	Since        any    `json:"since,omitempty" jsonschema:"Only return posts at/after this time: RFC3339 timestamp or epoch milliseconds"`
	BeforePostID string `json:"before_post_id,omitempty" jsonschema:"Return posts before this post ID"`
	Limit        int    `json:"limit,omitempty" jsonschema:"Maximum posts to return (default 50, max 200)"`
}

func (a *App) toolGetDirectMessages(ctx context.Context, args getDirectMessagesArgs) (any, error) {
	limit, capped, err := limitValue(args.Limit, defaultLimit)
	if err != nil {
		return nil, err
	}
	sinceMs, err := parseSinceMs(args.Since)
	if err != nil {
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
		return nil, fmt.Errorf("cannot read a direct message conversation with yourself")
	}
	existing, err := a.dmChannelPlan(ctx, me.ID, target)
	if err != nil {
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
	before := strings.TrimSpace(args.BeforePostID)
	pl, err := a.Client.GetChannelPosts(ctx, ch.ID, 0, limit, sinceMs, before)
	if err != nil {
		return nil, err
	}
	ordered := mm.OrderedPosts(pl.Order, pl.Posts)
	total := len(ordered)
	truncated := total > limit
	if truncated {
		ordered = ordered[:limit]
	}
	out := map[string]any{
		"user": a.Guard.UserView(target), "channel": channelView(ch),
		"posts": postsView(ordered), "count": len(ordered), "limit": limit,
		"truncated": truncated, "has_more": truncated || pl.HasNext || pl.NextPostID != "" || pl.PrevPostID != "",
		"next_post_id": pl.NextPostID, "prev_post_id": pl.PrevPostID,
	}
	if before != "" {
		out["before_post_id"] = before
	}
	if sinceMs > 0 {
		out["since_ms"] = sinceMs
	}
	if capped {
		out["limit_capped"] = true
	}
	return out, nil
}

type reactionArgs struct {
	PostID    string `json:"post_id" jsonschema:"Post ID"`
	EmojiName string `json:"emoji_name" jsonschema:"Emoji name without colons (for example 'thumbsup')"`
}

func (a *App) toolAddReaction(ctx context.Context, args reactionArgs) (any, error) {
	if err := a.Guard.CheckWrite(); err != nil {
		return nil, err
	}
	emoji, err := normalizeEmojiName(args.EmojiName)
	if err != nil {
		return nil, err
	}
	post, ch, err := a.resolveAllowedPost(ctx, args.PostID)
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
	reaction, err := a.Client.AddReaction(ctx, mm.Reaction{UserID: me.ID, PostID: post.ID, EmojiName: emoji})
	if err != nil {
		return nil, err
	}
	return map[string]any{"reaction": reaction, "post_id": post.ID, "channel_id": ch.ID}, nil
}

func (a *App) toolRemoveReaction(ctx context.Context, args reactionArgs) (any, error) {
	if err := a.Guard.CheckWrite(); err != nil {
		return nil, err
	}
	emoji, err := normalizeEmojiName(args.EmojiName)
	if err != nil {
		return nil, err
	}
	post, ch, err := a.resolveAllowedPost(ctx, args.PostID)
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
	if err := a.Client.RemoveReaction(ctx, me.ID, post.ID, emoji); err != nil {
		if mm.StatusCode(err) == 404 {
			return map[string]any{
				"removed": false, "already_absent": true, "post_id": post.ID,
				"channel_id": ch.ID, "emoji_name": emoji,
			}, nil
		}
		return nil, err
	}
	return map[string]any{"removed": true, "already_absent": false, "post_id": post.ID, "channel_id": ch.ID, "emoji_name": emoji}, nil
}

func (a *App) toolListReactions(ctx context.Context, args postRefArgs) (any, error) {
	post, ch, err := a.resolveAllowedPost(ctx, args.PostID)
	if err != nil {
		return nil, err
	}
	reactions, err := a.Client.GetReactions(ctx, post.ID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"post_id": post.ID, "channel_id": ch.ID, "reactions": reactions, "count": len(reactions)}, nil
}
