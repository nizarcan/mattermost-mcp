package mcpserver

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nizarcan/mattermost-mcp/internal/config"
	"github.com/nizarcan/mattermost-mcp/internal/mm"
	"github.com/nizarcan/mattermost-mcp/internal/mmtest"
)

var (
	readToolNames = []string{
		"download_file", "get_channel", "get_channel_members", "get_channel_posts", "get_direct_messages",
		"get_file_content", "get_file_info", "get_file_link", "get_me", "get_mentions", "get_pinned_posts",
		"get_post", "get_server_info", "get_team", "get_team_members", "get_thread", "get_unreads",
		"get_user", "get_user_status", "list_bookmarks", "list_channels", "list_public_channels", "list_reactions",
		"list_teams", "search_posts", "search_users",
	}
	writeToolNames = []string{
		"add_member", "add_reaction", "create_bookmark", "create_channel", "create_dm", "edit_post", "join_channel",
		"leave_channel", "mark_channel_read", "pin_post", "post_message", "remove_reaction", "send_dm",
		"send_group_message", "set_custom_status", "set_status", "unpin_post", "update_bookmark",
		"update_bookmark_sort_order", "upload_file",
	}
	destructiveToolNames = []string{
		"archive_channel", "delete_bookmark", "delete_post", "remove_member",
	}
)

func expectedAllTools() []string {
	all := append(append([]string{}, readToolNames...), writeToolNames...)
	all = append(all, destructiveToolNames...)
	sort.Strings(all)
	return all
}

func sortedCopy(in []string) []string {
	out := append([]string{}, in...)
	sort.Strings(out)
	return out
}

func testConfig(fake *mmtest.Server, downloadsDir string) *config.Config {
	return &config.Config{
		ServerURL:     fake.URL,
		AuthMode:      config.AuthToken,
		Token:         fake.Token,
		WriteEnabled:  false,
		MaxMessageLen: 16383,
		WriteLimit:    20,
		WriteWindow:   10 * time.Minute,
		Timeout:       5 * time.Second,
		MaxRetries:    0,
		VerifySSL:     true,
		CacheTTL:      0,
		MaxDownloadMB: 25,
		DownloadsDir:  downloadsDir,
		LogLevel:      "error",
		Transport:     "stdio",
		HTTPHost:      "127.0.0.1",
		HTTPPort:      8732,
		HTTPPath:      "/mcp",
	}
}

func newTestApp(t *testing.T, fake *mmtest.Server, mutate func(*config.Config)) *App {
	t.Helper()
	cfg := testConfig(fake, t.TempDir())
	if mutate != nil {
		mutate(cfg)
	}
	app, err := NewApp(cfg, nil, "test")
	if err != nil {
		t.Fatalf("NewApp: %v", err)
	}
	return app
}

func connectApp(t *testing.T, app *App) *mcp.ClientSession {
	t.Helper()
	srv := app.NewServer()
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	ctx := context.Background()
	ss, err := srv.Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatalf("server connect: %v", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1.0.0"}, nil)
	cs, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() {
		_ = cs.Close()
		_ = ss.Close()
	})
	return cs
}

func listedTools(t *testing.T, cs *mcp.ClientSession) map[string]*mcp.Tool {
	t.Helper()
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("tools/list: %v", err)
	}
	out := make(map[string]*mcp.Tool, len(res.Tools))
	for _, tool := range res.Tools {
		out[tool.Name] = tool
	}
	return out
}

func resultText(res *mcp.CallToolResult) string {
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			return tc.Text
		}
	}
	return ""
}

func callToolRaw(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	if args == nil {
		args = map[string]any{}
	}
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool %s returned protocol error: %v", name, err)
	}
	return res
}

func callTool(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) map[string]any {
	t.Helper()
	res := callToolRaw(t, cs, name, args)
	if res.IsError {
		t.Fatalf("tool %s returned error: %s", name, resultText(res))
	}
	text := resultText(res)
	var out map[string]any
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("tool %s result is not a JSON object: %v\ntext: %s", name, err, text)
	}
	if res.StructuredContent == nil {
		t.Fatalf("tool %s returned no structuredContent", name)
	}
	return out
}

