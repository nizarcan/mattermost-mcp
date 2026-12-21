package policy

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nizarcan/mattermost-mcp/internal/mm"
	"github.com/nizarcan/mattermost-mcp/internal/mmtest"
)

func TestParseAllowlist(t *testing.T) {
	a, err := ParseAllowlist(" can , eng/general , @Alex , other/random ", []string{"team-id-1"}, []string{"chan-id-1"})
	if err != nil {
		t.Fatalf("ParseAllowlist: %v", err)
	}
	if !a.Configured || a.AllowAll || !a.Restricted() {
		t.Fatalf("unexpected flags: %+v", a)
	}
	for _, want := range []string{"eng"} {
		if _, ok := a.TeamSlugs[want]; !ok {
			t.Errorf("missing team slug %q", want)
		}
	}
	if _, ok := a.TeamSlugs["other"]; ok {
		t.Errorf("team/channel entry must not grant whole-team access")
	}
	if _, ok := a.ChannelRefs["eng"]["general"]; !ok {
		t.Errorf("missing eng/general channel ref")
	}
	if _, ok := a.ChannelRefs["other"]["random"]; !ok {
		t.Errorf("missing other/random channel ref")
	}
	if _, ok := a.DMUsers["alex"]; !ok {
		t.Errorf("missing @alex DM user")
	}
	if _, ok := a.TeamIDs["team-id-1"]; !ok {
		t.Errorf("missing team ID")
	}
	if _, ok := a.ChannelIDs["chan-id-1"]; !ok {
		t.Errorf("missing channel ID")
	}

	// Empty config is unrestricted.
	empty, err := ParseAllowlist("", nil, nil)
	if err != nil || empty.Configured || empty.Restricted() {
		t.Fatalf("empty allowlist: %+v err=%v", empty, err)
	}
	// "*" makes everything unrestricted.
	star, err := ParseAllowlist("*, eng/general", nil, nil)
	if err != nil || !star.AllowAll || star.Restricted() {
		t.Fatalf("wildcard allowlist: %+v err=%v", star, err)
	}
	starIDs, err := ParseAllowlist("", []string{"*"}, nil)
	if err != nil || !starIDs.AllowAll || starIDs.Restricted() {
		t.Fatalf("wildcard ID allowlist: %+v err=%v", starIDs, err)
	}

	invalid := []struct {
		grammar string
		teams   []string
		chans   []string
	}{
		{"@", nil, nil},
		{"@bad user", nil, nil},
		{"eng/", nil, nil},
		{"/general", nil, nil},
		{"eng/a/b", nil, nil},
		{"team name", nil, nil},
		{"", []string{"bad,id"}, nil},
		{"", []string{"bad id"}, nil},
		{"", nil, []string{"bad/id"}},
		{"", nil, []string{"@bad"}},
	}
	for _, tc := range invalid {
		if _, err := ParseAllowlist(tc.grammar, tc.teams, tc.chans); err == nil {
			t.Errorf("ParseAllowlist(%q, %v, %v) should fail", tc.grammar, tc.teams, tc.chans)
		}
	}
}

func TestValidateMessageAndMentions(t *testing.T) {
	short := NewGuard(nil, Options{MaxMessageLen: 5})
	if err := short.ValidateMessage("hello", true); err != nil {
		t.Errorf("5 runes should pass: %v", err)
	}
	if err := short.ValidateMessage("😀😀😀😀😀", true); err != nil {
		t.Errorf("5 emoji should pass (code points not bytes): %v", err)
	}
	if err := short.ValidateMessage("😀😀😀😀😀😀", true); err == nil || !strings.Contains(err.Error(), "6 Unicode code points (limit 5)") {
		t.Errorf("6 emoji should fail with code point error, got %v", err)
	}
	if err := short.ValidateMessage("   ", true); err == nil || !strings.Contains(err.Error(), "must not be empty") {
		t.Errorf("blank message should fail, got %v", err)
	}
	if err := short.ValidateMessage("", true); err == nil {
		t.Errorf("empty message should fail")
	}
	g := NewGuard(nil, Options{})
	blocked := []string{
		"@all", "hey @channel", "ping @here!", "@ALL", "look @ChAnNeL now", "`@here`", "(@all)", "x\n@channel",
	}
	for _, msg := range blocked {
		if err := g.ValidateMessage(msg, false); err == nil || !strings.Contains(err.Error(), "not allowed") {
			t.Errorf("ValidateMessage(%q) should refuse, got %v", msg, err)
		}
	}
	allowed := []string{"@allison", "email@all.com", "@channels", "hello @alex", "@heretic", "x@here", "nothing"}
	for _, msg := range allowed {
		if err := g.ValidateMessage(msg, false); err != nil {
			t.Errorf("ValidateMessage(%q) should pass, got %v", msg, err)
		}
	}
	if m := FindForbiddenMention("go @channel"); m != "channel" {
		t.Errorf("FindForbiddenMention = %q", m)
	}
	if err := g.ValidateAttachments([]any{map[string]any{"text": "attached @here"}}); err == nil || !strings.Contains(err.Error(), "attachments refused") {
		t.Errorf("attachment mention should be refused, got %v", err)
	}
	if err := g.ValidateAttachments([]any{map[string]any{"text": "clean attachment"}}); err != nil {
		t.Errorf("clean attachment should pass: %v", err)
	}
	if err := g.ValidateAttachments(nil); err != nil {
		t.Errorf("nil attachments should pass: %v", err)
	}
}

