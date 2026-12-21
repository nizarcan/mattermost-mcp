package mmtest

import (
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/nizarcan/mattermost-mcp/internal/mm"
)

func (s *Server) handlePing(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	writeJSON(w, http.StatusOK, s.Ping)
}

func (s *Server) handleClientConfig(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	writeJSON(w, http.StatusOK, s.ClientConfig)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		LoginID  string `json:"login_id"`
		Password string `json:"password"`
		Token    string `json:"token"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeErr(w, 400, "invalid JSON body")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	loginOK := body.LoginID == s.LoginID || strings.EqualFold(body.LoginID, s.Me.Username) || strings.EqualFold(body.LoginID, s.Me.Email)
	passOK := body.Password == s.Password
	mfaOK := true
	if s.MFAToken != "" {
		mfaOK = body.Token == s.MFAToken
	}
	if !loginOK || !passOK || !mfaOK {
		writeErr(w, http.StatusUnauthorized, "Enter a valid email or username and/or password.")
		return
	}
	s.NextToken++
	tok := fmt.Sprintf("session-token-%d", s.NextToken)
	s.sessions[tok] = true
	w.Header().Set("Token", tok)
	writeJSON(w, http.StatusOK, s.Me)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	auth := r.Header.Get("Authorization")
	if strings.HasPrefix(auth, "Bearer ") {
		delete(s.sessions, strings.TrimSpace(strings.TrimPrefix(auth, "Bearer ")))
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "OK"})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	writeJSON(w, http.StatusOK, s.Me)
}

func (s *Server) handleUserByUsername(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := s.userByNameLocked(r.PathValue("username"))
	if u == nil {
		writeErr(w, http.StatusNotFound, "User not found")
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) handleUserByID(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := r.PathValue("id")
	if id == "me" {
		writeJSON(w, http.StatusOK, s.Me)
		return
	}
	u := s.Users[id]
	if u == nil {
		writeErr(w, http.StatusNotFound, "User not found")
		return
	}
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) handleSearchUsers(w http.ResponseWriter, r *http.Request) {
	var req mm.SearchUsersRequest
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, 400, "invalid JSON body")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.SearchUsersOverride != nil {
		writeJSON(w, http.StatusOK, s.SearchUsersOverride)
		return
	}
	term := strings.ToLower(strings.TrimSpace(req.Term))
	teamAllowed := map[string]bool{}
	if req.TeamID != "" {
		for _, m := range s.TeamMembers[req.TeamID] {
			teamAllowed[m.UserID] = true
		}
	}
	notTeam := map[string]bool{}
	if req.NotInTeam != "" {
		for _, m := range s.TeamMembers[req.NotInTeam] {
			notTeam[m.UserID] = true
		}
	}
	inChannel := map[string]bool{}
	if req.InChannel != "" {
		for _, m := range s.ChannelMembers[req.InChannel] {
			inChannel[m.UserID] = true
		}
	}
	ids := make([]string, 0, len(s.Users))
	for id := range s.Users {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]mm.User, 0)
	for _, id := range ids {
		u := s.Users[id]
		hay := strings.ToLower(strings.Join([]string{u.Username, u.FirstName, u.LastName, u.Nickname, u.Email}, " "))
		if term != "" && !strings.Contains(hay, term) {
			continue
		}
		if req.TeamID != "" && !teamAllowed[id] {
			continue
		}
		if req.NotInTeam != "" && notTeam[id] {
			continue
		}
		if req.InChannel != "" && !inChannel[id] {
			continue
		}
		out = append(out, *u)
	}
	if req.Limit > 0 && len(out) > req.Limit {
		out = out[:req.Limit]
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleGetStatus(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := r.PathValue("id")
	if s.Users[id] == nil && id != "me" {
		writeErr(w, http.StatusNotFound, "User not found")
		return
	}
	if st := s.Statuses[id]; st != nil {
		writeJSON(w, http.StatusOK, st)
		return
	}
	writeJSON(w, http.StatusOK, mm.Status{UserID: id, Status: "offline"})
}

func (s *Server) handleUpdateStatus(w http.ResponseWriter, r *http.Request) {
	var body struct {
		UserID     string `json:"user_id"`
		Status     string `json:"status"`
		DndEndTime int64  `json:"dnd_end_time"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeErr(w, 400, "invalid JSON body")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id := r.PathValue("id")
	st := &mm.Status{UserID: id, Status: body.Status, Manual: true, DndEndTime: body.DndEndTime}
	s.Statuses[id] = st
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleCustomStatus(w http.ResponseWriter, r *http.Request) {
	var req mm.CustomStatusRequest
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, 400, "invalid JSON body")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "OK"})
}

