package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/nizarcan/mattermost-mcp/internal/mm"
)

const (
	defaultLimit = 50
	maxLimit     = 200
)

type EmptyArgs struct{}

// TeamRef identifies a team by ID (preferred) or slug/name.
type TeamRef struct {
	TeamID   string `json:"team_id,omitempty" jsonschema:"Team ID; takes precedence over team_name"`
	TeamName string `json:"team_name,omitempty" jsonschema:"Team slug/name (for example 'eng')"`
}

// ChannelRef identifies a channel by ID (preferred) or name.
type ChannelRef struct {
	ChannelID   string `json:"channel_id,omitempty" jsonschema:"Channel ID; takes precedence over channel_name"`
	ChannelName string `json:"channel_name,omitempty" jsonschema:"Channel slug/name (for example 'town-square'); with no team, the default team or a unique match across your channels is used"`
}

// TeamChannelArgs is embedded in channel-scoped tool arguments.
type TeamChannelArgs struct {
	ChannelRef
	TeamRef
}

func (a *App) resolveMe(ctx context.Context) (*mm.User, error) {
	return a.Client.Me(ctx)
}

func (a *App) availableTeamNames(ctx context.Context) []string {
	teams, err := a.Client.GetMyTeams(ctx)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(teams))
	for i := range teams {
		if err := a.Guard.CheckTeam(ctx, &teams[i]); err != nil {
			continue
		}
		names = append(names, teams[i].Name)
	}
	sort.Strings(names)
	if len(names) > 25 {
		names = append(names[:25], "...")
	}
	return names
}

func (a *App) resolveTeam(ctx context.Context, ref TeamRef) (*mm.Team, error) {
	if ref.TeamID != "" {
		team, err := a.Client.GetTeam(ctx, ref.TeamID)
		if err != nil {
			if mm.IsNotFound(err) {
				if names := a.availableTeamNames(ctx); len(names) > 0 {
					return nil, fmt.Errorf("team %q not found (%v); available teams: %s", ref.TeamID, err, strings.Join(names, ", "))
				}
			}
			return nil, err
		}
		return team, nil
	}
	if ref.TeamName != "" {
		team, err := a.Client.GetTeamByName(ctx, strings.TrimPrefix(strings.TrimSpace(ref.TeamName), "~"))
		if err != nil {
			if mm.IsNotFound(err) {
				if names := a.availableTeamNames(ctx); len(names) > 0 {
					return nil, fmt.Errorf("team %q not found (%v); available teams: %s", ref.TeamName, err, strings.Join(names, ", "))
				}
			}
			return nil, err
		}
		return team, nil
	}
	if a.Cfg.DefaultTeamID != "" {
		return a.Client.GetTeam(ctx, a.Cfg.DefaultTeamID)
	}
	return nil, fmt.Errorf("team_id or team_name is required (no default team is configured)")
}

func (a *App) accessibleChannelNames(ctx context.Context, teamID string) []string {
	me, err := a.resolveMe(ctx)
	if err != nil {
		return nil
	}
	seen := make(map[string]struct{})
	var names []string
	add := func(ch *mm.Channel, teamName string) {
		if _, ok := seen[ch.ID]; ok {
			return
		}
		seen[ch.ID] = struct{}{}
		if err := a.Guard.CheckChannel(ctx, ch); err != nil {
			return
		}
		label := ch.Name
		if teamName != "" {
			label = teamName + "/" + ch.Name
		}
		names = append(names, label)
	}
	if teamID != "" {
		channels, err := a.Client.GetChannelsForTeamForUser(ctx, me.ID, teamID)
		if err != nil {
			return nil
		}
		for i := range channels {
			add(&channels[i], "")
		}
	} else {
		teams, _ := a.Client.GetMyTeams(ctx)
		teamNames := make(map[string]string, len(teams))
		for _, t := range teams {
			teamNames[t.ID] = t.Name
		}
		for i := range teams {
			channels, err := a.Client.GetChannelsForTeamForUser(ctx, me.ID, teams[i].ID)
			if err != nil {
				continue
			}
			for j := range channels {
				add(&channels[j], teamNames[channels[j].TeamID])
			}
		}
	}
	sort.Strings(names)
	if len(names) > 30 {
		names = append(names[:30], fmt.Sprintf("... (%d more)", len(names)-30))
	}
	return names
}

