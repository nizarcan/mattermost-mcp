// Package policy enforces the server-side safety guardrails: read-only and
// destructive gating, channel/team/DM allowlists, mention refusal, message
// length limits, write rate limiting, and email redaction.
package policy

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nizarcan/mattermost-mcp/internal/mm"
)

var forbiddenMentionRE = regexp.MustCompile(`(?i)(^|[^a-z0-9_])@(all|channel|here)([^a-z0-9_]|$)`)

// FindForbiddenMention returns the matching @all, @channel, or @here name
// (without @) when text contains a forbidden channel-wide mention.
func FindForbiddenMention(text string) string {
	m := forbiddenMentionRE.FindStringSubmatch(text)
	if len(m) < 3 {
		return ""
	}
	return strings.ToLower(m[2])
}

// Allowlist is the parsed form of MATTERMOST_ALLOWLIST plus the ID-based
// MATTERMOST_TEAM_ALLOWLIST and MATTERMOST_CHANNEL_ALLOWLIST lists.
//
// MATTERMOST_ALLOWLIST grammar (comma-separated):
//
//	myteam          all channels in team "myteam"
//	myteam/general  only channel "general" in team "myteam"
//	@alex           direct messages with user "alex"
//	*               everything in the account
type Allowlist struct {
	Configured  bool
	AllowAll    bool
	TeamSlugs   map[string]struct{}
	ChannelRefs map[string]map[string]struct{}
	DMUsers     map[string]struct{}
	TeamIDs     map[string]struct{}
	ChannelIDs  map[string]struct{}
}

func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// ParseAllowlist parses and validates the allowlist settings. Invalid entries
// are rejected with the offending token named.
func ParseAllowlist(grammar string, teamIDs, channelIDs []string) (*Allowlist, error) {
	a := &Allowlist{
		TeamSlugs:   make(map[string]struct{}),
		ChannelRefs: make(map[string]map[string]struct{}),
		DMUsers:     make(map[string]struct{}),
		TeamIDs:     make(map[string]struct{}),
		ChannelIDs:  make(map[string]struct{}),
	}
	for _, tok := range splitCSV(grammar) {
		a.Configured = true
		switch {
		case tok == "*":
			a.AllowAll = true
		case strings.HasPrefix(tok, "@"):
			user := strings.ToLower(strings.TrimPrefix(tok, "@"))
			if user == "" || strings.ContainsAny(user, "@/\\ \t\r\n") {
				return nil, fmt.Errorf("invalid MATTERMOST_ALLOWLIST entry %q: expected @username", tok)
			}
			a.DMUsers[user] = struct{}{}
		case strings.Contains(tok, "/"):
			parts := strings.Split(tok, "/")
			if len(parts) != 2 {
				return nil, fmt.Errorf("invalid MATTERMOST_ALLOWLIST entry %q: expected team/channel", tok)
			}
			team := strings.ToLower(strings.TrimSpace(parts[0]))
			channel := strings.ToLower(strings.TrimSpace(parts[1]))
			if team == "" || channel == "" || strings.ContainsAny(team, " \t\r\n") || strings.ContainsAny(channel, " \t\r\n") {
				return nil, fmt.Errorf("invalid MATTERMOST_ALLOWLIST entry %q: expected team/channel", tok)
			}
			if a.ChannelRefs[team] == nil {
				a.ChannelRefs[team] = make(map[string]struct{})
			}
			a.ChannelRefs[team][channel] = struct{}{}
		default:
			team := strings.ToLower(tok)
			if team == "" || strings.ContainsAny(team, " \t\r\n") {
				return nil, fmt.Errorf("invalid MATTERMOST_ALLOWLIST entry %q: expected team, team/channel, @username, or *", tok)
			}
			a.TeamSlugs[team] = struct{}{}
		}
	}
	for _, raw := range teamIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		a.Configured = true
		if id == "*" {
			a.AllowAll = true
			continue
		}
		if strings.ContainsAny(id, " \t\r\n,/@") {
			return nil, fmt.Errorf("invalid MATTERMOST_TEAM_ALLOWLIST entry %q: expected team IDs", raw)
		}
		a.TeamIDs[id] = struct{}{}
	}
	for _, raw := range channelIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		a.Configured = true
		if id == "*" {
			a.AllowAll = true
			continue
		}
		if strings.ContainsAny(id, " \t\r\n,/@") {
			return nil, fmt.Errorf("invalid MATTERMOST_CHANNEL_ALLOWLIST entry %q: expected channel IDs", raw)
		}
		a.ChannelIDs[id] = struct{}{}
	}
	return a, nil
}