func callToolError(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res := callToolRaw(t, cs, name, args)
	if !res.IsError {
		t.Fatalf("tool %s unexpectedly succeeded: %s", name, resultText(res))
	}
	return resultText(res)
}

func asMap(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func asSlice(v any) []any {
	s, _ := v.([]any)
	return s
}

func TestToolCatalogVisibilityAndAnnotations(t *testing.T) {
	fake := mmtest.New()
	defer fake.Close()

	readOnly := newTestApp(t, fake, nil)
	readOnlyCS := connectApp(t, readOnly)
	readTools := listedTools(t, readOnlyCS)
	if len(readTools) != 26 {
		t.Fatalf("read-only tools/list = %d tools, want 26", len(readTools))
	}
	got := make([]string, 0, len(readTools))
	for name := range readTools {
		got = append(got, name)
	}
	want := []string{
		"download_file", "get_channel", "get_channel_members", "get_channel_posts", "get_direct_messages",
		"get_file_content", "get_file_info", "get_file_link", "get_me", "get_mentions", "get_pinned_posts",
		"get_post", "get_server_info", "get_team", "get_team_members", "get_thread", "get_unreads",
		"get_user", "get_user_status", "list_bookmarks", "list_channels", "list_public_channels", "list_reactions",
		"list_teams", "search_posts", "search_users",
	}
	sort.Strings(got)
	sort.Strings(want)
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("read-only tools mismatch:\n got: %v\nwant: %v", got, want)
	}
	for _, spec := range []struct {
		names []string
		class toolClass
	}{
		{readToolNames, readTool},
		{writeToolNames, writeTool},
		{destructiveToolNames, destructiveTool},
	} {
		for _, name := range spec.names {
			tool, ok := readTools[name]
			if !ok {
				continue // not registered in this mode
			}
			checkAnnotations(t, tool, spec.class)
		}
	}
	// download_file is a local-only side effect; all other read tools are readOnlyHint=true.
	if readTools["download_file"].Annotations.ReadOnlyHint {
		t.Errorf("download_file should truthfully carry readOnlyHint=false")
	}

	writeOnly := newTestApp(t, fake, func(c *config.Config) { c.WriteEnabled = true })
	writeCS := connectApp(t, writeOnly)
	writeTools := listedTools(t, writeCS)
	if len(writeTools) != 46 {
		t.Fatalf("write-enabled tools/list = %d tools, want 46", len(writeTools))
	}
	for _, name := range destructiveToolNames {
		if _, ok := writeTools[name]; ok {
			t.Errorf("destructive tool %s must not be registered without destructive mode", name)
		}
	}
	for _, name := range writeToolNames {
		tool, ok := writeTools[name]
		if !ok {
			t.Fatalf("write tool %s missing in write mode", name)
		}
		checkAnnotations(t, tool, writeTool)
	}

	full := newTestApp(t, fake, func(c *config.Config) {
		c.WriteEnabled = true
		c.DestructiveEnabled = true
	})
	fullCS := connectApp(t, full)
	fullTools := listedTools(t, fullCS)
	if len(fullTools) != 50 {
		t.Fatalf("full tools/list = %d tools, want 50", len(fullTools))
	}
	gotAll := make([]string, 0, len(fullTools))
	for name := range fullTools {
		gotAll = append(gotAll, name)
	}
	sort.Strings(gotAll)
	if strings.Join(gotAll, ",") != strings.Join(expectedAllTools(), ",") {
		t.Fatalf("full tool list mismatch:\n got: %v\nwant: %v", gotAll, expectedAllTools())
	}
	for _, name := range destructiveToolNames {
		tool, ok := fullTools[name]
		if !ok {
			t.Fatalf("destructive tool %s missing in full mode", name)
		}
		checkAnnotations(t, tool, destructiveTool)
		if tool.InputSchema == nil {
			t.Errorf("%s missing input schema", name)
		}
	}
}