// resolveChannel resolves a ChannelRef to a full channel object. It does not
// enforce the allowlist; callers must call Guard.CheckChannel (or use
// resolveAllowedChannel). ID wins when both channel_id and channel_name are set.
func (a *App) resolveChannel(ctx context.Context, cref ChannelRef, tref TeamRef) (*mm.Channel, error) {
	if cref.ChannelID != "" {
		ch, err := a.Client.GetChannel(ctx, cref.ChannelID)
		if err != nil {
			return nil, fmt.Errorf("channel %q: %w", cref.ChannelID, err)
		}
		return ch, nil
	}
	name := strings.TrimSpace(cref.ChannelName)
	if name == "" {
		return nil, fmt.Errorf("channel_id or channel_name is required")
	}
	name = strings.TrimPrefix(name, "~")

	explicitTeam := tref.TeamID != "" || tref.TeamName != ""
	var team *mm.Team
	var err error
	if explicitTeam {
		team, err = a.resolveTeam(ctx, tref)
		if err != nil {
			return nil, err
		}
	} else if a.Cfg.DefaultTeamID != "" {
		team, err = a.resolveTeam(ctx, TeamRef{})
		if err != nil {
			return nil, err
		}
	}
	if team != nil {
		ch, err := a.Client.GetChannelByName(ctx, team.ID, name)
		if err == nil {
			return ch, nil
		}
		if mm.IsNotFound(err) {
			names := a.accessibleChannelNames(ctx, team.ID)
			if len(names) == 0 {
				return nil, fmt.Errorf("channel %q not found in team %q (%v); no accessible channels are available", name, team.Name, err)
			}
			return nil, fmt.Errorf("channel %q not found in team %q (%v); available channels: %s", name, team.Name, err, strings.Join(names, ", "))
		}
		return nil, err
	}

	// No team specified and no default team: find the channel by name across
	// the user's channels.
	channels, err := a.Client.GetMyChannels(ctx)
	if err != nil {
		return nil, fmt.Errorf("resolve channel %q: %w", name, err)
	}
	var matches []*mm.Channel
	for i := range channels {
		if strings.EqualFold(channels[i].Name, name) {
			matches = append(matches, &channels[i])
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		names := a.accessibleChannelNames(ctx, "")
		if len(names) == 0 {
			return nil, fmt.Errorf("channel %q not found; no accessible channels are available", name)
		}
		return nil, fmt.Errorf("channel %q not found; available channels: %s", name, strings.Join(names, ", "))
	default:
		labels := make([]string, 0, len(matches))
		for _, ch := range matches {
			label := ch.Name
			if t, err := a.Client.GetTeam(ctx, ch.TeamID); err == nil && t.Name != "" {
				label = t.Name + "/" + ch.Name
			}
			labels = append(labels, label)
		}
		sort.Strings(labels)
		return nil, fmt.Errorf("channel name %q is ambiguous across teams; specify team_id/team_name or channel_id; matches: %s", name, strings.Join(labels, ", "))
	}
}

func (a *App) resolveAllowedChannel(ctx context.Context, cref ChannelRef, tref TeamRef) (*mm.Channel, error) {
	ch, err := a.resolveChannel(ctx, cref, tref)
	if err != nil {
		return nil, err
	}
	if err := a.Guard.CheckChannel(ctx, ch); err != nil {
		return nil, err
	}
	return ch, nil
}

func (a *App) resolveAllowedTeam(ctx context.Context, ref TeamRef) (*mm.Team, error) {
	team, err := a.resolveTeam(ctx, ref)
	if err != nil {
		return nil, err
	}
	if err := a.Guard.CheckTeam(ctx, team); err != nil {
		return nil, err
	}
	return team, nil
}

// resolveAllowedPost fetches a post, resolves its channel, and enforces the
// channel allowlist.
func (a *App) resolveAllowedPost(ctx context.Context, postID string) (*mm.Post, *mm.Channel, error) {
	postID = strings.TrimSpace(postID)
	if postID == "" {
		return nil, nil, fmt.Errorf("post_id is required")
	}
	post, err := a.Client.GetPost(ctx, postID)
	if err != nil {
		return nil, nil, fmt.Errorf("post %q: %w", postID, err)
	}
	if post.ChannelID == "" {
		return nil, nil, fmt.Errorf("post %q has no channel_id", postID)
	}
	ch, err := a.Client.GetChannel(ctx, post.ChannelID)
	if err != nil {
		return nil, nil, fmt.Errorf("resolve channel %s for post %s: %w", post.ChannelID, postID, err)
	}
	if err := a.Guard.CheckChannel(ctx, ch); err != nil {
		return nil, nil, err
	}
	return post, ch, nil
}

// dmChannelPlan checks whether a DM with target is allowed. It returns an
// existing allowlisted DM channel (for channel-ID-only allowlists), or
// (nil, nil) when the @username/* allowlist permits creating/fetching the DM.
func (a *App) dmChannelPlan(ctx context.Context, meID string, target *mm.User) (*mm.Channel, error) {
	preErr := a.Guard.CheckDMUsername(ctx, target.Username)
	if preErr == nil {
		return nil, nil
	}
	if len(a.Guard.Allowlist().ChannelIDs) > 0 {
		if g, err := a.gatherMyChannels(ctx, true); err == nil {
			for _, ch := range g.channels {
				if ch.Type != "D" {
					continue
				}
				parts := strings.Split(ch.Name, "__")
				if len(parts) != 2 {
					continue
				}
				if !((parts[0] == meID && parts[1] == target.ID) || (parts[0] == target.ID && parts[1] == meID)) {
					continue
				}
				if cerr := a.Guard.CheckChannel(ctx, ch); cerr == nil {
					return ch, nil
				}
			}
		}
	}
	return nil, preErr
}

// resolveUser resolves user_id or username; ID wins. Leading @ is ignored.
func (a *App) resolveUser(ctx context.Context, userID, username string) (*mm.User, error) {
	if strings.TrimSpace(userID) != "" {
		u, err := a.Client.GetUser(ctx, strings.TrimSpace(userID))
		if err != nil {
			return nil, fmt.Errorf("user %q: %w", userID, err)
		}
		return u, nil
	}
	username = strings.TrimPrefix(strings.TrimSpace(username), "@")
	if username == "" {
		return nil, fmt.Errorf("user_id or username is required")
	}
	u, err := a.Client.GetUserByUsername(ctx, username)
	if err != nil {
		if mm.IsNotFound(err) {
			return nil, fmt.Errorf("user %q not found: %w", "@"+username, err)
		}
		return nil, err
	}
	return u, nil
}

func limitValue(requested, def int) (limit int, capped bool, err error) {
	if requested < 0 {
		return 0, false, fmt.Errorf("limit must be 0 or greater")
	}
	if requested == 0 {
		return def, false, nil
	}
	if requested > maxLimit {
		return maxLimit, true, nil
	}
	return requested, false, nil
}

func pageValue(page int) (int, error) {
	if page < 0 {
		return 0, fmt.Errorf("page must be 0 or greater")
	}
	return page, nil
}

// parseSinceMs accepts RFC3339/RFC3339Nano strings, numeric strings, or JSON
// numbers representing epoch milliseconds.
func parseSinceMs(v any) (int64, error) {
	if v == nil {
		return 0, nil
	}
	switch t := v.(type) {
	case float64:
		if t < 0 || t != float64(int64(t)) {
			return 0, fmt.Errorf("since must be a non-negative epoch-millisecond number or RFC3339 string")
		}
		return int64(t), nil
	case json.Number:
		n, err := strconv.ParseInt(t.String(), 10, 64)
		if err != nil || n < 0 {
			return 0, fmt.Errorf("since must be a non-negative epoch-millisecond number or RFC3339 string")
		}
		return n, nil
	case int64:
		if t < 0 {
			return 0, fmt.Errorf("since must be non-negative")
		}
		return t, nil
	case int:
		if t < 0 {
			return 0, fmt.Errorf("since must be non-negative")
		}
		return int64(t), nil
	case string:
		s := strings.TrimSpace(t)
		if s == "" {
			return 0, nil
		}
		if n, err := strconv.ParseInt(s, 10, 64); err == nil {
			if n < 0 {
				return 0, fmt.Errorf("since must be non-negative")
			}
			return n, nil
		}
		for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
			if ts, err := time.Parse(layout, s); err == nil {
				if ts.UnixMilli() < 0 {
					return 0, fmt.Errorf("since must not be before 1970")
				}
				return ts.UnixMilli(), nil
			}
		}
		return 0, fmt.Errorf("invalid since %q: use RFC3339 (for example 2026-01-02T15:04:05Z) or epoch milliseconds", s)
	default:
		return 0, fmt.Errorf("since must be an RFC3339 string or epoch milliseconds")
	}
}