// Restricted reports whether the allowlist limits access (entries configured
// and "*" not present).
func (a *Allowlist) Restricted() bool {
	return a != nil && a.Configured && !a.AllowAll
}

// AccessDeniedError indicates an allowlist refusal.
type AccessDeniedError struct {
	Resource string
	ID       string
	Name     string
	Reason   string
}

func (e *AccessDeniedError) Error() string {
	label := e.Resource
	if e.Name != "" {
		label += fmt.Sprintf(" %q", e.Name)
	}
	if e.ID != "" {
		label += fmt.Sprintf(" (id %s)", e.ID)
	}
	reason := e.Reason
	if reason == "" {
		reason = "outside the configured scope"
	}
	return fmt.Sprintf("access denied by allowlist: %s is %s; allowed forms are team, team/channel, @username, or * in MATTERMOST_ALLOWLIST, or explicit team/channel IDs in MATTERMOST_TEAM_ALLOWLIST / MATTERMOST_CHANNEL_ALLOWLIST", label, reason)
}

// IsAccessDenied reports whether err is an allowlist refusal.
func IsAccessDenied(err error) bool {
	var de *AccessDeniedError
	return errors.As(err, &de)
}

// Guard combines the runtime policy checks.
type Guard struct {
	client *mm.Client
	allow  *Allowlist

	writeEnabled       bool
	destructiveEnabled bool
	showEmails         bool
	maxMessageLen      int
	writeLimit         int
	writeWindow        time.Duration

	now  func() time.Time
	mu   sync.Mutex
	sent []time.Time
}

// Options configures a Guard.
type Options struct {
	Allowlist          *Allowlist
	WriteEnabled       bool
	DestructiveEnabled bool
	ShowEmails         bool
	MaxMessageLen      int
	WriteLimit         int
	WriteWindow        time.Duration
}

// NewGuard creates a Guard. A nil allowlist means unrestricted.
func NewGuard(client *mm.Client, opts Options) *Guard {
	if opts.Allowlist == nil {
		opts.Allowlist, _ = ParseAllowlist("", nil, nil)
	}
	window := opts.WriteWindow
	if window <= 0 {
		window = 10 * time.Minute
	}
	maxLen := opts.MaxMessageLen
	if maxLen <= 0 {
		maxLen = 16383
	}
	return &Guard{
		client:             client,
		allow:              opts.Allowlist,
		writeEnabled:       opts.WriteEnabled,
		destructiveEnabled: opts.WriteEnabled && opts.DestructiveEnabled,
		showEmails:         opts.ShowEmails,
		maxMessageLen:      maxLen,
		writeLimit:         opts.WriteLimit,
		writeWindow:        window,
		now:                time.Now,
	}
}

// Allowlist returns the parsed allowlist.
func (g *Guard) Allowlist() *Allowlist { return g.allow }

// WriteEnabled reports whether mutating tools may run.
func (g *Guard) WriteEnabled() bool { return g.writeEnabled }

// DestructiveEnabled reports whether destructive tools may run.
func (g *Guard) DestructiveEnabled() bool { return g.destructiveEnabled }

// ShowEmails reports whether user email addresses are included in outputs.
func (g *Guard) ShowEmails() bool { return g.showEmails }

// CheckWrite is a defense-in-depth check used by every mutating tool in
// addition to hiding those tools from tools/list in read-only mode.
func (g *Guard) CheckWrite() error {
	if !g.writeEnabled {
		return fmt.Errorf("server is in read-only mode: mutating tools are disabled (enable writes with MATTERMOST_ENABLE_WRITE=1, MATTERMOST_READ_ONLY=false, or --read-only=false)")
	}
	return nil
}

