// Package mm implements a resilient Mattermost REST API v4 client.
package mm

// User is the subset of the Mattermost user object used by this server.
type User struct {
	ID        string         `json:"id"`
	CreateAt  int64          `json:"create_at,omitempty"`
	UpdateAt  int64          `json:"update_at,omitempty"`
	DeleteAt  int64          `json:"delete_at,omitempty"`
	Username  string         `json:"username"`
	FirstName string         `json:"first_name,omitempty"`
	LastName  string         `json:"last_name,omitempty"`
	Nickname  string         `json:"nickname,omitempty"`
	Email     string         `json:"email,omitempty"`
	Roles     string         `json:"roles,omitempty"`
	IsBot     bool           `json:"is_bot,omitempty"`
	Props     map[string]any `json:"props,omitempty"`
}

// Team is the subset of the Mattermost team object used by this server.
type Team struct {
	ID              string `json:"id"`
	CreateAt        int64  `json:"create_at,omitempty"`
	UpdateAt        int64  `json:"update_at,omitempty"`
	DeleteAt        int64  `json:"delete_at,omitempty"`
	DisplayName     string `json:"display_name"`
	Name            string `json:"name"`
	Description     string `json:"description,omitempty"`
	Type            string `json:"type,omitempty"`
	AllowOpenInvite bool   `json:"allow_open_invite,omitempty"`
}

// Channel is the subset of the Mattermost channel object used by this server.
type Channel struct {
	ID            string `json:"id"`
	CreateAt      int64  `json:"create_at,omitempty"`
	UpdateAt      int64  `json:"update_at,omitempty"`
	DeleteAt      int64  `json:"delete_at,omitempty"`
	TeamID        string `json:"team_id"`
	Type          string `json:"type"`
	DisplayName   string `json:"display_name"`
	Name          string `json:"name"`
	Header        string `json:"header,omitempty"`
	Purpose       string `json:"purpose,omitempty"`
	LastPostAt    int64  `json:"last_post_at,omitempty"`
	TotalMsgCount int64  `json:"total_msg_count,omitempty"`
	CreatorID     string `json:"creator_id,omitempty"`
}

// ChannelMember is a channel membership record, including per-user notify
// properties such as mark_unread="mention" (the muted-channel marker).
type ChannelMember struct {
	ChannelID    string            `json:"channel_id"`
	UserID       string            `json:"user_id"`
	Roles        string            `json:"roles,omitempty"`
	LastViewedAt int64             `json:"last_viewed_at,omitempty"`
	MsgCount     int64             `json:"msg_count"`
	MentionCount int64             `json:"mention_count"`
	NotifyProps  map[string]string `json:"notify_props,omitempty"`
	LastUpdateAt int64             `json:"last_update_at,omitempty"`
}

// Muted reports whether the channel is muted for this user. Mattermost marks
// a muted channel by setting mark_unread to "mention".
func (m ChannelMember) Muted() bool {
	return m.NotifyProps != nil && m.NotifyProps["mark_unread"] == "mention"
}

// SidebarCategory is a user's sidebar category for a team.
type SidebarCategory struct {
	ID          string   `json:"id"`
	UserID      string   `json:"user_id"`
	TeamID      string   `json:"team_id"`
	DisplayName string   `json:"display_name"`
	Type        string   `json:"type"`
	SortOrder   int64    `json:"sort_order"`
	ChannelIDs  []string `json:"channel_ids"`
	Muted       bool     `json:"muted,omitempty"`
}

// ChannelUnread is the unread state returned by
// GET /users/{user_id}/channels/{channel_id}/unread.
type ChannelUnread struct {
	TeamID       string `json:"team_id"`
	ChannelID    string `json:"channel_id"`
	MsgCount     int64  `json:"msg_count"`
	MentionCount int64  `json:"mention_count"`
}

// Post is the subset of the Mattermost post object used by this server.
type Post struct {
	ID            string         `json:"id"`
	CreateAt      int64          `json:"create_at"`
	UpdateAt      int64          `json:"update_at"`
	DeleteAt      int64          `json:"delete_at"`
	EditAt        int64          `json:"edit_at"`
	IsPinned      bool           `json:"is_pinned"`
	UserID        string         `json:"user_id"`
	ChannelID     string         `json:"channel_id"`
	RootID        string         `json:"root_id"`
	OriginalID    string         `json:"original_id,omitempty"`
	Message       string         `json:"message"`
	Type          string         `json:"type"`
	Props         map[string]any `json:"props,omitempty"`
	Hashtag       string         `json:"hashtag,omitempty"`
	Hashtags      string         `json:"hashtags,omitempty"`
	FileIDs       []string       `json:"file_ids,omitempty"`
	PendingPostID string         `json:"pending_post_id,omitempty"`
	ReplyCount    int            `json:"reply_count,omitempty"`
	LastReplyAt   int64          `json:"last_reply_at,omitempty"`
}

// PostList is the ordered post collection returned by several post endpoints.
type PostList struct {
	Order      []string         `json:"order"`
	Posts      map[string]*Post `json:"posts"`
	NextPostID string           `json:"next_post_id,omitempty"`
	PrevPostID string           `json:"prev_post_id,omitempty"`
	HasNext    bool             `json:"has_next,omitempty"`
}

// SearchPostsResult is returned by the post search endpoints.
type SearchPostsResult struct {
	Order   []string            `json:"order"`
	Posts   map[string]*Post    `json:"posts"`
	Matches map[string][]string `json:"matches,omitempty"`
}