func mergeProps(props map[string]any, attachments any) map[string]any {
	if attachments == nil {
		return props
	}
	out := make(map[string]any, len(props)+1)
	for k, v := range props {
		out[k] = v
	}
	out["attachments"] = attachments
	return out
}

func normalizeEmojiName(name string) (string, error) {
	s := strings.TrimSpace(name)
	s = strings.Trim(s, ":")
	if s == "" {
		return "", fmt.Errorf("emoji_name is required")
	}
	if strings.ContainsAny(s, " \t\r\n/:") {
		return "", fmt.Errorf("invalid emoji_name %q: pass the emoji name without colons or spaces (for example 'thumbsup')", name)
	}
	return s, nil
}

var mentionUserNameRE = regexp.MustCompile(`(?i)(^|[^a-z0-9_])@([a-z0-9._-]+)([^a-z0-9_]|$)`)

func messageMentionsUser(message, username string) bool {
	if username == "" {
		return false
	}
	needle := "@" + strings.ToLower(username)
	if !strings.Contains(strings.ToLower(message), needle) {
		return false
	}
	for _, m := range mentionUserNameRE.FindAllStringSubmatch(message, -1) {
		if len(m) >= 3 && strings.EqualFold(m[2], username) {
			return true
		}
	}
	return false
}