// CheckDestructive enforces write mode, destructive mode, and confirm=true.
func (g *Guard) CheckDestructive(confirm bool) error {
	if err := g.CheckWrite(); err != nil {
		return err
	}
	if !g.destructiveEnabled {
		return fmt.Errorf("destructive tools are disabled: set MATTERMOST_ALLOW_DESTRUCTIVE=1 (or --allow-destructive) together with writes to enable them")
	}
	if !confirm {
		return fmt.Errorf("destructive operation refused: pass confirm: true to confirm this action")
	}
	return nil
}

func channelKind(ch *mm.Channel) string {
	switch ch.Type {
	case "D":
		return "direct message channel"
	case "G":
		return "group message channel"
	default:
		return "channel"
	}
}

func (g *Guard) denyChannel(ch *mm.Channel, reason string) error {
	if ch == nil {
		return &AccessDeniedError{Resource: "channel", Reason: reason}
	}
	name := ch.Name
	if ch.Type == "D" || ch.Type == "G" {
		name = ""
	} else if ch.DisplayName != "" {
		name = ch.DisplayName
	}
	return &AccessDeniedError{Resource: channelKind(ch), ID: ch.ID, Name: name, Reason: reason}
}

func normalizedUsername(u string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(u), "@"))
}

func lower(s string) string { return strings.ToLower(s) }

// dmOtherUsername resolves the non-self participant of a DM channel. It first
// parses the canonical DM channel name "<uid1>__<uid2>" and falls back to the
// channel member list.
func (g *Guard) dmOtherUsername(ctx context.Context, ch *mm.Channel) (string, error) {
	if g.client == nil {
		return "", fmt.Errorf("allowlist check needs a Mattermost client to resolve DM participants")
	}
	me, err := g.client.Me(ctx)
	if err != nil {
		return "", fmt.Errorf("allowlist check: resolve current user: %w", err)
	}
	if parts := strings.Split(ch.Name, "__"); len(parts) == 2 {
		otherID := parts[0]
		if otherID == me.ID {
			otherID = parts[1]
		}
		if otherID != "" && otherID != me.ID {
			if u, err := g.client.GetUser(ctx, otherID); err == nil && u.Username != "" {
				return normalizedUsername(u.Username), nil
			}
		}
	}
	members, err := g.client.GetChannelMembers(ctx, ch.ID, 0, 60)
	if err != nil {
		return "", fmt.Errorf("allowlist check: resolve DM participants: %w", err)
	}
	for _, m := range members {
		if m.UserID == "" || m.UserID == me.ID {
			continue
		}
		if u, err := g.client.GetUser(ctx, m.UserID); err == nil && u.Username != "" {
			return normalizedUsername(u.Username), nil
		}
	}
	return "", fmt.Errorf("allowlist check: could not determine the other participant of DM channel %s", ch.ID)
}

