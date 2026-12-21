package mm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func pageQuery(page, perPage int) url.Values {
	q := url.Values{}
	q.Set("page", strconv.Itoa(page))
	q.Set("per_page", strconv.Itoa(perPage))
	return q
}

// Ping checks server health via GET /api/v4/system/ping.
func (c *Client) Ping(ctx context.Context) (map[string]any, error) {
	var out map[string]any
	if err := c.doJSON(ctx, http.MethodGet, "/api/v4/system/ping", nil, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// ClientConfig fetches the public client configuration subset (server version).
func (c *Client) ClientConfig(ctx context.Context) (*ClientConfig, error) {
	q := url.Values{}
	q.Set("format", "old")
	var out ClientConfig
	if err := c.doJSON(ctx, http.MethodGet, "/api/v4/config/client", q, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) cacheUser(u *User) {
	if u == nil || u.ID == "" {
		return
	}
	now := c.now()
	c.userCache.Set("id:"+u.ID, u, c.cacheTTL, now)
	if u.Username != "" {
		c.userCache.Set("name:"+strings.ToLower(u.Username), u, c.cacheTTL, now)
	}
}

// Me returns the authenticated user (GET /api/v4/users/me), cached.
func (c *Client) Me(ctx context.Context) (*User, error) {
	now := c.now()
	if u, ok := c.meCache.Get("me", now); ok {
		return u, nil
	}
	var u User
	if err := c.doJSON(ctx, http.MethodGet, "/api/v4/users/me", nil, nil, &u); err != nil {
		return nil, err
	}
	if u.ID == "" {
		return nil, fmt.Errorf("Mattermost returned an empty user for /api/v4/users/me")
	}
	c.meCache.Set("me", &u, c.cacheTTL, now)
	c.cacheUser(&u)
	return &u, nil
}

// GetUser fetches a user by ID, cached.
func (c *Client) GetUser(ctx context.Context, userID string) (*User, error) {
	now := c.now()
	key := "id:" + userID
	if u, ok := c.userCache.Get(key, now); ok {
		return u, nil
	}
	var u User
	path := "/api/v4/users/" + url.PathEscape(userID)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &u); err != nil {
		return nil, err
	}
	c.cacheUser(&u)
	return &u, nil
}

// GetUserByUsername fetches a user by username, cached. A leading @ is ignored.
func (c *Client) GetUserByUsername(ctx context.Context, username string) (*User, error) {
	username = strings.TrimPrefix(strings.TrimSpace(username), "@")
	now := c.now()
	key := "name:" + strings.ToLower(username)
	if u, ok := c.userCache.Get(key, now); ok {
		return u, nil
	}
	var u User
	path := "/api/v4/users/username/" + url.PathEscape(username)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &u); err != nil {
		return nil, err
	}
	c.cacheUser(&u)
	return &u, nil
}

// GetTeam fetches a team by ID, cached.
func (c *Client) GetTeam(ctx context.Context, teamID string) (*Team, error) {
	now := c.now()
	key := "id:" + teamID
	if t, ok := c.teamCache.Get(key, now); ok {
		return t, nil
	}
	var t Team
	path := "/api/v4/teams/" + url.PathEscape(teamID)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &t); err != nil {
		return nil, err
	}
	c.cacheTeam(&t)
	return &t, nil
}

// GetTeamByName fetches a team by slug/name, cached.
func (c *Client) GetTeamByName(ctx context.Context, name string) (*Team, error) {
	now := c.now()
	key := "name:" + strings.ToLower(name)
	if t, ok := c.teamCache.Get(key, now); ok {
		return t, nil
	}
	var t Team
	path := "/api/v4/teams/name/" + url.PathEscape(name)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &t); err != nil {
		return nil, err
	}
	c.cacheTeam(&t)
	return &t, nil
}

func (c *Client) cacheTeam(t *Team) {
	if t == nil || t.ID == "" {
		return
	}
	now := c.now()
	c.teamCache.Set("id:"+t.ID, t, c.cacheTTL, now)
	if t.Name != "" {
		c.teamCache.Set("name:"+strings.ToLower(t.Name), t, c.cacheTTL, now)
	}
}