func teamView(t *mm.Team) map[string]any {
	if t == nil {
		return nil
	}
	m := map[string]any{
		"id":           t.ID,
		"name":         t.Name,
		"display_name": t.DisplayName,
	}
	if t.Description != "" {
		m["description"] = t.Description
	}
	if t.Type != "" {
		m["type"] = t.Type
	}
	if t.CreateAt > 0 {
		m["create_at"] = t.CreateAt
	}
	if t.UpdateAt > 0 {
		m["update_at"] = t.UpdateAt
	}
	m["allow_open_invite"] = t.AllowOpenInvite
	return m
}

func channelView(ch *mm.Channel) map[string]any {
	if ch == nil {
		return nil
	}
	return map[string]any{
		"id":              ch.ID,
		"team_id":         ch.TeamID,
		"type":            ch.Type,
		"name":            ch.Name,
		"display_name":    ch.DisplayName,
		"header":          ch.Header,
		"purpose":         ch.Purpose,
		"last_post_at":    ch.LastPostAt,
		"total_msg_count": ch.TotalMsgCount,
		"creator_id":      ch.CreatorID,
		"create_at":       ch.CreateAt,
		"update_at":       ch.UpdateAt,
	}
}

func postView(p *mm.Post) map[string]any {
	if p == nil {
		return nil
	}
	m := map[string]any{
		"id":         p.ID,
		"create_at":  p.CreateAt,
		"update_at":  p.UpdateAt,
		"delete_at":  p.DeleteAt,
		"edit_at":    p.EditAt,
		"user_id":    p.UserID,
		"channel_id": p.ChannelID,
		"message":    p.Message,
		"type":       p.Type,
		"is_pinned":  p.IsPinned,
	}
	if p.RootID != "" {
		m["root_id"] = p.RootID
	}
	if len(p.FileIDs) > 0 {
		m["file_ids"] = p.FileIDs
	}
	if len(p.Props) > 0 {
		m["props"] = p.Props
	}
	if p.ReplyCount > 0 {
		m["reply_count"] = p.ReplyCount
	}
	if p.LastReplyAt > 0 {
		m["last_reply_at"] = p.LastReplyAt
	}
	return m
}