// CheckChannel enforces the allowlist for a resolved channel. DM channels are
// allowed only when "*" is configured, the other participant's username has an
// @username entry, or the DM channel ID is in MATTERMOST_CHANNEL_ALLOWLIST.
// Team channels are allowed by "*", team slug, team/channel slug, team ID
// allowlist, or channel ID allowlist.
func (g *Guard) CheckChannel(ctx context.Context, ch *mm.Channel) error {
	if !g.allow.Restricted() {
		return nil
	}
	if ch == nil {
		return g.denyChannel(nil, "missing channel metadata for allowlist check")
	}
	if _, ok := g.allow.ChannelIDs[ch.ID]; ok {
		return nil
	}
	switch ch.Type {
	case "D":
		other, err := g.dmOtherUsername(ctx, ch)
		if err != nil {
			return err
		}
		if _, ok := g.allow.DMUsers[other]; ok {
			return nil
		}
		return g.denyChannel(ch, "outside the DM allowlist (add @"+other+" or * to MATTERMOST_ALLOWLIST, or the channel ID to MATTERMOST_CHANNEL_ALLOWLIST)")
	case "G":
		return g.denyChannel(ch, "outside the configured scope (group messages require * in MATTERMOST_ALLOWLIST or an explicit channel ID)")
	}
	if ch.TeamID != "" {
		if _, ok := g.allow.TeamIDs[ch.TeamID]; ok {
			return nil
		}
		if g.client == nil {
			return g.denyChannel(ch, "outside the configured scope (team lookup unavailable)")
		}
		team, err := g.client.GetTeam(ctx, ch.TeamID)
		if err != nil {
			return fmt.Errorf("allowlist check: resolve team %s: %w", ch.TeamID, err)
		}
		tn := lower(team.Name)
		tid := lower(team.ID)
		if _, ok := g.allow.TeamSlugs[tn]; ok {
			return nil
		}
		if _, ok := g.allow.TeamSlugs[tid]; ok {
			return nil
		}
		if refs := g.allow.ChannelRefs[tn]; refs != nil {
			if _, ok := refs[lower(ch.Name)]; ok {
				return nil
			}
		}
		if refs := g.allow.ChannelRefs[tid]; refs != nil {
			if _, ok := refs[lower(ch.Name)]; ok {
				return nil
			}
		}
	}
	return g.denyChannel(ch, "outside the configured scope")
}

// CheckTeam allows team-level metadata access when the team itself is
// allowlisted (*, team slug, team ID) or when team/channel entries reference
// that team.
func (g *Guard) CheckTeam(ctx context.Context, team *mm.Team) error {
	if !g.allow.Restricted() {
		return nil
	}
	if team == nil {
		return &AccessDeniedError{Resource: "team", Reason: "outside the configured scope"}
	}
	if _, ok := g.allow.TeamIDs[team.ID]; ok {
		return nil
	}
	tn, tid := lower(team.Name), lower(team.ID)
	if _, ok := g.allow.TeamSlugs[tn]; ok {
		return nil
	}
	if _, ok := g.allow.TeamSlugs[tid]; ok {
		return nil
	}
	if _, ok := g.allow.ChannelRefs[tn]; ok {
		return nil
	}
	if _, ok := g.allow.ChannelRefs[tid]; ok {
		return nil
	}
	return &AccessDeniedError{Resource: "team", ID: team.ID, Name: team.Name, Reason: "outside the configured scope"}
}

// CheckTeamCreate requires broad team-level access; team/channel entries and
// channel ID lists do not permit creating new channels.
func (g *Guard) CheckTeamCreate(ctx context.Context, team *mm.Team) error {
	if !g.allow.Restricted() {
		return nil
	}
	if team == nil {
		return &AccessDeniedError{Resource: "team", Reason: "creating channels requires team-level allowlist access"}
	}
	if _, ok := g.allow.TeamIDs[team.ID]; ok {
		return nil
	}
	tn, tid := lower(team.Name), lower(team.ID)
	if _, ok := g.allow.TeamSlugs[tn]; ok {
		return nil
	}
	if _, ok := g.allow.TeamSlugs[tid]; ok {
		return nil
	}
	return &AccessDeniedError{Resource: "team", ID: team.ID, Name: team.Name, Reason: "creating channels requires team-level allowlist access (team slug, team ID, or * in MATTERMOST_ALLOWLIST)"}
}

// CheckDMUsername pre-checks creation of a DM with username before calling the
// create-direct-channel endpoint. Only unrestricted access or an @username
// entry permits this pre-check; existing DM channel IDs still work through
// CheckChannel for already-resolved channels.
func (g *Guard) CheckDMUsername(ctx context.Context, username string) error {
	if !g.allow.Restricted() {
		return nil
	}
	u := normalizedUsername(username)
	if _, ok := g.allow.DMUsers[u]; ok {
		return nil
	}
	return &AccessDeniedError{Resource: "direct message with user", Name: "@" + u, Reason: "outside the DM allowlist (add @" + u + " or * to MATTERMOST_ALLOWLIST)"}
}