func checkAnnotations(t *testing.T, tool *mcp.Tool, class toolClass) {
	t.Helper()
	a := tool.Annotations
	if a == nil {
		t.Fatalf("%s has no annotations", tool.Name)
	}
	if a.DestructiveHint == nil || a.OpenWorldHint == nil {
		t.Fatalf("%s must explicitly carry destructiveHint and openWorldHint pointers", tool.Name)
	}
	wantRO := class == readTool
	if tool.Name == "download_file" {
		wantRO = false
	}
	if a.ReadOnlyHint != wantRO {
		t.Errorf("%s readOnlyHint=%v, want %v", tool.Name, a.ReadOnlyHint, wantRO)
	}
	wantDestructive := class == destructiveTool
	if *a.DestructiveHint != wantDestructive {
		t.Errorf("%s destructiveHint=%v, want %v", tool.Name, *a.DestructiveHint, wantDestructive)
	}
	if !*a.OpenWorldHint {
		t.Errorf("%s openWorldHint should be true", tool.Name)
	}
}

func TestReadToolsAgainstFakeMattermost(t *testing.T) {
	fake := mmtest.New()
	defer fake.Close()
	downloads := t.TempDir()
	app := newTestApp(t, fake, func(c *config.Config) { c.DownloadsDir = downloads })
	cs := connectApp(t, app)

	me := callTool(t, cs, "get_me", nil)
	if me["server_url"] != fake.URL || me["auth_mode"] != "token" || me["write_enabled"] != false || me["destructive_enabled"] != false {
		t.Fatalf("unexpected get_me output: %v", me)
	}
	user := asMap(me["user"])
	if user["username"] != "me" {
		t.Fatalf("get_me user = %v", user)
	}
	if _, ok := user["email"]; ok {
		t.Fatalf("get_me leaked email without MATTERMOST_SHOW_EMAILS: %v", user)
	}

	info := callTool(t, cs, "get_server_info", nil)
	if info["server_version"] != "12.2.1" {
		t.Fatalf("get_server_info server_version = %v", info["server_version"])
	}
	if asMap(info["ping"])["status"] != "OK" {
		t.Fatalf("get_server_info ping = %v", info["ping"])
	}

	teams := callTool(t, cs, "list_teams", nil)
	if len(asSlice(teams["teams"])) != 2 {
		t.Fatalf("list_teams = %v", teams)
	}
	team := callTool(t, cs, "get_team", map[string]any{"team_name": "eng"})
	if asMap(team["team"])["id"] != "team-eng" {
		t.Fatalf("get_team = %v", team)
	}
	members := callTool(t, cs, "get_team_members", map[string]any{"team_name": "eng", "limit": 2})
	if len(asSlice(members["members"])) != 2 || members["has_more"] != true {
		t.Fatalf("get_team_members = %v", members)
	}

	// list_channels includes team channels and DMs, unread counts, mute state, category.
	chans := callTool(t, cs, "list_channels", nil)
	if chans["total"].(float64) != 7 {
		t.Fatalf("list_channels total = %v, want 7; channels=%v", chans["total"], chans["channels"])
	}
	byID := map[string]map[string]any{}
	for _, c := range asSlice(chans["channels"]) {
		cm := asMap(c)
		byID[cm["id"].(string)] = cm
	}
	if g := byID["ch-general"]; g == nil || g["unread_count"].(float64) != 2 || g["mention_count"].(float64) != 1 || g["muted"] != false || g["category_name"] != "Channels" || g["team_name"] != "eng" {
		t.Fatalf("unexpected general channel entry: %v", g)
	}
	if al := byID["ch-alerts"]; al == nil || al["muted"] != true || al["unread_count"].(float64) != 5 {
		t.Fatalf("unexpected alerts channel entry: %v", al)
	}
	if dm := byID["ch-dm-alex"]; dm == nil || dm["type"] != "D" || dm["category_name"] != "Direct Messages" {
		t.Fatalf("unexpected DM entry: %v", dm)
	}

	noDMs := callTool(t, cs, "list_channels", map[string]any{"include_dms": false})
	if noDMs["total"].(float64) != 4 {
		t.Fatalf("list_channels include_dms=false total = %v, want 4", noDMs["total"])
	}
	onlyUnread := callTool(t, cs, "list_channels", map[string]any{"only_unread": true})
	if onlyUnread["total"].(float64) != 3 { // general, alerts, dm-alex
		t.Fatalf("list_channels only_unread total = %v, want 3: %v", onlyUnread["total"], onlyUnread["channels"])
	}
	unmuted := callTool(t, cs, "list_channels", map[string]any{"muted": false})
	if unmuted["total"].(float64) != 6 {
		t.Fatalf("list_channels muted=false total = %v, want 6", unmuted["total"])
	}
	onlyMuted := callTool(t, cs, "list_channels", map[string]any{"muted": true})
	if onlyMuted["total"].(float64) != 1 {
		t.Fatalf("list_channels muted=true total = %v, want 1", onlyMuted["total"])
	}
	teamFiltered := callTool(t, cs, "list_channels", map[string]any{"team_name": "eng"})
	if teamFiltered["total"].(float64) != 3 {
		t.Fatalf("list_channels team_name=eng total = %v, want 3", teamFiltered["total"])
	}

	ch := callTool(t, cs, "get_channel", map[string]any{"team_name": "eng", "channel_name": "general"})
	if asMap(ch["channel"])["id"] != "ch-general" || asMap(ch["channel"])["header"] != "General header" {
		t.Fatalf("get_channel = %v", ch)
	}
	// ID wins if both channel_id and channel_name are supplied.
	ch = callTool(t, cs, "get_channel", map[string]any{"channel_id": "ch-random", "channel_name": "general", "team_name": "eng"})
	if asMap(ch["channel"])["id"] != "ch-random" {
		t.Fatalf("get_channel ID precedence failed: %v", ch)
	}
	pub := callTool(t, cs, "list_public_channels", map[string]any{"team_name": "eng"})
	if len(asSlice(pub["channels"])) != 2 {
		t.Fatalf("list_public_channels = %v, want 2 public channels", pub)
	}
	for _, c := range asSlice(pub["channels"]) {
		if asMap(c)["id"] == "ch-alerts" {
			t.Fatalf("private channel leaked in list_public_channels")
		}
	}

	unreads := callTool(t, cs, "get_unreads", nil)
	if unreads["total_channels"].(float64) != 2 || unreads["skipped_muted"].(float64) != 1 {
		t.Fatalf("get_unreads default = %v", unreads)
	}
	unreadsAll := callTool(t, cs, "get_unreads", map[string]any{"skip_muted": false})
	if unreadsAll["total_channels"].(float64) != 3 {
		t.Fatalf("get_unreads skip_muted=false = %v", unreadsAll)
	}

	posts := callTool(t, cs, "get_channel_posts", map[string]any{"team_name": "eng", "channel_name": "general", "limit": 2})
	if len(asSlice(posts["posts"])) != 2 || posts["has_more"] != true {
		t.Fatalf("get_channel_posts = %v", posts)
	}
	if asSlice(posts["posts"])[0].(map[string]any)["id"] != "post-3" {
		t.Fatalf("get_channel_posts first = %v", asSlice(posts["posts"])[0])
	}
	sincePosts := callTool(t, cs, "get_channel_posts", map[string]any{"channel_id": "ch-general", "since": "1970-01-01T00:00:02Z"})
	if len(asSlice(sincePosts["posts"])) != 2 {
		t.Fatalf("get_channel_posts since RFC3339 = %v", sincePosts)
	}
	epochPosts := callTool(t, cs, "get_channel_posts", map[string]any{"channel_id": "ch-general", "since": 2000, "before_post_id": "post-2"})
	// before post-2 with since 2000 -> post-1 has create_at 1000 (<since) so no posts.
	if len(asSlice(epochPosts["posts"])) != 0 {
		t.Fatalf("get_channel_posts before+since = %v", epochPosts)
	}
	unreadPosts := callTool(t, cs, "get_channel_posts", map[string]any{"channel_id": "ch-alerts", "unread_only": true})
	if len(asSlice(unreadPosts["posts"])) != 1 || asSlice(unreadPosts["posts"])[0].(map[string]any)["id"] != "post-5" {
		t.Fatalf("get_channel_posts unread_only alerts = %v", unreadPosts)
	}
	emptyUnread := callTool(t, cs, "get_channel_posts", map[string]any{"channel_id": "ch-random", "unread_only": true})
	if len(asSlice(emptyUnread["posts"])) != 0 {
		t.Fatalf("get_channel_posts unread_only random = %v", emptyUnread)
	}

	thread := callTool(t, cs, "get_thread", map[string]any{"post_id": "post-3"})
	if thread["thread_id"] != "post-1" || len(asSlice(thread["posts"])) != 2 {
		t.Fatalf("get_thread = %v", thread)
	}
	post := callTool(t, cs, "get_post", map[string]any{"post_id": "post-1"})
	if asMap(post["post"])["message"] != "hello @me welcome" {
		t.Fatalf("get_post = %v", post)
	}

	search := callTool(t, cs, "search_posts", map[string]any{"terms": "hello", "team_name": "eng"})
	if len(asSlice(search["posts"])) != 1 || asSlice(search["posts"])[0].(map[string]any)["id"] != "post-1" {
		t.Fatalf("search_posts hello = %v", search)
	}
	// "alert" posts are in the muted alerts channel: skipped by default.
	searchMuted := callTool(t, cs, "search_posts", map[string]any{"terms": "alert", "team_name": "eng"})
	if len(asSlice(searchMuted["posts"])) != 0 || searchMuted["skipped_muted"].(float64) != 2 {
		t.Fatalf("search_posts default skip_muted = %v", searchMuted)
	}
	searchAll := callTool(t, cs, "search_posts", map[string]any{"terms": "alert", "team_name": "eng", "skip_muted": false})
	if len(asSlice(searchAll["posts"])) != 2 {
		t.Fatalf("search_posts skip_muted=false = %v", searchAll)
	}
	searchChannel := callTool(t, cs, "search_posts", map[string]any{"terms": "alert", "team_name": "eng", "channel_name": "ops-alerts"})
	if len(asSlice(searchChannel["posts"])) != 2 || searchChannel["skip_muted"] != false {
		t.Fatalf("search_posts explicit muted channel = %v", searchChannel)
	}
	searchGeneral := callTool(t, cs, "search_posts", map[string]any{"terms": "post", "team_name": "eng", "channel_name": "general"})
	if len(asSlice(searchGeneral["posts"])) != 1 || asSlice(searchGeneral["posts"])[0].(map[string]any)["id"] != "post-2" {
		t.Fatalf("search_posts scoped to general = %v", searchGeneral)
	}
	// Search syntax is scoped with in:<channel>.
	foundIn := false
	for _, r := range fake.RequestsCopy() {
		if r.Method == "POST" && r.Path == "/api/v4/teams/team-eng/posts/search" {
			var body map[string]any
			_ = json.Unmarshal(r.Body, &body)
			if strings.Contains(body["terms"].(string), "in:general") {
				foundIn = true
			}
		}
	}
	if !foundIn {
		t.Errorf("search_posts with channel filter did not append in:channel to search terms")
	}

	pinned := callTool(t, cs, "get_pinned_posts", map[string]any{"channel_id": "ch-general"})
	if len(asSlice(pinned["posts"])) != 1 || asSlice(pinned["posts"])[0].(map[string]any)["id"] != "post-2" {
		t.Fatalf("get_pinned_posts = %v", pinned)
	}

	mentions := callTool(t, cs, "get_mentions", nil)
	mentionIDs := map[string]bool{}
	for _, m := range asSlice(mentions["mentions"]) {
		mm := asMap(m)
		mentionIDs[asMap(mm["post"])["id"].(string)] = true
		if asMap(mm["channel"])["id"] == "ch-alerts" && mm["muted"] != true {
			t.Errorf("alerts mention should be marked muted: %v", mm)
		}
	}
	if !mentionIDs["post-1"] {
		t.Errorf("get_mentions missing unread general mention post-1: %v", mentions)
	}
	// post-4 (@channel) is older than alerts' last_viewed_at=4500, so only post-5 is unread there.
	if mentionIDs["post-4"] {
		t.Errorf("get_mentions included a post older than last_viewed_at: %v", mentions)
	}
	mentionsSince := callTool(t, cs, "get_mentions", map[string]any{"since": 3000, "limit": 10})
	sinceIDs := map[string]bool{}
	for _, m := range asSlice(mentionsSince["mentions"]) {
		sinceIDs[asMap(asMap(m)["post"])["id"].(string)] = true
	}
	if !sinceIDs["post-5"] || !sinceIDs["post-4"] || sinceIDs["post-1"] {
		t.Errorf("get_mentions since=3000 unexpected: %v", sinceIDs)
	}

	dm := callTool(t, cs, "get_direct_messages", map[string]any{"username": "@alex"})
	if len(asSlice(dm["posts"])) != 1 || asSlice(dm["posts"])[0].(map[string]any)["id"] != "post-7" {
		t.Fatalf("get_direct_messages = %v", dm)
	}

	reactions := callTool(t, cs, "list_reactions", map[string]any{"post_id": "post-2"})
	if len(asSlice(reactions["reactions"])) != 1 {
		t.Fatalf("list_reactions = %v", reactions)
	}

	alex := callTool(t, cs, "get_user", map[string]any{"username": "@alex"})
	alexUser := asMap(alex["user"])
	if alexUser["id"] != "user-alex" {
		t.Fatalf("get_user = %v", alex)
	}
	if _, ok := alexUser["email"]; ok {
		t.Fatalf("get_user leaked email: %v", alexUser)
	}
	fake.ClearRequests()
	foundUsers := callTool(t, cs, "search_users", map[string]any{"term": "alex", "team_name": "eng", "in_channel_name": "general"})
	usersList := asSlice(foundUsers["users"])
	if len(usersList) != 1 || asMap(usersList[0])["username"] != "alex" {
		t.Fatalf("search_users = %v", foundUsers)
	}
	if _, ok := asMap(usersList[0])["email"]; ok {
		t.Fatalf("search_users leaked email: %v", usersList[0])
	}
	bodyOK := false
	for _, r := range fake.RequestsCopy() {
		if r.Method == "POST" && r.Path == "/api/v4/users/search" {
			var body mm.SearchUsersRequest
			_ = json.Unmarshal(r.Body, &body)
			if body.TeamID == "team-eng" && body.InChannel == "ch-general" && body.Term == "alex" {
				bodyOK = true
			}
		}
	}
	if !bodyOK {
		t.Errorf("search_users did not resolve team_name/in_channel_name into IDs")
	}
	status := callTool(t, cs, "get_user_status", map[string]any{"username": "alex"})
	if asMap(status["status"])["status"] != "away" {
		t.Fatalf("get_user_status = %v", status)
	}

	// Email visibility opt-in.
	showEmailApp := newTestApp(t, fake, func(c *config.Config) { c.ShowEmails = true })
	showEmailCS := connectApp(t, showEmailApp)
	alexWithEmail := callTool(t, showEmailCS, "get_user", map[string]any{"user_id": "user-alex"})
	if asMap(alexWithEmail["user"])["email"] != "alex@example.com" {
		t.Fatalf("MATTERMOST_SHOW_EMAILS=1 did not include email: %v", alexWithEmail)
	}

	// Files.
	fileInfo := callTool(t, cs, "get_file_info", map[string]any{"file_id": "file-1"})
	if asMap(fileInfo["file"])["name"] != "report.txt" {
		t.Fatalf("get_file_info = %v", fileInfo)
	}
	fileLink := callTool(t, cs, "get_file_link", map[string]any{"file_id": "file-1"})
	if !strings.HasPrefix(fileLink["link"].(string), fake.URL) || !strings.Contains(fileLink["download_url"].(string), "/api/v4/files/file-1?download=1") {
		t.Fatalf("get_file_link = %v", fileLink)
	}
	content := callTool(t, cs, "get_file_content", map[string]any{"file_id": "file-1"})
	decoded, _ := base64.StdEncoding.DecodeString(content["content_base64"].(string))
	if string(decoded) != "hello file" || content["bytes"].(float64) != 10 {
		t.Fatalf("get_file_content = %v", content)
	}
	// max_bytes cap respected.
	if msg := callToolError(t, cs, "get_file_content", map[string]any{"file_id": "file-1", "max_bytes": 4}); !strings.Contains(msg, "exceeds max_bytes") {
		t.Fatalf("get_file_content cap error = %q", msg)
	}

	dl := callTool(t, cs, "download_file", map[string]any{"file_id": "file-1", "destination_dir": "nested"})
	dlPath := dl["path"].(string)
	if !strings.HasPrefix(dlPath, downloads) || filepath.Base(dlPath) != "report.txt" {
		t.Fatalf("download_file path = %v (downloads=%s)", dlPath, downloads)
	}
	data, err := os.ReadFile(dlPath)
	if err != nil || string(data) != "hello file" {
		t.Fatalf("download_file content = %q err=%v", data, err)
	}
	dl2 := callTool(t, cs, "download_file", map[string]any{"file_id": "file-1", "destination_dir": "nested"})
	if filepath.Base(dl2["path"].(string)) != "report (1).txt" {
		t.Fatalf("second download should get numeric suffix, got %v", dl2["path"])
	}
	if msg := callToolError(t, cs, "download_file", map[string]any{"file_id": "file-1", "destination_dir": "../escape"}); !strings.Contains(msg, "outside") {
		t.Fatalf("download_file escape error = %q", msg)
	}

	bookmarks := callTool(t, cs, "list_bookmarks", map[string]any{"channel_id": "ch-general"})
	if len(asSlice(bookmarks["bookmarks"])) != 0 {
		t.Fatalf("list_bookmarks = %v", bookmarks)
	}
}