// GetMyTeams lists the authenticated user's teams.
func (c *Client) GetMyTeams(ctx context.Context) ([]Team, error) {
	var teams []Team
	if err := c.doJSON(ctx, http.MethodGet, "/api/v4/users/me/teams", nil, nil, &teams); err != nil {
		return nil, err
	}
	for i := range teams {
		t := teams[i]
		c.cacheTeam(&t)
	}
	return teams, nil
}

// GetMyChannels lists all team channels the authenticated user is a member of
// (GET /api/v4/users/me/channels). Direct/group messages are not included by
// Mattermost on this endpoint.
func (c *Client) GetMyChannels(ctx context.Context) ([]Channel, error) {
	var channels []Channel
	if err := c.doJSON(ctx, http.MethodGet, "/api/v4/users/me/channels", nil, nil, &channels); err != nil {
		return nil, err
	}
	for i := range channels {
		ch := channels[i]
		c.cacheChannel(&ch)
	}
	return channels, nil
}

// GetChannelsForTeamForUser lists the user's channels in one team.
func (c *Client) GetChannelsForTeamForUser(ctx context.Context, userID, teamID string) ([]Channel, error) {
	var channels []Channel
	path := fmt.Sprintf("/api/v4/users/%s/teams/%s/channels", url.PathEscape(userID), url.PathEscape(teamID))
	if err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &channels); err != nil {
		return nil, err
	}
	for i := range channels {
		ch := channels[i]
		c.cacheChannel(&ch)
	}
	return channels, nil
}

// GetChannelMembershipsForUser lists a user's channel memberships in a team,
// including mute notify properties and mention counts.
func (c *Client) GetChannelMembershipsForUser(ctx context.Context, userID, teamID string) ([]ChannelMember, error) {
	var members []ChannelMember
	path := fmt.Sprintf("/api/v4/users/%s/teams/%s/channels/members", url.PathEscape(userID), url.PathEscape(teamID))
	if err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &members); err != nil {
		return nil, err
	}
	return members, nil
}

// GetSidebarCategories fetches a user's sidebar categories for a team. It
// accepts both the legacy bare-array response and the newer
// {"categories": [...]} wrapper.
func (c *Client) GetSidebarCategories(ctx context.Context, userID, teamID string) ([]SidebarCategory, error) {
	path := fmt.Sprintf("/api/v4/users/%s/teams/%s/channels/categories", url.PathEscape(userID), url.PathEscape(teamID))
	var raw json.RawMessage
	if err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &raw); err != nil {
		return nil, err
	}
	trim := bytes.TrimSpace(raw)
	if len(trim) == 0 || bytes.Equal(trim, []byte("null")) {
		return nil, nil
	}
	if trim[0] == '[' {
		var cats []SidebarCategory
		if err := json.Unmarshal(trim, &cats); err != nil {
			return nil, fmt.Errorf("decode sidebar categories: %w", err)
		}
		return cats, nil
	}
	var wrapper struct {
		Categories []SidebarCategory `json:"categories"`
	}
	if err := json.Unmarshal(trim, &wrapper); err != nil {
		return nil, fmt.Errorf("decode sidebar categories: %w", err)
	}
	return wrapper.Categories, nil
}

func (c *Client) cacheChannel(ch *Channel) {
	if ch == nil || ch.ID == "" {
		return
	}
	now := c.now()
	c.channelCache.Set("id:"+ch.ID, ch, c.cacheTTL, now)
	if ch.TeamID != "" && ch.Name != "" {
		c.channelCache.Set("name:"+ch.TeamID+":"+strings.ToLower(ch.Name), ch, c.cacheTTL, now)
	}
}

// GetChannel fetches a channel by ID, cached.
func (c *Client) GetChannel(ctx context.Context, channelID string) (*Channel, error) {
	now := c.now()
	key := "id:" + channelID
	if ch, ok := c.channelCache.Get(key, now); ok {
		return ch, nil
	}
	var ch Channel
	path := "/api/v4/channels/" + url.PathEscape(channelID)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &ch); err != nil {
		return nil, err
	}
	c.cacheChannel(&ch)
	return &ch, nil
}

