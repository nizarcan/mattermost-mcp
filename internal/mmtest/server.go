// Package mmtest provides an in-memory fake Mattermost REST API for tests.
// It is intentionally only imported by tests.
package mmtest

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/nizarcan/mattermost-mcp/internal/mm"
)

// RecordedRequest captures a request received by the fake server.
type RecordedRequest struct {
	Method        string
	Path          string
	Query         string
	Authorization string
	Cookie        string
	CSRFToken     string
	ContentType   string
	Body          []byte
}

// Failure injects an HTTP failure for a "METHOD PATH" key for Remaining hits.
type Failure struct {
	Status     int
	RetryAfter string
	Message    string
	Remaining  int
}

// Server is a fake Mattermost server backed by httptest.Server.
type Server struct {
	URL     string
	httpSrv *httptest.Server

	mu       sync.Mutex
	Token    string // static bearer token accepted by the fake
	Cookie   string // MMAUTHTOKEN accepted by the fake
	CSRF     string // X-CSRF-Token required for cookie-authenticated mutations
	Requests []RecordedRequest
	Failures map[string]*Failure

	// Login configuration.
	LoginID   string
	Password  string
	MFAToken  string
	NextToken int
	sessions  map[string]bool

	// Data.
	Me                      mm.User
	Users                   map[string]*mm.User
	Teams                   []mm.Team
	TeamMembers             map[string][]mm.TeamMember
	Channels                map[string]*mm.Channel
	ChannelOrder            []string
	ChannelMembers          map[string][]mm.ChannelMember // channel -> members
	TeamMemberships         map[string][]mm.ChannelMember // team -> my channel memberships
	Categories              map[string][]mm.SidebarCategory
	Unreads                 map[string]*mm.ChannelUnread
	Statuses                map[string]*mm.Status
	Posts                   map[string]*mm.Post
	PostOrder               map[string][]string // channel -> post IDs, newest first
	Reactions               []mm.Reaction
	Files                   map[string]*mm.FileInfo
	FileContents            map[string][]byte
	FileLinks               map[string]string
	Bookmarks               map[string][]mm.ChannelBookmark
	Ping                    map[string]any
	ClientConfig            mm.ClientConfig
	BookmarkErrorStatus     int
	BookmarkErrorMsg        string
	FileLinkErrorStatus     int
	FileLinkErrorMsg        string
	FileStreamTruncateAfter int
	SearchPostsOverride     *mm.SearchPostsResult
	SearchUsersOverride     []mm.User
	nextID                  int
}

// New creates and starts a fake Mattermost server with seed data.
func New() *Server {
	s := &Server{
		Token:           "test-token",
		Cookie:          "cookie-token",
		CSRF:            "csrf-token",
		Failures:        make(map[string]*Failure),
		sessions:        make(map[string]bool),
		LoginID:         "me@example.com",
		Password:        "secret-password",
		MFAToken:        "",
		Users:           make(map[string]*mm.User),
		TeamMembers:     make(map[string][]mm.TeamMember),
		Channels:        make(map[string]*mm.Channel),
		ChannelMembers:  make(map[string][]mm.ChannelMember),
		TeamMemberships: make(map[string][]mm.ChannelMember),
		Categories:      make(map[string][]mm.SidebarCategory),
		Unreads:         make(map[string]*mm.ChannelUnread),
		Statuses:        make(map[string]*mm.Status),
		Posts:           make(map[string]*mm.Post),
		PostOrder:       make(map[string][]string),
		Reactions:       []mm.Reaction{},
		Files:           make(map[string]*mm.FileInfo),
		FileContents:    make(map[string][]byte),
		FileLinks:       make(map[string]string),
		Bookmarks:       make(map[string][]mm.ChannelBookmark),
		Ping:            map[string]any{"status": "OK", "ActiveSearchBackend": "database"},
		ClientConfig:    mm.ClientConfig{Version: "12.2.1", BuildNumber: "12345", SiteURL: "https://mm.example.test"},
	}
	s.seed()
	s.httpSrv = httptest.NewServer(s.routes())
	s.URL = s.httpSrv.URL
	return s
}