// OrderedPosts expands a PostList into a slice ordered by Order, dropping IDs
// with missing post bodies.
func OrderedPosts(order []string, posts map[string]*Post) []*Post {
	out := make([]*Post, 0, len(order))
	for _, id := range order {
		if p, ok := posts[id]; ok && p != nil {
			out = append(out, p)
		}
	}
	return out
}

// Reaction is a Mattermost emoji reaction.
type Reaction struct {
	UserID    string `json:"user_id"`
	PostID    string `json:"post_id"`
	EmojiName string `json:"emoji_name"`
	CreateAt  int64  `json:"create_at,omitempty"`
}

// FileInfo describes an uploaded file.
type FileInfo struct {
	ID              string `json:"id"`
	UserID          string `json:"user_id"`
	PostID          string `json:"post_id,omitempty"`
	ChannelID       string `json:"channel_id,omitempty"`
	CreateAt        int64  `json:"create_at,omitempty"`
	UpdateAt        int64  `json:"update_at,omitempty"`
	DeleteAt        int64  `json:"delete_at,omitempty"`
	Name            string `json:"name"`
	Extension       string `json:"extension,omitempty"`
	Size            int64  `json:"size"`
	MimeType        string `json:"mime_type,omitempty"`
	Width           int    `json:"width,omitempty"`
	Height          int    `json:"height,omitempty"`
	HasPreviewImage bool   `json:"has_preview_image,omitempty"`
}

// UploadResponse is returned by POST /api/v4/files.
type UploadResponse struct {
	FileInfos []FileInfo `json:"file_infos"`
	ClientIDs []string   `json:"client_ids,omitempty"`
}

// Status is a user presence status.
type Status struct {
	UserID         string `json:"user_id"`
	Status         string `json:"status"`
	Manual         bool   `json:"manual,omitempty"`
	LastActivityAt int64  `json:"last_activity_at,omitempty"`
	DndEndTime     int64  `json:"dnd_end_time,omitempty"`
}

// CustomStatusRequest is the body for PUT /users/{id}/status/custom.
type CustomStatusRequest struct {
	Emoji     string `json:"emoji"`
	Text      string `json:"text"`
	Duration  string `json:"duration,omitempty"`
	ExpiresAt string `json:"expires_at,omitempty"`
}

// TeamMember is a Mattermost team membership record.
type TeamMember struct {
	TeamID        string `json:"team_id"`
	UserID        string `json:"user_id"`
	Roles         string `json:"roles,omitempty"`
	DeleteAt      int64  `json:"delete_at,omitempty"`
	SchemeUser    bool   `json:"scheme_user,omitempty"`
	SchemeAdmin   bool   `json:"scheme_admin,omitempty"`
	ExplicitRoles string `json:"explicit_roles,omitempty"`
}

// ChannelBookmark is a Mattermost channel bookmark (Entry+ feature).
type ChannelBookmark struct {
	ID          string    `json:"id"`
	CreateAt    int64     `json:"create_at,omitempty"`
	UpdateAt    int64     `json:"update_at,omitempty"`
	DeleteAt    int64     `json:"delete_at,omitempty"`
	ChannelID   string    `json:"channel_id"`
	OwnerID     string    `json:"owner_id"`
	FileID      string    `json:"file_id,omitempty"`
	DisplayName string    `json:"display_name"`
	SortOrder   int64     `json:"sort_order"`
	LinkURL     string    `json:"link_url,omitempty"`
	ImageURL    string    `json:"image_url,omitempty"`
	Emoji       string    `json:"emoji,omitempty"`
	Type        string    `json:"type"`
	OriginalID  string    `json:"original_id,omitempty"`
	ParentID    string    `json:"parent_id,omitempty"`
	File        *FileInfo `json:"file,omitempty"`
}

// BookmarkUpdateResponse is returned by PATCH on a bookmark.
type BookmarkUpdateResponse struct {
	Updated *ChannelBookmark `json:"updated,omitempty"`
	Deleted *ChannelBookmark `json:"deleted,omitempty"`
}

// CreateChannelRequest is the body for POST /api/v4/channels.
type CreateChannelRequest struct {
	TeamID      string `json:"team_id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name"`
	Type        string `json:"type"`
	Purpose     string `json:"purpose,omitempty"`
	Header      string `json:"header,omitempty"`
}

// CreatePostRequest is the body for POST /api/v4/posts.
type CreatePostRequest struct {
	ChannelID string         `json:"channel_id"`
	Message   string         `json:"message"`
	RootID    string         `json:"root_id,omitempty"`
	FileIDs   []string       `json:"file_ids,omitempty"`
	Props     map[string]any `json:"props,omitempty"`
}

// SearchPostsRequest is the body for post search endpoints.
type SearchPostsRequest struct {
	Terms          string `json:"terms"`
	IsOrSearch     bool   `json:"is_or_search"`
	IncludeDeleted bool   `json:"include_deleted_channels,omitempty"`
	Page           int    `json:"page,omitempty"`
	PerPage        int    `json:"per_page,omitempty"`
}

// SearchUsersRequest is the body for POST /api/v4/users/search.
type SearchUsersRequest struct {
	Term          string `json:"term"`
	TeamID        string `json:"team_id,omitempty"`
	NotInTeam     string `json:"not_in_team_id,omitempty"`
	InChannel     string `json:"in_channel_id,omitempty"`
	Limit         int    `json:"limit,omitempty"`
	AllowInactive bool   `json:"allow_inactive,omitempty"`
}

// ClientConfig is the small subset of GET /api/v4/config/client we expose.
type ClientConfig struct {
	Version     string `json:"Version"`
	BuildNumber string `json:"BuildNumber,omitempty"`
	BuildHash   string `json:"BuildHash,omitempty"`
	SiteURL     string `json:"SiteURL,omitempty"`
}