// GetChannelByName fetches a channel by team ID and channel name, cached.
func (c *Client) GetChannelByName(ctx context.Context, teamID, name string) (*Channel, error) {
	now := c.now()
	key := "name:" + teamID + ":" + strings.ToLower(name)
	if ch, ok := c.channelCache.Get(key, now); ok {
		return ch, nil
	}
	var ch Channel
	path := fmt.Sprintf("/api/v4/teams/%s/channels/name/%s", url.PathEscape(teamID), url.PathEscape(name))
	if err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &ch); err != nil {
		return nil, err
	}
	c.cacheChannel(&ch)
	return &ch, nil
}

// GetPublicChannelsForTeam lists public channels in a team.
func (c *Client) GetPublicChannelsForTeam(ctx context.Context, teamID string, page, perPage int) ([]Channel, error) {
	var channels []Channel
	path := fmt.Sprintf("/api/v4/teams/%s/channels", url.PathEscape(teamID))
	if err := c.doJSON(ctx, http.MethodGet, path, pageQuery(page, perPage), nil, &channels); err != nil {
		return nil, err
	}
	for i := range channels {
		ch := channels[i]
		c.cacheChannel(&ch)
	}
	return channels, nil
}

// CreateChannel creates a public ("O") or private ("P") channel.
func (c *Client) CreateChannel(ctx context.Context, req CreateChannelRequest) (*Channel, error) {
	var ch Channel
	if err := c.doJSON(ctx, http.MethodPost, "/api/v4/channels", nil, req, &ch); err != nil {
		return nil, err
	}
	c.cacheChannel(&ch)
	return &ch, nil
}

// ArchiveChannel archives (soft-deletes) a channel.
func (c *Client) ArchiveChannel(ctx context.Context, channelID string) error {
	path := "/api/v4/channels/" + url.PathEscape(channelID)
	if err := c.doJSON(ctx, http.MethodDelete, path, nil, nil, nil); err != nil {
		return err
	}
	c.channelCache.Clear()
	return nil
}

// GetChannelMembers lists channel members with pagination.
func (c *Client) GetChannelMembers(ctx context.Context, channelID string, page, perPage int) ([]ChannelMember, error) {
	var members []ChannelMember
	path := fmt.Sprintf("/api/v4/channels/%s/members", url.PathEscape(channelID))
	if err := c.doJSON(ctx, http.MethodGet, path, pageQuery(page, perPage), nil, &members); err != nil {
		return nil, err
	}
	return members, nil
}

// GetChannelMember fetches one channel membership record.
func (c *Client) GetChannelMember(ctx context.Context, channelID, userID string) (*ChannelMember, error) {
	var m ChannelMember
	path := fmt.Sprintf("/api/v4/channels/%s/members/%s", url.PathEscape(channelID), url.PathEscape(userID))
	if err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// AddChannelMember adds a user to a channel.
func (c *Client) AddChannelMember(ctx context.Context, channelID, userID string) (*ChannelMember, error) {
	var m ChannelMember
	path := fmt.Sprintf("/api/v4/channels/%s/members", url.PathEscape(channelID))
	if err := c.doJSON(ctx, http.MethodPost, path, nil, map[string]string{"user_id": userID}, &m); err != nil {
		return nil, err
	}
	return &m, nil
}

// RemoveChannelMember removes a user from a channel (also used to leave).
func (c *Client) RemoveChannelMember(ctx context.Context, channelID, userID string) error {
	path := fmt.Sprintf("/api/v4/channels/%s/members/%s", url.PathEscape(channelID), url.PathEscape(userID))
	return c.doJSON(ctx, http.MethodDelete, path, nil, nil, nil)
}

// MarkChannelsRead marks one or more channels as read for the user.
func (c *Client) MarkChannelsRead(ctx context.Context, userID string, channelIDs []string) error {
	path := fmt.Sprintf("/api/v4/channels/members/%s/mark_read", url.PathEscape(userID))
	return c.doJSON(ctx, http.MethodPost, path, nil, channelIDs, nil)
}

// GetChannelUnread fetches unread counts for one channel.
func (c *Client) GetChannelUnread(ctx context.Context, userID, channelID string) (*ChannelUnread, error) {
	var u ChannelUnread
	path := fmt.Sprintf("/api/v4/users/%s/channels/%s/unread", url.PathEscape(userID), url.PathEscape(channelID))
	if err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &u); err != nil {
		return nil, err
	}
	return &u, nil
}