// Close shuts down the fake server.
func (s *Server) Close() { s.httpSrv.Close() }

func (s *Server) seed() {
	s.Me = mm.User{ID: "user-me", Username: "me", FirstName: "Current", LastName: "User", Email: "me@example.com", Roles: "system_user"}
	users := []mm.User{
		s.Me,
		{ID: "user-alex", Username: "alex", FirstName: "Alex", Email: "alex@example.com", Roles: "system_user"},
		{ID: "user-bob", Username: "bob", FirstName: "Bob", Email: "bob@example.com", Roles: "system_user"},
		{ID: "user-carol", Username: "carol", FirstName: "Carol", Email: "carol@example.com", Roles: "system_user"},
	}
	for i := range users {
		u := users[i]
		s.Users[u.ID] = &u
	}
	s.Teams = []mm.Team{
		{ID: "team-eng", Name: "eng", DisplayName: "Eng", Description: "Main team", Type: "O"},
		{ID: "team-other", Name: "other", DisplayName: "Other", Description: "Other team", Type: "O"},
	}
	s.TeamMembers["team-eng"] = []mm.TeamMember{
		{TeamID: "team-eng", UserID: "user-me", Roles: "team_user"},
		{TeamID: "team-eng", UserID: "user-alex", Roles: "team_user"},
		{TeamID: "team-eng", UserID: "user-bob", Roles: "team_user"},
	}
	s.TeamMembers["team-other"] = []mm.TeamMember{
		{TeamID: "team-other", UserID: "user-me", Roles: "team_user"},
		{TeamID: "team-other", UserID: "user-carol", Roles: "team_user"},
	}
	channels := []mm.Channel{
		{ID: "ch-general", TeamID: "team-eng", Type: "O", Name: "general", DisplayName: "General", Header: "General header", Purpose: "General purpose", CreatorID: "user-me", TotalMsgCount: 3, LastPostAt: 3000},
		{ID: "ch-alerts", TeamID: "team-eng", Type: "P", Name: "ops-alerts", DisplayName: "Ops Alerts", Header: "Alerts header", Purpose: "Alerts purpose", CreatorID: "user-alex", TotalMsgCount: 2, LastPostAt: 5000},
		{ID: "ch-random", TeamID: "team-eng", Type: "O", Name: "random", DisplayName: "Random", CreatorID: "user-me"},
		{ID: "ch-other", TeamID: "team-other", Type: "O", Name: "general", DisplayName: "General (Other)", CreatorID: "user-carol", TotalMsgCount: 1, LastPostAt: 6000},
		{ID: "ch-dm-alex", TeamID: "", Type: "D", Name: "user-alex__user-me", DisplayName: "@alex", TotalMsgCount: 1, LastPostAt: 7000},
		{ID: "ch-dm-bob", TeamID: "", Type: "D", Name: "user-bob__user-me", DisplayName: "@bob"},
		{ID: "ch-group-ab", TeamID: "", Type: "G", Name: "group-ab", DisplayName: "alex, bob", TotalMsgCount: 0},
	}
	for i := range channels {
		ch := channels[i]
		s.Channels[ch.ID] = &ch
		s.ChannelOrder = append(s.ChannelOrder, ch.ID)
	}
	s.TeamMemberships["team-eng"] = []mm.ChannelMember{
		{ChannelID: "ch-general", UserID: "user-me", Roles: "channel_user", MsgCount: 0, MentionCount: 1, NotifyProps: map[string]string{"mark_unread": "all"}},
		{ChannelID: "ch-alerts", UserID: "user-me", Roles: "channel_user", MsgCount: 1, MentionCount: 2, LastViewedAt: 4500, NotifyProps: map[string]string{"mark_unread": "mention"}},
		{ChannelID: "ch-random", UserID: "user-me", Roles: "channel_user", MsgCount: 0, MentionCount: 0, NotifyProps: map[string]string{"mark_unread": "all"}},
	}
	s.TeamMemberships["team-other"] = []mm.ChannelMember{
		{ChannelID: "ch-other", UserID: "user-me", Roles: "channel_user", MsgCount: 0, MentionCount: 0, NotifyProps: map[string]string{"mark_unread": "all"}},
	}
	// Channel member lists.
	s.ChannelMembers["ch-general"] = []mm.ChannelMember{
		{ChannelID: "ch-general", UserID: "user-me", Roles: "channel_user", MsgCount: 0, MentionCount: 1, NotifyProps: map[string]string{"mark_unread": "all"}},
		{ChannelID: "ch-general", UserID: "user-alex", Roles: "channel_user"},
		{ChannelID: "ch-general", UserID: "user-bob", Roles: "channel_user"},
	}
	s.ChannelMembers["ch-alerts"] = []mm.ChannelMember{
		{ChannelID: "ch-alerts", UserID: "user-me", Roles: "channel_user", MsgCount: 1, MentionCount: 2, LastViewedAt: 4500, NotifyProps: map[string]string{"mark_unread": "mention"}},
		{ChannelID: "ch-alerts", UserID: "user-alex", Roles: "channel_admin"},
	}
	s.ChannelMembers["ch-random"] = []mm.ChannelMember{
		{ChannelID: "ch-random", UserID: "user-me", Roles: "channel_user"},
	}
	s.ChannelMembers["ch-other"] = []mm.ChannelMember{
		{ChannelID: "ch-other", UserID: "user-me", Roles: "channel_user"},
		{ChannelID: "ch-other", UserID: "user-carol", Roles: "channel_user"},
	}
	s.ChannelMembers["ch-dm-alex"] = []mm.ChannelMember{
		{ChannelID: "ch-dm-alex", UserID: "user-me", Roles: "channel_user"},
		{ChannelID: "ch-dm-alex", UserID: "user-alex", Roles: "channel_user"},
	}
	s.ChannelMembers["ch-dm-bob"] = []mm.ChannelMember{
		{ChannelID: "ch-dm-bob", UserID: "user-me", Roles: "channel_user"},
		{ChannelID: "ch-dm-bob", UserID: "user-bob", Roles: "channel_user"},
	}
	s.ChannelMembers["ch-group-ab"] = []mm.ChannelMember{
		{ChannelID: "ch-group-ab", UserID: "user-me", Roles: "channel_user"},
		{ChannelID: "ch-group-ab", UserID: "user-alex", Roles: "channel_user"},
		{ChannelID: "ch-group-ab", UserID: "user-bob", Roles: "channel_user"},
	}
	s.Categories["team-eng"] = []mm.SidebarCategory{
		{ID: "cat-fav", UserID: "user-me", TeamID: "team-eng", DisplayName: "Favorites", Type: "favorites", SortOrder: 0, ChannelIDs: []string{}},
		{ID: "cat-ch", UserID: "user-me", TeamID: "team-eng", DisplayName: "Channels", Type: "channels", SortOrder: 10, ChannelIDs: []string{"ch-general", "ch-alerts", "ch-random"}},
		{ID: "cat-dm", UserID: "user-me", TeamID: "team-eng", DisplayName: "Direct Messages", Type: "direct_messages", SortOrder: 20, ChannelIDs: []string{"ch-dm-alex", "ch-dm-bob", "ch-group-ab"}},
	}
	s.Categories["team-other"] = []mm.SidebarCategory{
		{ID: "cat-other-ch", UserID: "user-me", TeamID: "team-other", DisplayName: "Channels", Type: "channels", SortOrder: 10, ChannelIDs: []string{"ch-other"}},
		{ID: "cat-other-dm", UserID: "user-me", TeamID: "team-other", DisplayName: "Direct Messages", Type: "direct_messages", SortOrder: 20, ChannelIDs: []string{"ch-dm-alex", "ch-dm-bob", "ch-group-ab"}},
	}
	s.Unreads["ch-general"] = &mm.ChannelUnread{TeamID: "team-eng", ChannelID: "ch-general", MsgCount: 2, MentionCount: 1}
	s.Unreads["ch-alerts"] = &mm.ChannelUnread{TeamID: "team-eng", ChannelID: "ch-alerts", MsgCount: 5, MentionCount: 2}
	s.Unreads["ch-random"] = &mm.ChannelUnread{TeamID: "team-eng", ChannelID: "ch-random", MsgCount: 0, MentionCount: 0}
	s.Unreads["ch-other"] = &mm.ChannelUnread{TeamID: "team-other", ChannelID: "ch-other", MsgCount: 0, MentionCount: 0}
	s.Unreads["ch-dm-alex"] = &mm.ChannelUnread{TeamID: "", ChannelID: "ch-dm-alex", MsgCount: 1, MentionCount: 1}
	s.Unreads["ch-dm-bob"] = &mm.ChannelUnread{TeamID: "", ChannelID: "ch-dm-bob", MsgCount: 0, MentionCount: 0}
	s.Unreads["ch-group-ab"] = &mm.ChannelUnread{TeamID: "", ChannelID: "ch-group-ab", MsgCount: 0, MentionCount: 0}

	posts := []mm.Post{
		{ID: "post-1", ChannelID: "ch-general", UserID: "user-alex", Message: "hello @me welcome", CreateAt: 1000, UpdateAt: 1000, FileIDs: []string{"file-1"}, ReplyCount: 1},
		{ID: "post-2", ChannelID: "ch-general", UserID: "user-me", Message: "my own post", CreateAt: 2000, UpdateAt: 2000, IsPinned: true},
		{ID: "post-3", ChannelID: "ch-general", UserID: "user-bob", RootID: "post-1", Message: "reply to thread", CreateAt: 3000, UpdateAt: 3000},
		{ID: "post-4", ChannelID: "ch-alerts", UserID: "user-alex", Message: "alert @channel check this", CreateAt: 4000, UpdateAt: 4000},
		{ID: "post-5", ChannelID: "ch-alerts", UserID: "user-alex", Message: "alert @me check this", CreateAt: 5000, UpdateAt: 5000},
		{ID: "post-6", ChannelID: "ch-other", UserID: "user-carol", Message: "other team secret", CreateAt: 6000, UpdateAt: 6000},
		{ID: "post-7", ChannelID: "ch-dm-alex", UserID: "user-alex", Message: "dm to me", CreateAt: 7000, UpdateAt: 7000},
	}
	for i := range posts {
		p := posts[i]
		s.Posts[p.ID] = &p
	}
	s.PostOrder["ch-general"] = []string{"post-3", "post-2", "post-1"}
	s.PostOrder["ch-alerts"] = []string{"post-5", "post-4"}
	s.PostOrder["ch-other"] = []string{"post-6"}
	s.PostOrder["ch-dm-alex"] = []string{"post-7"}
	s.Reactions = []mm.Reaction{{UserID: "user-alex", PostID: "post-2", EmojiName: "thumbsup", CreateAt: 2500}}
	s.Statuses["user-me"] = &mm.Status{UserID: "user-me", Status: "online", Manual: true}
	s.Statuses["user-alex"] = &mm.Status{UserID: "user-alex", Status: "away"}
	s.Statuses["user-bob"] = &mm.Status{UserID: "user-bob", Status: "offline"}
	s.Statuses["user-carol"] = &mm.Status{UserID: "user-carol", Status: "dnd"}
	s.Files["file-1"] = &mm.FileInfo{ID: "file-1", UserID: "user-alex", PostID: "post-1", Name: "report.txt", Size: 10, MimeType: "text/plain", CreateAt: 1100}
	s.FileContents["file-1"] = []byte("hello file")
	s.Files["file-2"] = &mm.FileInfo{ID: "file-2", UserID: "user-me", PostID: "", Name: "download.txt", Size: 11, MimeType: "text/plain", CreateAt: 1200}
	s.FileContents["file-2"] = []byte("hello world")
	s.nextID = 100
}