func TestWriteAndDestructiveGates(t *testing.T) {
	readOnly := NewGuard(nil, Options{})
	if err := readOnly.CheckWrite(); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("read-only CheckWrite = %v", err)
	}
	if err := readOnly.RecordWrite(); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("read-only RecordWrite = %v", err)
	}
	if err := readOnly.CheckDestructive(true); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("read-only CheckDestructive = %v", err)
	}

	writeOnly := NewGuard(nil, Options{WriteEnabled: true, WriteLimit: 10})
	if err := writeOnly.CheckWrite(); err != nil {
		t.Fatalf("write mode CheckWrite: %v", err)
	}
	if err := writeOnly.CheckDestructive(true); err == nil || !strings.Contains(err.Error(), "destructive tools are disabled") {
		t.Fatalf("write-only destructive = %v", err)
	}

	full := NewGuard(nil, Options{WriteEnabled: true, DestructiveEnabled: true})
	if err := full.CheckDestructive(false); err == nil || !strings.Contains(err.Error(), "confirm: true") {
		t.Fatalf("destructive without confirm = %v", err)
	}
	if err := full.CheckDestructive(true); err != nil {
		t.Fatalf("destructive with confirm: %v", err)
	}
	// DestructiveEnabled without WriteEnabled must still be refused.
	misconfigured := NewGuard(nil, Options{DestructiveEnabled: true})
	if err := misconfigured.CheckDestructive(true); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("destructive without writes = %v", err)
	}
}

func TestRecordWriteSlidingWindow(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	g := NewGuard(nil, Options{WriteEnabled: true, WriteLimit: 2, WriteWindow: 10 * time.Minute})
	g.now = func() time.Time { return now }

	if err := g.RecordWrite(); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	if err := g.RecordWrite(); err != nil {
		t.Fatal(err)
	}
	now = now.Add(4 * time.Minute) // 5 minutes after first, 4 after second
	err := g.RecordWrite()
	if err == nil || !strings.Contains(err.Error(), "rate limit exceeded") || !strings.Contains(err.Error(), "retry in 300s") {
		t.Fatalf("expected rate limit with retry 300s, got %v", err)
	}
	now = now.Add(5*time.Minute + time.Second) // first write expires
	if err := g.RecordWrite(); err != nil {
		t.Fatalf("after window should allow: %v", err)
	}
	// Second slot is still blocked until its own 10 minutes pass.
	if err := g.RecordWrite(); err == nil {
		t.Fatalf("expected limit still active for the second slot")
	}
	now = now.Add(5 * time.Minute)
	if err := g.RecordWrite(); err != nil {
		t.Fatalf("after second slot expires should allow: %v", err)
	}
}

func TestRecordWriteDisabledAndConcurrent(t *testing.T) {
	// Limit 0 disables rate limiting.
	unlimited := NewGuard(nil, Options{WriteEnabled: true, WriteLimit: 0})
	for i := 0; i < 100; i++ {
		if err := unlimited.RecordWrite(); err != nil {
			t.Fatalf("unlimited write %d failed: %v", i, err)
		}
	}
	// Concurrent callers cannot exceed the limit.
	limited := NewGuard(nil, Options{WriteEnabled: true, WriteLimit: 3, WriteWindow: 10 * time.Minute})
	var allowed atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if limited.RecordWrite() == nil {
				allowed.Add(1)
			}
		}()
	}
	wg.Wait()
	if allowed.Load() != 3 {
		t.Fatalf("concurrent writes allowed = %d, want 3", allowed.Load())
	}
}