func postsView(posts []*mm.Post) []map[string]any {
	out := make([]map[string]any, 0, len(posts))
	for _, p := range posts {
		out = append(out, postView(p))
	}
	return out
}

func memberView(m *mm.ChannelMember) map[string]any {
	out := map[string]any{
		"channel_id":    m.ChannelID,
		"user_id":       m.UserID,
		"roles":         m.Roles,
		"msg_count":     m.MsgCount,
		"mention_count": m.MentionCount,
	}
	if m.LastViewedAt > 0 {
		out["last_viewed_at"] = m.LastViewedAt
	}
	if len(m.NotifyProps) > 0 {
		out["notify_props"] = m.NotifyProps
	}
	return out
}

func fileInfoView(fi *mm.FileInfo) map[string]any {
	if fi == nil {
		return nil
	}
	out := map[string]any{
		"id":        fi.ID,
		"user_id":   fi.UserID,
		"name":      fi.Name,
		"size":      fi.Size,
		"extension": fi.Extension,
		"mime_type": fi.MimeType,
	}
	if fi.PostID != "" {
		out["post_id"] = fi.PostID
	}
	if fi.ChannelID != "" {
		out["channel_id"] = fi.ChannelID
	}
	if fi.CreateAt > 0 {
		out["create_at"] = fi.CreateAt
	}
	if fi.Width > 0 {
		out["width"] = fi.Width
	}
	if fi.Height > 0 {
		out["height"] = fi.Height
	}
	return out
}

// bookmarkHint preserves the original Mattermost API error verbatim and adds
// a short hint when bookmarks appear to be unsupported or license-gated.
func bookmarkHint(err error) error {
	if err == nil {
		return nil
	}
	var ae *mm.APIError
	if !errors.As(err, &ae) {
		return err
	}
	low := strings.ToLower(ae.Message + " " + ae.DetailedError + " " + ae.ID)
	hint := false
	switch ae.StatusCode {
	case 404, 405, 501:
		hint = true
	}
	for _, kw := range []string{"bookmark", "license", "enterprise", "entry", "edition", "plan", "not available", "not supported", "feature"} {
		if strings.Contains(low, kw) {
			hint = true
			break
		}
	}
	if !hint {
		return err
	}
	return fmt.Errorf("%w (channel bookmarks require Mattermost Entry or higher with channel bookmarks enabled; this server may not support or license the feature)", err)
}

func (a *App) checkFileChannel(ctx context.Context, fi *mm.FileInfo) error {
	if fi == nil {
		return nil
	}
	if fi.PostID != "" {
		_, _, err := a.resolveAllowedPost(ctx, fi.PostID)
		return err
	}
	if fi.ChannelID != "" {
		ch, err := a.Client.GetChannel(ctx, fi.ChannelID)
		if err != nil {
			return err
		}
		return a.Guard.CheckChannel(ctx, ch)
	}
	return nil
}