func TestResolutionErrorsListBoundedOptions(t *testing.T) {
	fake := mmtest.New()
	defer fake.Close()
	app := newTestApp(t, fake, nil)
	cs := connectApp(t, app)

	msg := callToolError(t, cs, "get_channel", map[string]any{"team_name": "eng", "channel_name": "does-not-exist"})
	if !strings.Contains(msg, "available channels:") || !strings.Contains(msg, "general") || !strings.Contains(msg, "ops-alerts") {
		t.Fatalf("unknown channel error should list available channels: %s", msg)
	}
	msg = callToolError(t, cs, "get_team", map[string]any{"team_name": "nope"})
	if !strings.Contains(msg, "available teams:") || !strings.Contains(msg, "eng") {
		t.Fatalf("unknown team error should list available teams: %s", msg)
	}
	msg = callToolError(t, cs, "get_post", map[string]any{"post_id": "post-missing"})
	if !strings.Contains(msg, "404") || !strings.Contains(msg, "Post not found") {
		t.Fatalf("API error should be verbatim with status code: %s", msg)
	}
	msg = callToolError(t, cs, "get_user", map[string]any{"username": "nobody"})
	if !strings.Contains(msg, "User not found") {
		t.Fatalf("unknown user error = %s", msg)
	}
	// A bare channel name resolves uniquely when no team is given.
	ch := callTool(t, cs, "get_channel", map[string]any{"channel_name": "ops-alerts"})
	if asMap(ch["channel"])["id"] != "ch-alerts" {
		t.Fatalf("bare channel name resolution failed: %v", ch)
	}
	// Ambiguous across teams -> clear error listing matches.
	msg = callToolError(t, cs, "get_channel", map[string]any{"channel_name": "general"})
	if !strings.Contains(msg, "ambiguous") || !strings.Contains(msg, "eng/general") || !strings.Contains(msg, "other/general") {
		t.Fatalf("ambiguous channel error = %s", msg)
	}
	// Default team resolves the same bare name.
	defApp := newTestApp(t, fake, func(c *config.Config) { c.DefaultTeamID = "team-eng" })
	defCS := connectApp(t, defApp)
	ch = callTool(t, defCS, "get_channel", map[string]any{"channel_name": "general"})
	if asMap(ch["channel"])["id"] != "ch-general" {
		t.Fatalf("default team resolution failed: %v", ch)
	}
	// Invalid identifier combination.
	msg = callToolError(t, cs, "get_channel", map[string]any{"team_name": "eng"})
	if !strings.Contains(msg, "channel_id or channel_name is required") {
		t.Fatalf("missing channel error = %s", msg)
	}
}