func TestAllowlistChecksAgainstFake(t *testing.T) {
	fake := mmtest.New()
	defer fake.Close()
	client, err := mm.NewClient(mm.Options{BaseURL: fake.URL, AuthMode: "token", Token: fake.Token, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	chGeneral, _ := client.GetChannel(ctx, "ch-general")
	chAlerts, _ := client.GetChannel(ctx, "ch-alerts")
	chOther, _ := client.GetChannel(ctx, "ch-other")
	chDMAlex, _ := client.GetChannel(ctx, "ch-dm-alex")
	chDMBob, _ := client.GetChannel(ctx, "ch-dm-bob")
	chGroup, _ := client.GetChannel(ctx, "ch-group-ab")
	teamCan, _ := client.GetTeam(ctx, "team-eng")
	teamOther, _ := client.GetTeam(ctx, "team-other")

	guardWith := func(grammar string, teamIDs, channelIDs []string) *Guard {
		a, err := ParseAllowlist(grammar, teamIDs, channelIDs)
		if err != nil {
			t.Fatal(err)
		}
		return NewGuard(client, Options{Allowlist: a})
	}

	// Unrestricted when no entries.
	unrestricted := NewGuard(client, Options{})
	for _, ch := range []*mm.Channel{chGeneral, chOther, chDMAlex, chGroup} {
		if err := unrestricted.CheckChannel(ctx, ch); err != nil {
			t.Errorf("unrestricted denied %s: %v", ch.ID, err)
		}
	}

	// team/channel grammar.
	g := guardWith("eng/general", nil, nil)
	if err := g.CheckChannel(ctx, chGeneral); err != nil {
		t.Errorf("eng/general should allow general: %v", err)
	}
	for _, ch := range []*mm.Channel{chAlerts, chOther, chDMAlex, chGroup} {
		err := g.CheckChannel(ctx, ch)
		if err == nil || !IsAccessDenied(err) {
			t.Errorf("eng/general should deny %s with AccessDeniedError, got %v", ch.ID, err)
		}
	}
	if err := g.CheckTeam(ctx, teamCan); err != nil {
		t.Errorf("eng/general should allow team metadata for eng: %v", err)
	}
	if err := g.CheckTeam(ctx, teamOther); err == nil {
		t.Errorf("eng/general should deny team other")
	}
	if err := g.CheckTeamCreate(ctx, teamCan); err == nil || !strings.Contains(err.Error(), "team-level allowlist access") {
		t.Errorf("eng/general should deny channel creation: %v", err)
	}

	// team grammar.
	g = guardWith("eng", nil, nil)
	for _, ch := range []*mm.Channel{chGeneral, chAlerts} {
		if err := g.CheckChannel(ctx, ch); err != nil {
			t.Errorf("eng should allow %s: %v", ch.ID, err)
		}
	}
	for _, ch := range []*mm.Channel{chOther, chDMAlex, chGroup} {
		if err := g.CheckChannel(ctx, ch); err == nil || !IsAccessDenied(err) {
			t.Errorf("eng should deny %s, got %v", ch.ID, err)
		}
	}
	if err := g.CheckTeamCreate(ctx, teamCan); err != nil {
		t.Errorf("eng should allow channel creation: %v", err)
	}

	// DM grammar.
	g = guardWith("@alex", nil, nil)
	if err := g.CheckChannel(ctx, chDMAlex); err != nil {
		t.Errorf("@alex should allow DM with alex: %v", err)
	}
	for _, ch := range []*mm.Channel{chDMBob, chGroup, chGeneral} {
		if err := g.CheckChannel(ctx, ch); err == nil || !IsAccessDenied(err) {
			t.Errorf("@alex should deny %s, got %v", ch.ID, err)
		}
	}
	if err := g.CheckDMUsername(ctx, "Alex"); err != nil {
		t.Errorf("@alex should allow pre-check for Alex: %v", err)
	}
	if err := g.CheckDMUsername(ctx, "bob"); err == nil || !IsAccessDenied(err) {
		t.Errorf("@alex should deny pre-check for bob: %v", err)
	}
	if err := g.CheckGroupUsernames(ctx, []string{"alex"}); err != nil {
		t.Errorf("@alex should allow group of alex: %v", err)
	}
	if err := g.CheckGroupUsernames(ctx, []string{"alex", "bob"}); err == nil || !IsAccessDenied(err) {
		t.Errorf("@alex should deny group with bob: %v", err)
	}
	if err := g.CheckTeam(ctx, teamCan); err == nil {
		t.Errorf("@alex should deny team metadata")
	}

	// Wildcard.
	g = guardWith("*", nil, nil)
	for _, ch := range []*mm.Channel{chGeneral, chOther, chDMAlex, chDMBob, chGroup} {
		if err := g.CheckChannel(ctx, ch); err != nil {
			t.Errorf("* should allow %s: %v", ch.ID, err)
		}
	}
	if err := g.CheckTeamCreate(ctx, teamOther); err != nil {
		t.Errorf("* should allow creation in any team: %v", err)
	}
	if err := g.CheckDMUsername(ctx, "anyone"); err != nil {
		t.Errorf("* should allow DM pre-check: %v", err)
	}

	// Team ID allowlist.
	g = guardWith("", []string{"team-other"}, nil)
	if err := g.CheckChannel(ctx, chOther); err != nil {
		t.Errorf("team-other ID allowlist should allow ch-other: %v", err)
	}
	if err := g.CheckChannel(ctx, chGeneral); err == nil || !IsAccessDenied(err) {
		t.Errorf("team-other ID allowlist should deny ch-general: %v", err)
	}
	if err := g.CheckChannel(ctx, chDMAlex); err == nil {
		t.Errorf("team ID allowlist should not allow DMs")
	}
	if err := g.CheckTeamCreate(ctx, teamOther); err != nil {
		t.Errorf("team ID allowlist should allow creating in team-other: %v", err)
	}
	if err := g.CheckTeam(ctx, teamCan); err == nil {
		t.Errorf("team ID allowlist should deny team-eng")
	}

	// Channel ID allowlist.
	g = guardWith("", nil, []string{"ch-alerts", "ch-dm-bob"})
	if err := g.CheckChannel(ctx, chAlerts); err != nil {
		t.Errorf("channel ID allowlist should allow alerts: %v", err)
	}
	if err := g.CheckChannel(ctx, chDMBob); err != nil {
		t.Errorf("channel ID allowlist should allow DM by explicit channel ID: %v", err)
	}
	if err := g.CheckChannel(ctx, chGeneral); err == nil || !IsAccessDenied(err) {
		t.Errorf("channel ID allowlist should deny general: %v", err)
	}
	if err := g.CheckTeamCreate(ctx, teamCan); err == nil {
		t.Errorf("channel ID allowlist should deny channel creation")
	}
	// Explicit DM channel ID permits the channel check, but @username pre-check still requires an entry.
	if err := g.CheckDMUsername(ctx, "bob"); err == nil {
		t.Errorf("channel-only allowlist engnot pre-authorize a new DM by username")
	}

	// Explicit nil client with restricted allowlist fails closed for team channels.
	noClient := NewGuard(nil, Options{Allowlist: g.Allowlist()})
	if err := noClient.CheckChannel(ctx, chOther); err == nil {
		t.Errorf("restricted guard without client should not allow unresolved team channels")
	}
}

func TestUserViewEmailRedaction(t *testing.T) {
	u := &mm.User{ID: "u1", Username: "alice", FirstName: "Alice", Email: "alice@example.com", Roles: "system_user", IsBot: true}
	hidden := NewGuard(nil, Options{}).UserView(u)
	if _, ok := hidden["email"]; ok {
		t.Fatalf("email key must be absent by default: %v", hidden)
	}
	if hidden["username"] != "alice" || hidden["first_name"] != "Alice" {
		t.Fatalf("unexpected base fields: %v", hidden)
	}
	shown := NewGuard(nil, Options{ShowEmails: true}).UserView(u)
	if shown["email"] != "alice@example.com" {
		t.Fatalf("ShowEmails should include email: %v", shown)
	}
	if NewGuard(nil, Options{}).UserView(nil) != nil {
		t.Fatalf("nil user should map to nil")
	}
}