func (s *Server) id(prefix string) string {
	s.nextID++
	return fmt.Sprintf("%s-%d", prefix, s.nextID)
}

// Record returns a copy of recorded requests.
func (s *Server) RequestsCopy() []RecordedRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]RecordedRequest, len(s.Requests))
	copy(out, s.Requests)
	return out
}

// ClearRequests clears recorded requests.
func (s *Server) ClearRequests() {
	s.mu.Lock()
	s.Requests = nil
	s.mu.Unlock()
}

// SetFailure configures the next Remaining requests matching "METHOD PATH" to
// fail with the given HTTP status.
func (s *Server) SetFailure(method, path string, f Failure) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := f
	s.Failures[method+" "+path] = &cp
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"id": "api.error", "message": msg, "status_code": status})
}

func (s *Server) routes() http.Handler {
	return s.middleware(http.HandlerFunc(s.dispatch))
}

func (s *Server) dispatch(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.URL.Path, "/api/v4/") {
		writeErr(w, http.StatusNotFound, "not found")
		return
	}
	rel := strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/v4/"), "/")
	p := strings.Split(rel, "/")
	m := r.Method
	notFound := func() { writeErr(w, http.StatusNotFound, "not found") }
	badMethod := func() {
		w.Header().Set("Allow", "GET, POST, PUT, PATCH, DELETE")
		writeErr(w, http.StatusMethodNotAllowed, "method not allowed")
	}
	switch {
	case len(p) == 2 && p[0] == "system" && p[1] == "ping":
		if m == "GET" {
			s.handlePing(w, r)
		} else {
			badMethod()
		}
	case len(p) == 2 && p[0] == "config" && p[1] == "client":
		s.handleClientConfig(w, r)
	case len(p) == 2 && p[0] == "users" && p[1] == "login" && m == "POST":
		s.handleLogin(w, r)
	case len(p) == 2 && p[0] == "users" && p[1] == "logout" && m == "POST":
		s.handleLogout(w, r)
	case len(p) == 2 && p[0] == "users" && p[1] == "me" && m == "GET":
		s.handleMe(w, r)
	case len(p) == 3 && p[0] == "users" && p[1] == "me" && p[2] == "teams" && m == "GET":
		s.handleMyTeams(w, r)
	case len(p) == 3 && p[0] == "users" && p[1] == "me" && p[2] == "channels" && m == "GET":
		s.handleMyChannels(w, r)
	case len(p) == 2 && p[0] == "users" && p[1] == "search" && m == "POST":
		s.handleSearchUsers(w, r)
	case len(p) == 3 && p[0] == "users" && p[1] == "username" && m == "GET":
		r.SetPathValue("username", p[2])
		s.handleUserByUsername(w, r)
	case len(p) == 2 && p[0] == "users" && m == "GET":
		if p[1] == "me" {
			s.handleMe(w, r)
			return
		}
		r.SetPathValue("id", p[1])
		s.handleUserByID(w, r)
	case len(p) == 3 && p[0] == "users" && p[2] == "status":
		r.SetPathValue("id", p[1])
		switch m {
		case "GET":
			s.handleGetStatus(w, r)
		case "PUT":
			s.handleUpdateStatus(w, r)
		default:
			badMethod()
		}
	case len(p) == 4 && p[0] == "users" && p[2] == "status" && p[3] == "custom" && m == "PUT":
		r.SetPathValue("id", p[1])
		s.handleCustomStatus(w, r)
	case len(p) == 6 && p[0] == "users" && p[2] == "teams" && p[4] == "channels":
		r.SetPathValue("uid", p[1])
		r.SetPathValue("tid", p[3])
		switch p[5] {
		case "members":
			s.handleTeamMemberships(w, r)
		case "categories":
			s.handleCategories(w, r)
		default:
			notFound()
		}
	case len(p) == 5 && p[0] == "users" && p[2] == "teams" && p[4] == "channels" && m == "GET":
		r.SetPathValue("uid", p[1])
		r.SetPathValue("tid", p[3])
		s.handleTeamChannelsForUser(w, r)
	case len(p) == 5 && p[0] == "users" && p[2] == "channels" && p[4] == "unread" && m == "GET":
		r.SetPathValue("uid", p[1])
		r.SetPathValue("cid", p[3])
		s.handleUnread(w, r)
	case len(p) == 6 && p[0] == "users" && p[2] == "posts" && p[4] == "reactions" && m == "DELETE":
		r.SetPathValue("uid", p[1])
		r.SetPathValue("pid", p[3])
		r.SetPathValue("emoji", p[5])
		s.handleRemoveReaction(w, r)
	case len(p) == 2 && p[0] == "teams" && p[1] == "name" && m == "GET":
		notFound()
	case len(p) == 3 && p[0] == "teams" && p[1] == "name" && m == "GET":
		r.SetPathValue("name", p[2])
		s.handleTeamByName(w, r)
	case len(p) == 2 && p[0] == "teams" && m == "GET":
		r.SetPathValue("id", p[1])
		s.handleGetTeam(w, r)
	case len(p) == 3 && p[0] == "teams" && p[2] == "members" && m == "GET":
		r.SetPathValue("id", p[1])
		s.handleTeamMembers(w, r)
	case len(p) == 3 && p[0] == "teams" && p[2] == "channels" && m == "GET":
		r.SetPathValue("id", p[1])
		s.handlePublicChannels(w, r)
	case len(p) == 5 && p[0] == "teams" && p[2] == "channels" && p[3] == "name" && m == "GET":
		r.SetPathValue("id", p[1])
		r.SetPathValue("name", p[4])
		s.handleChannelByName(w, r)
	case len(p) == 4 && p[0] == "teams" && p[2] == "posts" && p[3] == "search" && m == "POST":
		r.SetPathValue("id", p[1])
		s.handleSearchPosts(w, r)
	case len(p) == 1 && p[0] == "channels" && m == "POST":
		s.handleCreateChannel(w, r)
	case len(p) == 2 && p[0] == "channels" && p[1] == "direct" && m == "POST":
		s.handleCreateDirect(w, r)
	case len(p) == 2 && p[0] == "channels" && p[1] == "group" && m == "POST":
		s.handleCreateGroup(w, r)
	case len(p) == 4 && p[0] == "channels" && p[1] == "members" && p[3] == "mark_read" && m == "POST":
		r.SetPathValue("uid", p[2])
		s.handleMarkRead(w, r)
	case len(p) == 2 && p[0] == "channels":
		r.SetPathValue("id", p[1])
		switch m {
		case "GET":
			s.handleGetChannel(w, r)
		case "DELETE":
			s.handleArchiveChannel(w, r)
		default:
			badMethod()
		}
	case len(p) == 3 && p[0] == "channels" && p[2] == "members":
		r.SetPathValue("id", p[1])
		switch m {
		case "GET":
			s.handleChannelMembers(w, r)
		case "POST":
			s.handleAddChannelMember(w, r)
		default:
			badMethod()
		}
	case len(p) == 4 && p[0] == "channels" && p[2] == "members":
		r.SetPathValue("id", p[1])
		r.SetPathValue("uid", p[3])
		switch m {
		case "GET":
			s.handleGetChannelMember(w, r)
		case "DELETE":
			s.handleRemoveChannelMember(w, r)
		default:
			badMethod()
		}
	case len(p) == 3 && p[0] == "channels" && p[2] == "pinned" && m == "GET":
		r.SetPathValue("id", p[1])
		s.handlePinnedPosts(w, r)
	case len(p) == 3 && p[0] == "channels" && p[2] == "posts" && m == "GET":
		r.SetPathValue("id", p[1])
		s.handleChannelPosts(w, r)
	case len(p) == 3 && p[0] == "channels" && p[2] == "bookmarks":
		r.SetPathValue("id", p[1])
		switch m {
		case "GET":
			s.handleListBookmarks(w, r)
		case "POST":
			s.handleCreateBookmark(w, r)
		default:
			badMethod()
		}
	case len(p) == 4 && p[0] == "channels" && p[2] == "bookmarks":
		r.SetPathValue("id", p[1])
		r.SetPathValue("bid", p[3])
		switch m {
		case "PATCH":
			s.handleUpdateBookmark(w, r)
		case "DELETE":
			s.handleDeleteBookmark(w, r)
		default:
			badMethod()
		}
	case len(p) == 5 && p[0] == "channels" && p[2] == "bookmarks" && p[4] == "sort_order" && m == "POST":
		r.SetPathValue("id", p[1])
		r.SetPathValue("bid", p[3])
		s.handleBookmarkSortOrder(w, r)
	case len(p) == 1 && p[0] == "posts" && m == "POST":
		s.handleCreatePost(w, r)
	case len(p) == 2 && p[0] == "posts" && p[1] == "search" && m == "POST":
		s.handleSearchPosts(w, r)
	case len(p) == 2 && p[0] == "posts":
		r.SetPathValue("id", p[1])
		switch m {
		case "GET":
			s.handleGetPost(w, r)
		case "PUT":
			s.handleUpdatePost(w, r)
		case "DELETE":
			s.handleDeletePost(w, r)
		default:
			badMethod()
		}
	case len(p) == 3 && p[0] == "posts" && p[2] == "pin" && m == "POST":
		r.SetPathValue("id", p[1])
		s.handlePin(w, r)
	case len(p) == 3 && p[0] == "posts" && p[2] == "unpin" && m == "POST":
		r.SetPathValue("id", p[1])
		s.handleUnpin(w, r)
	case len(p) == 3 && p[0] == "posts" && p[2] == "thread" && m == "GET":
		r.SetPathValue("id", p[1])
		s.handleThread(w, r)
	case len(p) == 3 && p[0] == "posts" && p[2] == "reactions" && m == "GET":
		r.SetPathValue("id", p[1])
		s.handleListReactions(w, r)
	case len(p) == 1 && p[0] == "reactions" && m == "POST":
		s.handleAddReaction(w, r)
	case len(p) == 1 && p[0] == "files" && m == "POST":
		s.handleUploadFile(w, r)
	case len(p) == 2 && p[0] == "files" && m == "GET":
		r.SetPathValue("id", p[1])
		s.handleDownloadFile(w, r)
	case len(p) == 3 && p[0] == "files" && p[2] == "info" && m == "GET":
		r.SetPathValue("id", p[1])
		s.handleFileInfo(w, r)
	case len(p) == 3 && p[0] == "files" && p[2] == "link" && m == "GET":
		r.SetPathValue("id", p[1])
		s.handleFileLink(w, r)
	default:
		notFound()
	}
}