func TestPaginationCapsAndMetadata(t *testing.T) {
	fake := mmtest.New()
	defer fake.Close()
	app := newTestApp(t, fake, nil)
	cs := connectApp(t, app)

	lc := callTool(t, cs, "list_channels", map[string]any{"limit": 500})
	if lc["limit"].(float64) != 200 || lc["limit_capped"] != true {
		t.Fatalf("list_channels limit cap not reflected: limit=%v capped=%v", lc["limit"], lc["limit_capped"])
	}
	posts := callTool(t, cs, "get_channel_posts", map[string]any{"channel_id": "ch-general", "limit": 999, "per_page": 999})
	if posts["limit"].(float64) != 200 || posts["per_page"].(float64) != 200 || posts["limit_capped"] != true {
		t.Fatalf("get_channel_posts cap not reflected: %v", posts)
	}
	// The fake must have received per_page=200 (not 999).
	sawPerPage200 := false
	for _, r := range fake.RequestsCopy() {
		if r.Path == "/api/v4/channels/ch-general/posts" && strings.Contains(r.Query, "per_page=200") {
			sawPerPage200 = true
		}
	}
	if !sawPerPage200 {
		t.Errorf("get_channel_posts did not clamp per_page query to 200")
	}
	teams := callTool(t, cs, "list_teams", map[string]any{"limit": 999})
	if teams["limit"].(float64) != 200 || teams["limit_capped"] != true {
		t.Fatalf("list_teams cap not reflected: %v", teams)
	}
	users := callTool(t, cs, "search_users", map[string]any{"term": "a", "limit": 1000})
	if users["limit"].(float64) != 200 || users["limit_capped"] != true {
		t.Fatalf("search_users cap not reflected: %v", users)
	}
	mentions := callTool(t, cs, "get_mentions", map[string]any{"limit": 1000})
	if mentions["limit"].(float64) != 200 || mentions["limit_capped"] != true {
		t.Fatalf("get_mentions cap not reflected: %v", mentions)
	}
	// Negative limits are rejected clearly.
	if msg := callToolError(t, cs, "list_channels", map[string]any{"limit": -1}); !strings.Contains(msg, "limit must be 0 or greater") {
		t.Fatalf("negative limit error = %q", msg)
	}
	// Invalid since values are rejected before any API call.
	if msg := callToolError(t, cs, "get_channel_posts", map[string]any{"channel_id": "ch-general", "since": "yesterday"}); !strings.Contains(msg, "invalid since") {
		t.Fatalf("invalid since error = %q", msg)
	}
}

func TestDownloadCleanupOnPartialFailure(t *testing.T) {
	fake := mmtest.New()
	defer fake.Close()
	downloads := t.TempDir()
	app := newTestApp(t, fake, func(c *config.Config) { c.DownloadsDir = downloads })
	cs := connectApp(t, app)

	fake.FileStreamTruncateAfter = 4 // server sends 4 of 11 advertised bytes, then closes
	msg := callToolError(t, cs, "download_file", map[string]any{"file_id": "file-2"})
	if !strings.Contains(msg, "download file") {
		t.Fatalf("partial download error = %q", msg)
	}
	entries, err := os.ReadDir(downloads)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("partial download left files behind: %v", names)
	}

	// Once the server behaves, the same download succeeds.
	fake.FileStreamTruncateAfter = 0
	dl := callTool(t, cs, "download_file", map[string]any{"file_id": "file-2"})
	data, err := os.ReadFile(dl["path"].(string))
	if err != nil || string(data) != "hello world" || dl["bytes"].(float64) != 11 {
		t.Fatalf("download after recovery = %v data=%q err=%v", dl, data, err)
	}
}