func (s *Server) handleMyTeams(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := append([]mm.Team(nil), s.Teams...)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleMyChannels(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]mm.Channel, 0)
	for _, team := range s.Teams {
		allowed := s.userChannelIDsLocked(team.ID)
		for _, ch := range s.teamChannelsLocked(team.ID) {
			if allowed[ch.ID] {
				out = append(out, ch)
			}
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleTeamChannelsForUser(w http.ResponseWriter, r *http.Request) {
	uid, tid := r.PathValue("uid"), r.PathValue("tid")
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.teamByIDLocked(tid) == nil {
		writeErr(w, http.StatusNotFound, "Team not found")
		return
	}
	out := make([]mm.Channel, 0)
	allowed := map[string]bool{}
	if uid == "user-me" || uid == "me" {
		allowed = s.userChannelIDsLocked(tid)
	} else {
		for cid, members := range s.ChannelMembers {
			for _, m := range members {
				if m.UserID == uid {
					allowed[cid] = true
				}
			}
		}
	}
	for _, ch := range s.teamChannelsLocked(tid) {
		if allowed[ch.ID] {
			out = append(out, ch)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleTeamMemberships(w http.ResponseWriter, r *http.Request) {
	tid := r.PathValue("tid")
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.teamByIDLocked(tid) == nil {
		writeErr(w, http.StatusNotFound, "Team not found")
		return
	}
	out := s.TeamMemberships[tid]
	if out == nil {
		out = []mm.ChannelMember{}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleCategories(w http.ResponseWriter, r *http.Request) {
	tid := r.PathValue("tid")
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.teamByIDLocked(tid) == nil {
		writeErr(w, http.StatusNotFound, "Team not found")
		return
	}
	cats := s.Categories[tid]
	if cats == nil {
		cats = []mm.SidebarCategory{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"categories": cats})
}

func (s *Server) handleUnread(w http.ResponseWriter, r *http.Request) {
	cid := r.PathValue("cid")
	s.mu.Lock()
	defer s.mu.Unlock()
	if u := s.Unreads[cid]; u != nil {
		writeJSON(w, http.StatusOK, u)
		return
	}
	teamID := ""
	if ch := s.Channels[cid]; ch != nil {
		teamID = ch.TeamID
	}
	writeJSON(w, http.StatusOK, mm.ChannelUnread{TeamID: teamID, ChannelID: cid})
}

func (s *Server) handleGetTeam(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.teamByIDLocked(r.PathValue("id"))
	if t == nil {
		writeErr(w, http.StatusNotFound, "Team not found")
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) handleTeamByName(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.teamByNameLocked(r.PathValue("name"))
	if t == nil {
		writeErr(w, http.StatusNotFound, "Team not found")
		return
	}
	writeJSON(w, http.StatusOK, t)
}

func (s *Server) handleTeamMembers(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.teamByIDLocked(id) == nil {
		writeErr(w, http.StatusNotFound, "Team not found")
		return
	}
	members := append([]mm.TeamMember(nil), s.TeamMembers[id]...)
	page, perPage := queryInt(r, "page", 0), queryInt(r, "per_page", 60)
	start := page * perPage
	if start > len(members) {
		start = len(members)
	}
	end := start + perPage
	if end > len(members) {
		end = len(members)
	}
	writeJSON(w, http.StatusOK, members[start:end])
}

func (s *Server) handlePublicChannels(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.teamByIDLocked(id) == nil {
		writeErr(w, http.StatusNotFound, "Team not found")
		return
	}
	pub := make([]mm.Channel, 0)
	for _, ch := range s.teamChannelsLocked(id) {
		if ch.Type == "O" {
			pub = append(pub, ch)
		}
	}
	page, perPage := queryInt(r, "page", 0), queryInt(r, "per_page", 60)
	start := page * perPage
	if start > len(pub) {
		start = len(pub)
	}
	end := start + perPage
	if end > len(pub) {
		end = len(pub)
	}
	writeJSON(w, http.StatusOK, pub[start:end])
}

func (s *Server) handleChannelByName(w http.ResponseWriter, r *http.Request) {
	teamID, name := r.PathValue("id"), r.PathValue("name")
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := s.findChannelByNameLocked(teamID, name)
	if ch == nil {
		writeErr(w, http.StatusNotFound, "Channel not found")
		return
	}
	writeJSON(w, http.StatusOK, ch)
}

func (s *Server) handleGetChannel(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := s.Channels[r.PathValue("id")]
	if ch == nil {
		writeErr(w, http.StatusNotFound, "Channel not found")
		return
	}
	writeJSON(w, http.StatusOK, ch)
}

func (s *Server) handleCreateChannel(w http.ResponseWriter, r *http.Request) {
	var req mm.CreateChannelRequest
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, 400, "invalid JSON body")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.teamByIDLocked(req.TeamID) == nil {
		writeErr(w, http.StatusNotFound, "Team not found")
		return
	}
	if strings.TrimSpace(req.Name) == "" || strings.TrimSpace(req.DisplayName) == "" {
		writeErr(w, http.StatusBadRequest, "Invalid or missing channel name")
		return
	}
	if s.findChannelByNameLocked(req.TeamID, req.Name) != nil {
		writeErr(w, http.StatusBadRequest, "A channel with that name already exists on the same team.")
		return
	}
	typ := req.Type
	if typ == "" {
		typ = "O"
	}
	ch := &mm.Channel{ID: s.id("ch"), TeamID: req.TeamID, Type: typ, Name: req.Name, DisplayName: req.DisplayName, Header: req.Header, Purpose: req.Purpose, CreatorID: s.Me.ID, CreateAt: 8000, UpdateAt: 8000}
	s.Channels[ch.ID] = ch
	s.ChannelOrder = append(s.ChannelOrder, ch.ID)
	s.TeamMemberships[req.TeamID] = append(s.TeamMemberships[req.TeamID], mm.ChannelMember{ChannelID: ch.ID, UserID: s.Me.ID, Roles: "channel_admin channel_user", NotifyProps: map[string]string{"mark_unread": "all"}})
	s.ChannelMembers[ch.ID] = []mm.ChannelMember{{ChannelID: ch.ID, UserID: s.Me.ID, Roles: "channel_admin channel_user"}}
	s.Unreads[ch.ID] = &mm.ChannelUnread{TeamID: ch.TeamID, ChannelID: ch.ID}
	writeJSON(w, http.StatusCreated, ch)
}

func (s *Server) handleCreateDirect(w http.ResponseWriter, r *http.Request) {
	var ids []string
	if err := decodeBody(r, &ids); err != nil {
		writeErr(w, 400, "invalid JSON body")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(ids) != 2 {
		writeErr(w, http.StatusBadRequest, "Invalid direct channel request")
		return
	}
	for _, id := range ids {
		if s.Users[id] == nil {
			writeErr(w, http.StatusNotFound, "User not found")
			return
		}
	}
	target := ""
	for _, id := range ids {
		if id != s.Me.ID {
			target = id
		}
	}
	if target == "" {
		writeErr(w, http.StatusBadRequest, "Cannot create a direct channel with yourself")
		return
	}
	for _, id := range s.ChannelOrder {
		ch := s.Channels[id]
		if ch == nil || ch.Type != "D" {
			continue
		}
		if strings.Contains(ch.Name, target) {
			writeJSON(w, http.StatusCreated, ch)
			return
		}
	}
	ch := &mm.Channel{ID: s.id("ch"), TeamID: "", Type: "D", Name: target + "__" + s.Me.ID, DisplayName: "@" + s.Users[target].Username, CreatorID: s.Me.ID, CreateAt: 8000, UpdateAt: 8000}
	s.Channels[ch.ID] = ch
	s.ChannelOrder = append(s.ChannelOrder, ch.ID)
	s.ChannelMembers[ch.ID] = []mm.ChannelMember{{ChannelID: ch.ID, UserID: s.Me.ID, Roles: "channel_user"}, {ChannelID: ch.ID, UserID: target, Roles: "channel_user"}}
	s.Unreads[ch.ID] = &mm.ChannelUnread{ChannelID: ch.ID}
	writeJSON(w, http.StatusCreated, ch)
}

func (s *Server) handleCreateGroup(w http.ResponseWriter, r *http.Request) {
	var ids []string
	if err := decodeBody(r, &ids); err != nil {
		writeErr(w, 400, "invalid JSON body")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(ids) < 3 || len(ids) > 8 {
		writeErr(w, http.StatusBadRequest, "Invalid group channel request: 3 to 8 user IDs are required")
		return
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if s.Users[id] == nil {
			writeErr(w, http.StatusNotFound, "User not found")
			return
		}
		if seen[id] {
			writeErr(w, http.StatusBadRequest, "User IDs must be distinct")
			return
		}
		seen[id] = true
	}
	// Return an existing group channel with the exact same participant set.
	for _, id := range s.ChannelOrder {
		ch := s.Channels[id]
		if ch == nil || ch.Type != "G" {
			continue
		}
		members := s.ChannelMembers[id]
		if len(members) != len(ids) {
			continue
		}
		match := true
		for _, m := range members {
			if !seen[m.UserID] {
				match = false
				break
			}
		}
		if match {
			writeJSON(w, http.StatusCreated, ch)
			return
		}
	}
	ch := &mm.Channel{ID: s.id("ch"), TeamID: "", Type: "G", Name: s.id("group"), DisplayName: "group", CreatorID: s.Me.ID, CreateAt: 8000, UpdateAt: 8000}
	s.Channels[ch.ID] = ch
	s.ChannelOrder = append(s.ChannelOrder, ch.ID)
	for _, id := range ids {
		s.ChannelMembers[ch.ID] = append(s.ChannelMembers[ch.ID], mm.ChannelMember{ChannelID: ch.ID, UserID: id, Roles: "channel_user"})
	}
	s.Unreads[ch.ID] = &mm.ChannelUnread{ChannelID: ch.ID}
	writeJSON(w, http.StatusCreated, ch)
}

func (s *Server) handleMarkRead(w http.ResponseWriter, r *http.Request) {
	var ids []string
	if err := decodeBody(r, &ids); err != nil {
		writeErr(w, 400, "invalid JSON body")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, cid := range ids {
		if s.Unreads[cid] == nil {
			s.Unreads[cid] = &mm.ChannelUnread{ChannelID: cid}
			if ch := s.Channels[cid]; ch != nil {
				s.Unreads[cid].TeamID = ch.TeamID
			}
		}
		s.Unreads[cid].MsgCount = 0
		s.Unreads[cid].MentionCount = 0
		for teamID, list := range s.TeamMemberships {
			for i := range list {
				if list[i].ChannelID == cid {
					list[i].MentionCount = 0
					list[i].MsgCount = 0
					list[i].LastViewedAt = 9000
				}
			}
			s.TeamMemberships[teamID] = list
		}
	}
	writeJSON(w, http.StatusOK, []any{})
}

func (s *Server) handleChannelMembers(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Channels[id] == nil {
		writeErr(w, http.StatusNotFound, "Channel not found")
		return
	}
	members := append([]mm.ChannelMember(nil), s.ChannelMembers[id]...)
	page, perPage := queryInt(r, "page", 0), queryInt(r, "per_page", 60)
	start := page * perPage
	if start > len(members) {
		start = len(members)
	}
	end := start + perPage
	if end > len(members) {
		end = len(members)
	}
	writeJSON(w, http.StatusOK, members[start:end])
}

func (s *Server) handleAddChannelMember(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		UserID  string   `json:"user_id"`
		UserIDs []string `json:"user_ids"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeErr(w, 400, "invalid JSON body")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := s.Channels[id]
	if ch == nil {
		writeErr(w, http.StatusNotFound, "Channel not found")
		return
	}
	uid := body.UserID
	if uid == "" && len(body.UserIDs) > 0 {
		uid = body.UserIDs[0]
	}
	if s.Users[uid] == nil {
		writeErr(w, http.StatusNotFound, "User not found")
		return
	}
	for _, m := range s.ChannelMembers[id] {
		if m.UserID == uid {
			writeJSON(w, http.StatusCreated, m)
			return
		}
	}
	m := mm.ChannelMember{ChannelID: id, UserID: uid, Roles: "channel_user", NotifyProps: map[string]string{"mark_unread": "all"}}
	s.ChannelMembers[id] = append(s.ChannelMembers[id], m)
	if uid == s.Me.ID && ch.TeamID != "" {
		found := false
		for _, existing := range s.TeamMemberships[ch.TeamID] {
			if existing.ChannelID == id {
				found = true
			}
		}
		if !found {
			s.TeamMemberships[ch.TeamID] = append(s.TeamMemberships[ch.TeamID], m)
		}
	}
	writeJSON(w, http.StatusCreated, m)
}

func (s *Server) handleRemoveChannelMember(w http.ResponseWriter, r *http.Request) {
	id, uid := r.PathValue("id"), r.PathValue("uid")
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Channels[id] == nil {
		writeErr(w, http.StatusNotFound, "Channel not found")
		return
	}
	members := s.ChannelMembers[id]
	kept := members[:0]
	for _, m := range members {
		if m.UserID != uid {
			kept = append(kept, m)
		}
	}
	s.ChannelMembers[id] = kept
	if ch := s.Channels[id]; ch != nil && ch.TeamID != "" {
		list := s.TeamMemberships[ch.TeamID]
		keptM := list[:0]
		for _, m := range list {
			if !(m.ChannelID == id && m.UserID == uid) {
				keptM = append(keptM, m)
			}
		}
		s.TeamMemberships[ch.TeamID] = keptM
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "OK"})
}

func (s *Server) handleChannelPosts(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Channels[id] == nil {
		writeErr(w, http.StatusNotFound, "Channel not found")
		return
	}
	posts := append([]*mm.Post(nil), s.sortedPostsLocked(id)...)
	if since := queryInt64(r, "since"); since > 0 {
		filtered := posts[:0]
		for _, p := range posts {
			if p.CreateAt >= since {
				filtered = append(filtered, p)
			}
		}
		posts = filtered
	}
	if before := r.URL.Query().Get("before"); before != "" {
		for i, p := range posts {
			if p.ID == before {
				posts = posts[i+1:]
				break
			}
		}
	}
	page, perPage := queryInt(r, "page", 0), queryInt(r, "per_page", 60)
	if page < 0 {
		page = 0
	}
	if perPage <= 0 {
		perPage = 60
	}
	start := page * perPage
	if start > len(posts) {
		start = len(posts)
	}
	end := start + perPage
	if end > len(posts) {
		end = len(posts)
	}
	s.writePostListLocked(w, posts[start:end], len(posts) > end)
}

func (s *Server) writePostListLocked(w http.ResponseWriter, posts []*mm.Post, hasNext bool) {
	order := make([]string, 0, len(posts))
	byID := make(map[string]*mm.Post, len(posts))
	for _, p := range posts {
		order = append(order, p.ID)
		byID[p.ID] = p
	}
	pl := mm.PostList{Order: order, Posts: byID, HasNext: hasNext}
	if hasNext && len(posts) > 0 {
		pl.NextPostID = posts[len(posts)-1].ID
	}
	writeJSON(w, http.StatusOK, pl)
}

func (s *Server) handleGetPost(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.Posts[r.PathValue("id")]
	if p == nil {
		writeErr(w, http.StatusNotFound, "Post not found")
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleCreatePost(w http.ResponseWriter, r *http.Request) {
	var req mm.CreatePostRequest
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, 400, "invalid JSON body")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := s.Channels[req.ChannelID]
	if ch == nil {
		writeErr(w, http.StatusNotFound, "Channel not found")
		return
	}
	if strings.TrimSpace(req.Message) == "" {
		writeErr(w, http.StatusBadRequest, "Invalid or missing message")
		return
	}
	if req.RootID != "" {
		root := s.Posts[req.RootID]
		if root == nil {
			writeErr(w, http.StatusNotFound, "Root post not found")
			return
		}
		if root.ChannelID != req.ChannelID {
			writeErr(w, http.StatusBadRequest, "Root post belongs to a different channel")
			return
		}
		root.ReplyCount++
	}
	s.NextToken++
	now := int64(10000 + s.NextToken)
	p := &mm.Post{
		ID: s.id("post"), ChannelID: req.ChannelID, UserID: s.Me.ID, Message: req.Message,
		RootID: req.RootID, FileIDs: req.FileIDs, Props: req.Props,
		CreateAt: now, UpdateAt: now,
	}
	s.Posts[p.ID] = p
	s.PostOrder[req.ChannelID] = append([]string{p.ID}, s.PostOrder[req.ChannelID]...)
	ch.TotalMsgCount++
	ch.LastPostAt = now
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) handleUpdatePost(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID      string `json:"id"`
		Message string `json:"message"`
	}
	if err := decodeBody(r, &body); err != nil {
		writeErr(w, 400, "invalid JSON body")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.Posts[r.PathValue("id")]
	if p == nil {
		writeErr(w, http.StatusNotFound, "Post not found")
		return
	}
	if p.UserID != s.Me.ID {
		writeErr(w, http.StatusForbidden, "You do not have the appropriate permissions.")
		return
	}
	if strings.TrimSpace(body.Message) == "" {
		writeErr(w, http.StatusBadRequest, "Invalid or missing message")
		return
	}
	p.Message = body.Message
	p.EditAt = 9000
	p.UpdateAt = 9000
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleDeletePost(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.Posts[id]
	if p == nil {
		writeErr(w, http.StatusNotFound, "Post not found")
		return
	}
	delete(s.Posts, id)
	order := s.PostOrder[p.ChannelID]
	kept := order[:0]
	for _, pid := range order {
		if pid != id {
			kept = append(kept, pid)
		}
	}
	s.PostOrder[p.ChannelID] = kept
	writeJSON(w, http.StatusOK, map[string]string{"status": "OK"})
}

func (s *Server) handlePin(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.Posts[r.PathValue("id")]
	if p == nil {
		writeErr(w, http.StatusNotFound, "Post not found")
		return
	}
	p.IsPinned = true
	writeJSON(w, http.StatusOK, map[string]string{"status": "OK"})
}

func (s *Server) handleUnpin(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.Posts[r.PathValue("id")]
	if p == nil {
		writeErr(w, http.StatusNotFound, "Post not found")
		return
	}
	p.IsPinned = false
	writeJSON(w, http.StatusOK, map[string]string{"status": "OK"})
}

func (s *Server) handlePinnedPosts(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Channels[id] == nil {
		writeErr(w, http.StatusNotFound, "Channel not found")
		return
	}
	pinned := make([]*mm.Post, 0)
	for _, p := range s.sortedPostsLocked(id) {
		if p.IsPinned {
			pinned = append(pinned, p)
		}
	}
	s.writePostListLocked(w, pinned, false)
}

func (s *Server) handleThread(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.Posts[id]
	if p == nil {
		writeErr(w, http.StatusNotFound, "Post not found")
		return
	}
	threadID := p.ID
	if p.RootID != "" {
		threadID = p.RootID
	}
	posts := make([]*mm.Post, 0)
	for _, candidate := range s.Posts {
		if candidate.ID == threadID || candidate.RootID == threadID {
			posts = append(posts, candidate)
		}
	}
	sort.SliceStable(posts, func(i, j int) bool { return posts[i].CreateAt < posts[j].CreateAt })
	if perPage := queryInt(r, "perPage", 0); perPage > 0 && len(posts) > perPage {
		posts = posts[:perPage]
	}
	s.writePostListLocked(w, posts, false)
}

func (s *Server) handleSearchPosts(w http.ResponseWriter, r *http.Request) {
	var req mm.SearchPostsRequest
	if err := decodeBody(r, &req); err != nil {
		writeErr(w, 400, "invalid JSON body")
		return
	}
	teamID := r.PathValue("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.SearchPostsOverride != nil {
		writeJSON(w, http.StatusOK, s.SearchPostsOverride)
		return
	}
	inChannel := ""
	var tokens []string
	for _, tok := range strings.Fields(strings.ToLower(req.Terms)) {
		if strings.HasPrefix(tok, "in:") {
			inChannel = strings.TrimPrefix(tok, "in:")
			continue
		}
		if strings.HasPrefix(tok, "from:") {
			continue
		}
		tokens = append(tokens, tok)
	}
	var matched []*mm.Post
	matches := make(map[string][]string)
	for _, p := range s.Posts {
		ch := s.Channels[p.ChannelID]
		if ch == nil {
			continue
		}
		if teamID != "" && ch.TeamID != teamID {
			continue
		}
		if inChannel != "" && !strings.EqualFold(ch.Name, inChannel) {
			continue
		}
		msg := strings.ToLower(p.Message)
		ok := len(tokens) > 0
		for _, tok := range tokens {
			hit := strings.Contains(msg, tok)
			if req.IsOrSearch {
				if hit {
					ok = true
				}
			} else if !hit {
				ok = false
			}
		}
		if req.IsOrSearch {
			ok = false
			for _, tok := range tokens {
				if strings.Contains(msg, tok) {
					ok = true
				}
			}
		}
		if !ok {
			continue
		}
		matched = append(matched, p)
		matches[p.ID] = tokens
	}
	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].CreateAt != matched[j].CreateAt {
			return matched[i].CreateAt > matched[j].CreateAt
		}
		return matched[i].ID < matched[j].ID
	})
	page, perPage := req.Page, req.PerPage
	if perPage <= 0 {
		perPage = 60
	}
	start := page * perPage
	if start > len(matched) {
		start = len(matched)
	}
	end := start + perPage
	if end > len(matched) {
		end = len(matched)
	}
	pagePosts := matched[start:end]
	order := make([]string, 0, len(pagePosts))
	byID := make(map[string]*mm.Post, len(pagePosts))
	for _, p := range pagePosts {
		order = append(order, p.ID)
		byID[p.ID] = p
	}
	writeJSON(w, http.StatusOK, mm.SearchPostsResult{Order: order, Posts: byID, Matches: matches})
}

func (s *Server) handleListReactions(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Posts[id] == nil {
		writeErr(w, http.StatusNotFound, "Post not found")
		return
	}
	out := make([]mm.Reaction, 0)
	for _, rx := range s.Reactions {
		if rx.PostID == id {
			out = append(out, rx)
		}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAddReaction(w http.ResponseWriter, r *http.Request) {
	var rx mm.Reaction
	if err := decodeBody(r, &rx); err != nil {
		writeErr(w, 400, "invalid JSON body")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Posts[rx.PostID] == nil {
		writeErr(w, http.StatusNotFound, "Post not found")
		return
	}
	if rx.UserID == "" {
		rx.UserID = s.Me.ID
	}
	rx.CreateAt = 9500
	for _, existing := range s.Reactions {
		if existing.UserID == rx.UserID && existing.PostID == rx.PostID && existing.EmojiName == rx.EmojiName {
			writeJSON(w, http.StatusCreated, existing)
			return
		}
	}
	s.Reactions = append(s.Reactions, rx)
	writeJSON(w, http.StatusCreated, rx)
}

func (s *Server) handleRemoveReaction(w http.ResponseWriter, r *http.Request) {
	uid, pid, emoji := r.PathValue("uid"), r.PathValue("pid"), r.PathValue("emoji")
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.Reactions[:0]
	found := false
	for _, rx := range s.Reactions {
		if rx.UserID == uid && rx.PostID == pid && rx.EmojiName == emoji {
			found = true
			continue
		}
		kept = append(kept, rx)
	}
	s.Reactions = kept
	if !found {
		writeErr(w, http.StatusNotFound, "Reaction not found")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "OK"})
}

func (s *Server) handleUploadFile(w http.ResponseWriter, r *http.Request) {
	filename, content, err := parseMultipartFile(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "Unable to parse file upload: "+err.Error())
		return
	}
	channelID := r.URL.Query().Get("channel_id")
	if channelID == "" {
		channelID = r.FormValue("channel_id")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Channels[channelID] == nil {
		writeErr(w, http.StatusNotFound, "Channel not found")
		return
	}
	fi := &mm.FileInfo{
		ID: s.id("file"), UserID: s.Me.ID, ChannelID: channelID, Name: filename,
		Size: int64(len(content)), MimeType: "application/octet-stream", CreateAt: 9600,
	}
	s.Files[fi.ID] = fi
	s.FileContents[fi.ID] = content
	writeJSON(w, http.StatusCreated, mm.UploadResponse{FileInfos: []mm.FileInfo{*fi}})
}

func (s *Server) handleFileInfo(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fi := s.Files[r.PathValue("id")]
	if fi == nil {
		writeErr(w, http.StatusNotFound, "File not found")
		return
	}
	writeJSON(w, http.StatusOK, fi)
}

func (s *Server) handleFileLink(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.FileLinkErrorStatus != 0 {
		msg := s.FileLinkErrorMsg
		if msg == "" {
			msg = "Public file links are disabled"
		}
		writeErr(w, s.FileLinkErrorStatus, msg)
		return
	}
	id := r.PathValue("id")
	if s.Files[id] == nil {
		writeErr(w, http.StatusNotFound, "File not found")
		return
	}
	link := s.FileLinks[id]
	if link == "" {
		link = s.URL + "/files/" + id
	}
	writeJSON(w, http.StatusOK, map[string]string{"link": link})
}

func (s *Server) handleDownloadFile(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	id := r.PathValue("id")
	fi := s.Files[id]
	content := append([]byte(nil), s.FileContents[id]...)
	truncateAfter := s.FileStreamTruncateAfter
	s.mu.Unlock()
	if fi == nil {
		writeErr(w, http.StatusNotFound, "File not found")
		return
	}
	w.Header().Set("Content-Type", fi.MimeType)
	if truncateAfter > 0 && truncateAfter < len(content) {
		// Advertise the full length but write fewer bytes so the client observes
		// an unexpected EOF mid-stream (used to test partial-download cleanup).
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(content)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(content[:truncateAfter])
		return
	}
	writeHeaderWithLength(w, content)
}

func writeHeaderWithLength(w http.ResponseWriter, data []byte) {
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

func (s *Server) bookmarkFailure() (int, string, bool) {
	if s.BookmarkErrorStatus != 0 {
		msg := s.BookmarkErrorMsg
		if msg == "" {
			msg = "Channel bookmarks are not available in this edition"
		}
		return s.BookmarkErrorStatus, msg, true
	}
	return 0, "", false
}

func (s *Server) handleListBookmarks(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	if status, msg, failed := s.bookmarkFailure(); failed {
		writeErr(w, status, msg)
		return
	}
	if s.Channels[id] == nil {
		writeErr(w, http.StatusNotFound, "Channel not found")
		return
	}
	list := s.Bookmarks[id]
	if list == nil {
		list = []mm.ChannelBookmark{}
	}
	writeJSON(w, http.StatusOK, list)
}

func bookmarkField(body map[string]any, key string) (string, bool) {
	v, ok := body[key]
	if !ok {
		return "", false
	}
	str, _ := v.(string)
	return str, true
}

func (s *Server) handleCreateBookmark(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body map[string]any
	if err := decodeBody(r, &body); err != nil {
		writeErr(w, 400, "invalid JSON body")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if status, msg, failed := s.bookmarkFailure(); failed {
		writeErr(w, status, msg)
		return
	}
	if s.Channels[id] == nil {
		writeErr(w, http.StatusNotFound, "Channel not found")
		return
	}
	bm := mm.ChannelBookmark{ID: s.id("bm"), ChannelID: id, OwnerID: s.Me.ID, CreateAt: 9000, UpdateAt: 9000, SortOrder: int64(len(s.Bookmarks[id])+1) * 1000}
	bm.DisplayName, _ = bookmarkField(body, "display_name")
	bm.Type, _ = bookmarkField(body, "type")
	bm.LinkURL, _ = bookmarkField(body, "link_url")
	bm.FileID, _ = bookmarkField(body, "file_id")
	bm.ImageURL, _ = bookmarkField(body, "image_url")
	bm.Emoji, _ = bookmarkField(body, "emoji")
	if bm.DisplayName == "" || (bm.Type != "link" && bm.Type != "file") {
		writeErr(w, 400, "Invalid bookmark: display_name and type (link or file) are required")
		return
	}
	s.Bookmarks[id] = append(s.Bookmarks[id], bm)
	writeJSON(w, http.StatusCreated, bm)
}

func (s *Server) handleUpdateBookmark(w http.ResponseWriter, r *http.Request) {
	id, bid := r.PathValue("id"), r.PathValue("bid")
	var body map[string]any
	if err := decodeBody(r, &body); err != nil {
		writeErr(w, 400, "invalid JSON body")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if status, msg, failed := s.bookmarkFailure(); failed {
		writeErr(w, status, msg)
		return
	}
	list := s.Bookmarks[id]
	for i := range list {
		if list[i].ID != bid {
			continue
		}
		if v, ok := bookmarkField(body, "display_name"); ok {
			list[i].DisplayName = v
		}
		if v, ok := bookmarkField(body, "link_url"); ok {
			list[i].LinkURL = v
		}
		if v, ok := bookmarkField(body, "file_id"); ok {
			list[i].FileID = v
		}
		if v, ok := bookmarkField(body, "image_url"); ok {
			list[i].ImageURL = v
		}
		if v, ok := bookmarkField(body, "emoji"); ok {
			list[i].Emoji = v
		}
		s.Bookmarks[id] = list
		writeJSON(w, http.StatusOK, mm.BookmarkUpdateResponse{Updated: &list[i]})
		return
	}
	writeErr(w, http.StatusNotFound, "Bookmark not found")
}

func (s *Server) handleDeleteBookmark(w http.ResponseWriter, r *http.Request) {
	id, bid := r.PathValue("id"), r.PathValue("bid")
	s.mu.Lock()
	defer s.mu.Unlock()
	if status, msg, failed := s.bookmarkFailure(); failed {
		writeErr(w, status, msg)
		return
	}
	list := s.Bookmarks[id]
	for i := range list {
		if list[i].ID == bid {
			removed := list[i]
			s.Bookmarks[id] = append(list[:i], list[i+1:]...)
			writeJSON(w, http.StatusOK, removed)
			return
		}
	}
	writeErr(w, http.StatusNotFound, "Bookmark not found")
}

func (s *Server) handleBookmarkSortOrder(w http.ResponseWriter, r *http.Request) {
	id, bid := r.PathValue("id"), r.PathValue("bid")
	var order int64
	if err := decodeBody(r, &order); err != nil {
		writeErr(w, 400, "invalid sort order body")
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if status, msg, failed := s.bookmarkFailure(); failed {
		writeErr(w, status, msg)
		return
	}
	list := s.Bookmarks[id]
	found := false
	for i := range list {
		if list[i].ID == bid {
			list[i].SortOrder = order
			found = true
		}
	}
	if !found {
		writeErr(w, http.StatusNotFound, "Bookmark not found")
		return
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].SortOrder < list[j].SortOrder })
	s.Bookmarks[id] = list
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleArchiveChannel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Channels[id] == nil {
		writeErr(w, http.StatusNotFound, "Channel not found")
		return
	}
	delete(s.Channels, id)
	writeJSON(w, http.StatusOK, map[string]string{"status": "OK"})
}

func (s *Server) handleGetChannelMember(w http.ResponseWriter, r *http.Request) {
	id, uid := r.PathValue("id"), r.PathValue("uid")
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.Channels[id] == nil {
		writeErr(w, http.StatusNotFound, "Channel not found")
		return
	}
	for _, m := range s.ChannelMembers[id] {
		if m.UserID == uid {
			writeJSON(w, http.StatusOK, m)
			return
		}
	}
	writeErr(w, http.StatusNotFound, "Channel member not found")
}