// CheckGroupUsernames permits group messages only when every participant has
// an @username entry (or access is unrestricted).
func (g *Guard) CheckGroupUsernames(ctx context.Context, usernames []string) error {
	if !g.allow.Restricted() {
		return nil
	}
	for _, raw := range usernames {
		u := normalizedUsername(raw)
		if _, ok := g.allow.DMUsers[u]; !ok {
			return &AccessDeniedError{Resource: "group message participant", Name: "@" + u, Reason: "outside the DM allowlist (add @" + u + " or * to MATTERMOST_ALLOWLIST)"}
		}
	}
	return nil
}

// ValidateMessage checks the message length in Unicode code points and rejects
// @all/@channel/@here.
func (g *Guard) ValidateMessage(message string, requireNonEmpty bool) error {
	if requireNonEmpty && strings.TrimSpace(message) == "" {
		return fmt.Errorf("message must not be empty")
	}
	if n := utf8.RuneCountInString(message); n > g.maxMessageLen {
		return fmt.Errorf("message is too long: %d Unicode code points (limit %d)", n, g.maxMessageLen)
	}
	if m := FindForbiddenMention(message); m != "" {
		return fmt.Errorf("message refused: mentions of @%s are not allowed by this server (@all, @channel, and @here are blocked)", m)
	}
	return nil
}

// ValidateAttachments scans serialized attachments for @all/@channel/@here.
func (g *Guard) ValidateAttachments(attachments any) error {
	if attachments == nil {
		return nil
	}
	data, err := json.Marshal(attachments)
	if err != nil {
		return fmt.Errorf("encode attachments: %w", err)
	}
	if m := FindForbiddenMention(string(data)); m != "" {
		return fmt.Errorf("attachments refused: mentions of @%s are not allowed by this server (@all, @channel, and @here are blocked)", m)
	}
	return nil
}

// RecordWrite enforces the sliding-window write rate limit. It must be called
// after validation and before performing a mutating API request.
func (g *Guard) RecordWrite() error {
	if err := g.CheckWrite(); err != nil {
		return err
	}
	if g.writeLimit <= 0 {
		return nil
	}
	now := g.now()
	g.mu.Lock()
	defer g.mu.Unlock()
	cutoff := now.Add(-g.writeWindow)
	keep := g.sent[:0]
	for _, ts := range g.sent {
		if ts.After(cutoff) {
			keep = append(keep, ts)
		}
	}
	g.sent = keep
	if len(g.sent) >= g.writeLimit {
		retry := g.sent[0].Add(g.writeWindow).Sub(now)
		if retry < 0 {
			retry = 0
		}
		secs := int(retry.Seconds())
		if retry > time.Duration(secs)*time.Second {
			secs++
		}
		return fmt.Errorf("write rate limit exceeded: maximum %d writes per %s; retry in %ds", g.writeLimit, formatWindow(g.writeWindow), secs)
	}
	g.sent = append(g.sent, now)
	return nil
}

func formatWindow(d time.Duration) string {
	if d%time.Minute == 0 {
		return fmt.Sprintf("%dm", int(d/time.Minute))
	}
	return d.String()
}

// WriteLimit returns the configured writes per window (0 disables limiting).
func (g *Guard) WriteLimit() int { return g.writeLimit }

// UserView returns a sanitized user map. The email key is omitted unless
// MATTERMOST_SHOW_EMAILS=1.
func (g *Guard) UserView(u *mm.User) map[string]any {
	if u == nil {
		return nil
	}
	m := map[string]any{
		"id":       u.ID,
		"username": u.Username,
	}
	if u.FirstName != "" {
		m["first_name"] = u.FirstName
	}
	if u.LastName != "" {
		m["last_name"] = u.LastName
	}
	if u.Nickname != "" {
		m["nickname"] = u.Nickname
	}
	if g.showEmails && u.Email != "" {
		m["email"] = u.Email
	}
	if u.Roles != "" {
		m["roles"] = u.Roles
	}
	if u.IsBot {
		m["is_bot"] = true
	}
	return m
}