// CreateDirectChannel creates (or returns the existing) direct message channel
// between the current user and another user.
func (c *Client) CreateDirectChannel(ctx context.Context, userIDs []string) (*Channel, error) {
	var ch Channel
	if err := c.doJSON(ctx, http.MethodPost, "/api/v4/channels/direct", nil, userIDs, &ch); err != nil {
		return nil, err
	}
	c.cacheChannel(&ch)
	return &ch, nil
}

// CreateGroupChannel creates (or returns the existing) group message channel.
func (c *Client) CreateGroupChannel(ctx context.Context, userIDs []string) (*Channel, error) {
	var ch Channel
	if err := c.doJSON(ctx, http.MethodPost, "/api/v4/channels/group", nil, userIDs, &ch); err != nil {
		return nil, err
	}
	c.cacheChannel(&ch)
	return &ch, nil
}

// CreatePost creates a post.
func (c *Client) CreatePost(ctx context.Context, req CreatePostRequest) (*Post, error) {
	var p Post
	if err := c.doJSON(ctx, http.MethodPost, "/api/v4/posts", nil, req, &p); err != nil {
		return nil, err
	}
	c.channelCache.Clear()
	return &p, nil
}

// GetPost fetches a single post.
func (c *Client) GetPost(ctx context.Context, postID string) (*Post, error) {
	var p Post
	path := "/api/v4/posts/" + url.PathEscape(postID)
	if err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// UpdatePost edits a post's message. Mattermost enforces permissions; the
// server additionally verifies ownership before calling this.
func (c *Client) UpdatePost(ctx context.Context, postID, message string) (*Post, error) {
	var p Post
	path := "/api/v4/posts/" + url.PathEscape(postID)
	body := map[string]any{"id": postID, "message": message}
	if err := c.doJSON(ctx, http.MethodPut, path, nil, body, &p); err != nil {
		return nil, err
	}
	c.channelCache.Clear()
	return &p, nil
}

// DeletePost deletes a post.
func (c *Client) DeletePost(ctx context.Context, postID string) error {
	path := "/api/v4/posts/" + url.PathEscape(postID)
	if err := c.doJSON(ctx, http.MethodDelete, path, nil, nil, nil); err != nil {
		return err
	}
	c.channelCache.Clear()
	return nil
}

// GetPostThread fetches a post thread. perPage <= 0 uses the server default.
func (c *Client) GetPostThread(ctx context.Context, postID string, perPage int) (*PostList, error) {
	var pl PostList
	q := url.Values{}
	if perPage > 0 {
		q.Set("perPage", strconv.Itoa(perPage))
	}
	path := "/api/v4/posts/" + url.PathEscape(postID) + "/thread"
	if err := c.doJSON(ctx, http.MethodGet, path, q, nil, &pl); err != nil {
		return nil, err
	}
	return &pl, nil
}

// GetChannelPosts fetches posts for a channel.
func (c *Client) GetChannelPosts(ctx context.Context, channelID string, page, perPage int, sinceMs int64, beforePostID string) (*PostList, error) {
	var pl PostList
	q := pageQuery(page, perPage)
	if sinceMs > 0 {
		q.Set("since", strconv.FormatInt(sinceMs, 10))
	}
	if beforePostID != "" {
		q.Set("before", beforePostID)
	}
	path := "/api/v4/channels/" + url.PathEscape(channelID) + "/posts"
	if err := c.doJSON(ctx, http.MethodGet, path, q, nil, &pl); err != nil {
		return nil, err
	}
	return &pl, nil
}

// GetPinnedPosts fetches pinned posts for a channel.
func (c *Client) GetPinnedPosts(ctx context.Context, channelID string) (*PostList, error) {
	var pl PostList
	path := "/api/v4/channels/" + url.PathEscape(channelID) + "/pinned"
	if err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &pl); err != nil {
		return nil, err
	}
	return &pl, nil
}