func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 32<<20))
		r.Body = io.NopCloser(strings.NewReader(string(body)))
		rec := RecordedRequest{
			Method: r.Method, Path: r.URL.EscapedPath(), Query: r.URL.RawQuery,
			Authorization: r.Header.Get("Authorization"), Cookie: r.Header.Get("Cookie"),
			CSRFToken: r.Header.Get("X-CSRF-Token"), ContentType: r.Header.Get("Content-Type"), Body: body,
		}
		s.mu.Lock()
		s.Requests = append(s.Requests, rec)
		fail := s.Failures[r.Method+" "+r.URL.Path]
		if fail != nil && fail.Remaining > 0 {
			fail.Remaining--
			status, retryAfter, msg := fail.Status, fail.RetryAfter, fail.Message
			s.mu.Unlock()
			if retryAfter != "" {
				w.Header().Set("Retry-After", retryAfter)
			}
			if msg == "" {
				msg = "injected failure"
			}
			writeErr(w, status, msg)
			return
		}
		s.mu.Unlock()

		path := r.URL.Path
		public := path == "/api/v4/system/ping" || path == "/api/v4/users/login"
		if !public {
			ok, errMsg := s.authenticate(r)
			if !ok {
				writeErr(w, http.StatusUnauthorized, errMsg)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) authenticate(r *http.Request) (bool, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	auth := r.Header.Get("Authorization")
	if strings.HasPrefix(auth, "Bearer ") {
		tok := strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
		if tok != "" && (tok == s.Token || s.sessions[tok]) {
			return true, ""
		}
		return false, "Invalid or expired session, please login again."
	}
	// Cookie authentication.
	cookie := r.Header.Get("Cookie")
	hasAuth := false
	csrfcookie := ""
	for _, part := range strings.Split(cookie, ";") {
		name, val, ok := strings.Cut(strings.TrimSpace(part), "=")
		if !ok {
			continue
		}
		switch strings.TrimSpace(name) {
		case "MMAUTHTOKEN":
			if strings.TrimSpace(val) == s.Cookie {
				hasAuth = true
			}
		case "MMCSRF":
			csrfcookie = strings.TrimSpace(val)
		}
	}
	if !hasAuth {
		return false, "Invalid or expired session, please login again."
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
		hdr := r.Header.Get("X-CSRF-Token")
		if hdr == "" || (hdr != s.CSRF && hdr != csrfcookie) {
			return false, "Invalid or missing CSRF token."
		}
	}
	return true, ""
}

func (s *Server) userByNameLocked(username string) *mm.User {
	username = strings.TrimPrefix(strings.TrimSpace(username), "@")
	for _, u := range s.Users {
		if strings.EqualFold(u.Username, username) {
			return u
		}
	}
	return nil
}

func (s *Server) findChannelByNameLocked(teamID, name string) *mm.Channel {
	for _, id := range s.ChannelOrder {
		ch := s.Channels[id]
		if ch != nil && ch.TeamID == teamID && strings.EqualFold(ch.Name, name) {
			return ch
		}
	}
	return nil
}

func (s *Server) teamChannelsLocked(teamID string) []mm.Channel {
	var out []mm.Channel
	for _, id := range s.ChannelOrder {
		ch := s.Channels[id]
		if ch != nil && ch.TeamID == teamID && (ch.Type == "O" || ch.Type == "P") {
			out = append(out, *ch)
		}
	}
	return out
}

func (s *Server) userChannelIDsLocked(teamID string) map[string]bool {
	out := make(map[string]bool)
	for _, m := range s.TeamMemberships[teamID] {
		if m.UserID == "user-me" {
			out[m.ChannelID] = true
		}
	}
	return out
}

func (s *Server) teamByIDLocked(id string) *mm.Team {
	for i := range s.Teams {
		if s.Teams[i].ID == id {
			t := s.Teams[i]
			return &t
		}
	}
	return nil
}

func (s *Server) teamByNameLocked(name string) *mm.Team {
	for i := range s.Teams {
		if strings.EqualFold(s.Teams[i].Name, name) {
			t := s.Teams[i]
			return &t
		}
	}
	return nil
}

func (s *Server) sortedPostsLocked(channelID string) []*mm.Post {
	ids := s.PostOrder[channelID]
	out := make([]*mm.Post, 0, len(ids))
	for _, id := range ids {
		if p := s.Posts[id]; p != nil {
			out = append(out, p)
		}
	}
	return out
}

func (s *Server) paginatePostsLocked(ps []*mm.Post) []*mm.Post {
	sort.SliceStable(ps, func(i, j int) bool {
		if ps[i].CreateAt != ps[j].CreateAt {
			return ps[i].CreateAt > ps[j].CreateAt
		}
		return ps[i].ID < ps[j].ID
	})
	return ps
}

func queryInt(r *http.Request, name string, def int) int {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return def
	}
	return n
}

func queryInt64(r *http.Request, name string) int64 {
	v := r.URL.Query().Get(name)
	if v == "" {
		return 0
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func decodeBody(r *http.Request, out any) error {
	data, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}

func parseMultipartFile(r *http.Request) (filename string, content []byte, err error) {
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		return "", nil, err
	}
	f, hdr, err := r.FormFile("files")
	if err != nil {
		return "", nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return "", nil, err
	}
	return hdr.Filename, data, nil
}