// SearchPosts searches posts. When teamID is empty it searches across all teams.
func (c *Client) SearchPosts(ctx context.Context, teamID string, req SearchPostsRequest) (*SearchPostsResult, error) {
	var out SearchPostsResult
	path := "/api/v4/posts/search"
	if teamID != "" {
		path = "/api/v4/teams/" + url.PathEscape(teamID) + "/posts/search"
	}
	if err := c.doJSON(ctx, http.MethodPost, path, nil, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PinPost pins a post.
func (c *Client) PinPost(ctx context.Context, postID string) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v4/posts/"+url.PathEscape(postID)+"/pin", nil, nil, nil)
}

// UnpinPost unpins a post.
func (c *Client) UnpinPost(ctx context.Context, postID string) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v4/posts/"+url.PathEscape(postID)+"/unpin", nil, nil, nil)
}

// GetReactions lists reactions on a post.
func (c *Client) GetReactions(ctx context.Context, postID string) ([]Reaction, error) {
	var reactions []Reaction
	path := "/api/v4/posts/" + url.PathEscape(postID) + "/reactions"
	if err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &reactions); err != nil {
		return nil, err
	}
	return reactions, nil
}

// AddReaction adds a reaction.
func (c *Client) AddReaction(ctx context.Context, r Reaction) (*Reaction, error) {
	var out Reaction
	if err := c.doJSON(ctx, http.MethodPost, "/api/v4/reactions", nil, r, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RemoveReaction removes a user's reaction from a post.
func (c *Client) RemoveReaction(ctx context.Context, userID, postID, emojiName string) error {
	path := fmt.Sprintf("/api/v4/users/%s/posts/%s/reactions/%s", url.PathEscape(userID), url.PathEscape(postID), url.PathEscape(emojiName))
	return c.doJSON(ctx, http.MethodDelete, path, nil, nil, nil)
}

// GetTeamMembers lists team members with pagination.
func (c *Client) GetTeamMembers(ctx context.Context, teamID string, page, perPage int) ([]TeamMember, error) {
	var members []TeamMember
	path := "/api/v4/teams/" + url.PathEscape(teamID) + "/members"
	if err := c.doJSON(ctx, http.MethodGet, path, pageQuery(page, perPage), nil, &members); err != nil {
		return nil, err
	}
	return members, nil
}

// SearchUsers searches users with optional team/channel filters.
func (c *Client) SearchUsers(ctx context.Context, req SearchUsersRequest) ([]User, error) {
	var users []User
	if err := c.doJSON(ctx, http.MethodPost, "/api/v4/users/search", nil, req, &users); err != nil {
		return nil, err
	}
	return users, nil
}

// GetUserStatus fetches a user's presence status.
func (c *Client) GetUserStatus(ctx context.Context, userID string) (*Status, error) {
	var st Status
	path := "/api/v4/users/" + url.PathEscape(userID) + "/status"
	if err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

// UpdateUserStatus updates a user's presence status.
func (c *Client) UpdateUserStatus(ctx context.Context, userID, status string, dndEndTime int64) (*Status, error) {
	var st Status
	body := map[string]any{"user_id": userID, "status": status}
	if dndEndTime > 0 {
		body["dnd_end_time"] = dndEndTime
	}
	path := "/api/v4/users/" + url.PathEscape(userID) + "/status"
	if err := c.doJSON(ctx, http.MethodPut, path, nil, body, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

// UpdateCustomStatus sets the user's custom status.
func (c *Client) UpdateCustomStatus(ctx context.Context, userID string, req CustomStatusRequest) error {
	path := "/api/v4/users/" + url.PathEscape(userID) + "/status/custom"
	return c.doJSON(ctx, http.MethodPut, path, nil, req, nil)
}

// UploadFile uploads one file to Mattermost using multipart/form-data.
func (c *Client) UploadFile(ctx context.Context, channelID, filename string, content []byte) (*UploadResponse, error) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	part, err := mw.CreateFormFile("files", filename)
	if err != nil {
		return nil, fmt.Errorf("build upload form: %w", err)
	}
	if _, err := part.Write(content); err != nil {
		return nil, fmt.Errorf("write upload form: %w", err)
	}
	if channelID != "" {
		if err := mw.WriteField("channel_id", channelID); err != nil {
			return nil, fmt.Errorf("write upload channel: %w", err)
		}
	}
	if err := mw.Close(); err != nil {
		return nil, fmt.Errorf("close upload form: %w", err)
	}
	q := url.Values{}
	if channelID != "" {
		q.Set("channel_id", channelID)
	}
	var out UploadResponse
	if err := c.doBytes(ctx, http.MethodPost, "/api/v4/files", q, buf.Bytes(), mw.FormDataContentType(), &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// GetFileInfo fetches file metadata.
func (c *Client) GetFileInfo(ctx context.Context, fileID string) (*FileInfo, error) {
	var fi FileInfo
	path := "/api/v4/files/" + url.PathEscape(fileID) + "/info"
	if err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &fi); err != nil {
		return nil, err
	}
	return &fi, nil
}

// GetFileLink fetches the public link for a file.
func (c *Client) GetFileLink(ctx context.Context, fileID string) (string, error) {
	var out struct {
		Link string `json:"link"`
	}
	path := "/api/v4/files/" + url.PathEscape(fileID) + "/link"
	if err := c.doJSON(ctx, http.MethodGet, path, nil, nil, &out); err != nil {
		return "", err
	}
	return out.Link, nil
}

// GetFileStream opens a streaming download for a file. The caller must close
// the response body.
func (c *Client) GetFileStream(ctx context.Context, fileID string) (*http.Response, error) {
	return c.getStream(ctx, "/api/v4/files/"+url.PathEscape(fileID), "*/*")
}

// ListBookmarks lists channel bookmarks, optionally changed since a timestamp.
func (c *Client) ListBookmarks(ctx context.Context, channelID string, since int64) ([]ChannelBookmark, error) {
	var out []ChannelBookmark
	q := url.Values{}
	if since > 0 {
		q.Set("bookmarks_since", strconv.FormatInt(since, 10))
	}
	path := "/api/v4/channels/" + url.PathEscape(channelID) + "/bookmarks"
	if err := c.doJSON(ctx, http.MethodGet, path, q, nil, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// CreateBookmark creates a channel bookmark.
func (c *Client) CreateBookmark(ctx context.Context, channelID string, body map[string]any) (*ChannelBookmark, error) {
	var out ChannelBookmark
	path := "/api/v4/channels/" + url.PathEscape(channelID) + "/bookmarks"
	if err := c.doJSON(ctx, http.MethodPost, path, nil, body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateBookmark patches a channel bookmark.
func (c *Client) UpdateBookmark(ctx context.Context, channelID, bookmarkID string, body map[string]any) (*BookmarkUpdateResponse, error) {
	var out BookmarkUpdateResponse
	path := fmt.Sprintf("/api/v4/channels/%s/bookmarks/%s", url.PathEscape(channelID), url.PathEscape(bookmarkID))
	if err := c.doJSON(ctx, http.MethodPatch, path, nil, body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DeleteBookmark deletes a channel bookmark.
func (c *Client) DeleteBookmark(ctx context.Context, channelID, bookmarkID string) (*ChannelBookmark, error) {
	var out ChannelBookmark
	path := fmt.Sprintf("/api/v4/channels/%s/bookmarks/%s", url.PathEscape(channelID), url.PathEscape(bookmarkID))
	if err := c.doJSON(ctx, http.MethodDelete, path, nil, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UpdateBookmarkSortOrder updates a bookmark's sort order and returns the
// channel's bookmarks in their new order.
func (c *Client) UpdateBookmarkSortOrder(ctx context.Context, channelID, bookmarkID string, sortOrder int64) ([]ChannelBookmark, error) {
	var out []ChannelBookmark
	path := fmt.Sprintf("/api/v4/channels/%s/bookmarks/%s/sort_order", url.PathEscape(channelID), url.PathEscape(bookmarkID))
	if err := c.doJSON(ctx, http.MethodPost, path, nil, sortOrder, &out); err != nil {
		return nil, err
	}
	return out, nil
}
