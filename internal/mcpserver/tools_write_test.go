package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nizarcan/mattermost-mcp/internal/config"
	"github.com/nizarcan/mattermost-mcp/internal/mmtest"
)

func countRequests(fake *mmtest.Server, method, path string) int {
	n := 0
	for _, r := range fake.RequestsCopy() {
		if r.Method == method && r.Path == path {
			n++
		}
	}
	return n
}

func TestWriteToolsAgainstFakeMattermost(t *testing.T) {
	fake := mmtest.New()
	defer fake.Close()
	uploadDir := t.TempDir()
	downloads := t.TempDir()
	app := newTestApp(t, fake, func(c *config.Config) {
		c.WriteEnabled = true
		c.WriteLimit = 0 // rate limiting is covered separately
		c.UploadDirs = []string{uploadDir}
		c.DownloadsDir = downloads
	})
	cs := connectApp(t, app)

	// get_me reflects write mode.
	me := callTool(t, cs, "get_me", nil)
	if me["write_enabled"] != true || me["destructive_enabled"] != false || me["read_only"] != false {
		t.Fatalf("get_me in write mode = %v", me)
	}

	// post_message with root_id, file_ids, props, attachments.
	posted := callTool(t, cs, "post_message", map[string]any{
		"team_name": "eng", "channel_name": "general", "message": "hello from test",
		"root_id": "post-1", "file_ids": []string{"file-1"},
		"props": map[string]any{"custom": "x"}, "attachments": []any{map[string]any{"text": "attached"}},
	})
	p := asMap(posted["post"])
	if p["message"] != "hello from test" || p["root_id"] != "post-1" || posted["channel_id"] != "ch-general" {
		t.Fatalf("post_message = %v", posted)
	}
	props := asMap(p["props"])
	if props["custom"] != "x" || props["attachments"] == nil {
		t.Fatalf("post_message props = %v", props)
	}
	newPostID := p["id"].(string)

	// Mention refusal (case-insensitive) and attachments refusal make no POST /posts call.
	postsBefore := countRequests(fake, "POST", "/api/v4/posts")
	for _, msg := range []string{"hey @channel", "ping @ALL now", "@here", "mixed @ChAnNeL"} {
		if errText := callToolError(t, cs, "post_message", map[string]any{"channel_id": "ch-general", "message": msg}); !strings.Contains(errText, "not allowed") {
			t.Fatalf("mention %q error = %q", msg, errText)
		}
	}
	if errText := callToolError(t, cs, "post_message", map[string]any{
		"channel_id": "ch-general", "message": "clean", "attachments": []any{map[string]any{"text": "pings @here"}},
	}); !strings.Contains(errText, "attachments refused") {
		t.Fatalf("attachment mention error = %q", errText)
	}
	if errText := callToolError(t, cs, "post_message", map[string]any{"channel_id": "ch-general", "message": "   "}); !strings.Contains(errText, "must not be empty") {
		t.Fatalf("empty message error = %q", errText)
	}
	if errText := callToolError(t, cs, "post_message", map[string]any{"channel_id": "ch-general", "message": "hi", "file_ids": []string{"1", "2", "3", "4", "5", "6"}}); !strings.Contains(errText, "at most 5") {
		t.Fatalf("too many files error = %q", errText)
	}
	if errText := callToolError(t, cs, "post_message", map[string]any{"channel_id": "ch-general", "message": "hi", "root_id": "post-6"}); !strings.Contains(errText, "different channel") {
		t.Fatalf("wrong-channel root error = %q", errText)
	}
	if got := countRequests(fake, "POST", "/api/v4/posts"); got != postsBefore {
		t.Fatalf("refused post_message calls still sent POST /posts: before=%d after=%d", postsBefore, got)
	}

	// edit_post: own post allowed; another user's post refused; mentions refused.
	edited := callTool(t, cs, "edit_post", map[string]any{"post_id": "post-2", "message": "edited by owner"})
	if asMap(edited["post"])["message"] != "edited by owner" || asMap(edited["post"])["edit_at"].(float64) == 0 {
		t.Fatalf("edit_post = %v", edited)
	}
	putsBefore := countRequests(fake, "PUT", "/api/v4/posts/post-1")
	if errText := callToolError(t, cs, "edit_post", map[string]any{"post_id": "post-1", "message": "hijack"}); !strings.Contains(errText, "only edit your own posts") {
		t.Fatalf("edit_post other user's post error = %q", errText)
	}
	if got := countRequests(fake, "PUT", "/api/v4/posts/post-1"); got != putsBefore {
		t.Fatalf("refused edit_post still called API")
	}
	if errText := callToolError(t, cs, "edit_post", map[string]any{"post_id": "post-2", "message": "now @channel"}); !strings.Contains(errText, "not allowed") {
		t.Fatalf("edit_post mention error = %q", errText)
	}

	// Pins.
	if out := callTool(t, cs, "pin_post", map[string]any{"post_id": "post-1"}); out["pinned"] != true {
		t.Fatalf("pin_post = %v", out)
	}
	if out := callTool(t, cs, "unpin_post", map[string]any{"post_id": "post-1"}); out["unpinned"] != true {
		t.Fatalf("unpin_post = %v", out)
	}
	pinned := callTool(t, cs, "get_pinned_posts", map[string]any{"channel_id": "ch-general"})
	if len(asSlice(pinned["posts"])) != 1 || asSlice(pinned["posts"])[0].(map[string]any)["id"] != "post-2" {
		t.Fatalf("pins after pin/unpin = %v", pinned)
	}

	// Reactions: add normalizes colons; remove is idempotent on absent reaction.
	added := callTool(t, cs, "add_reaction", map[string]any{"post_id": "post-1", "emoji_name": ":rocket:"})
	if asMap(added["reaction"])["emoji_name"] != "rocket" {
		t.Fatalf("add_reaction = %v", added)
	}
	reactions := callTool(t, cs, "list_reactions", map[string]any{"post_id": "post-1"})
	if len(asSlice(reactions["reactions"])) != 1 {
		t.Fatalf("list_reactions after add = %v", reactions)
	}
	removed := callTool(t, cs, "remove_reaction", map[string]any{"post_id": "post-1", "emoji_name": "rocket"})
	if removed["removed"] != true || removed["already_absent"] != false {
		t.Fatalf("remove_reaction = %v", removed)
	}
	absent := callTool(t, cs, "remove_reaction", map[string]any{"post_id": "post-1", "emoji_name": "rocket"})
	if absent["removed"] != false || absent["already_absent"] != true {
		t.Fatalf("idempotent remove_reaction = %v", absent)
	}
	if errText := callToolError(t, cs, "add_reaction", map[string]any{"post_id": "post-1", "emoji_name": "bad emoji"}); !strings.Contains(errText, "invalid emoji_name") {
		t.Fatalf("invalid emoji error = %q", errText)
	}

	// Direct message.
	dm := callTool(t, cs, "send_dm", map[string]any{"username": "@alex", "message": "dm hello"})
	if asMap(dm["to"])["username"] != "alex" || asMap(dm["channel"])["id"] != "ch-dm-alex" || asMap(dm["post"])["message"] != "dm hello" {
		t.Fatalf("send_dm = %v", dm)
	}
	if errText := callToolError(t, cs, "send_dm", map[string]any{"username": "me", "message": "self"}); !strings.Contains(errText, "yourself") {
		t.Fatalf("send_dm to self error = %q", errText)
	}

	// Group message: dedupes, adds self, validates 2-7.
	group := callTool(t, cs, "send_group_message", map[string]any{"usernames": []string{"@alex", "bob", "alex"}, "message": "group hello"})
	groupCh := asMap(group["channel"])
	if groupCh["type"] != "G" || len(asSlice(group["participants"])) != 2 {
		t.Fatalf("send_group_message = %v", group)
	}
	groupBodyOK := false
	for _, r := range fake.RequestsCopy() {
		if r.Method == "POST" && r.Path == "/api/v4/channels/group" {
			var ids []string
			_ = json.Unmarshal(r.Body, &ids)
			if len(ids) == 3 && ids[0] == "user-me" && strings.Contains(strings.Join(ids, ","), "user-alex") && strings.Contains(strings.Join(ids, ","), "user-bob") {
				groupBodyOK = true
			}
		}
	}
	if !groupBodyOK {
		t.Errorf("group channel request did not contain self + 2 distinct participants")
	}
	if errText := callToolError(t, cs, "send_group_message", map[string]any{"usernames": []string{"alex"}, "message": "too few"}); !strings.Contains(errText, "2 to 7 distinct") {
		t.Fatalf("group too few users error = %q", errText)
	}
	if errText := callToolError(t, cs, "send_group_message", map[string]any{"user_ids": []string{"user-me", "user-alex"}, "message": "self"}); !strings.Contains(errText, "do not include your own account") {
		t.Fatalf("group self error = %q", errText)
	}
	if errText := callToolError(t, cs, "send_group_message", map[string]any{"usernames": []string{"alex", "bob", "carol", "dave"}, "message": "hi"}); !strings.Contains(errText, "User not found") && !strings.Contains(errText, "carol") {
		// carol exists; dave does not
		t.Fatalf("group unknown user error = %q", errText)
	}

	// Status tools.
	st := callTool(t, cs, "set_status", map[string]any{"status": "dnd", "dnd_end_time": 1900000000})
	if asMap(st["status"])["status"] != "dnd" {
		t.Fatalf("set_status = %v", st)
	}
	gotStatus := callTool(t, cs, "get_user_status", map[string]any{"username": "me"})
	if asMap(gotStatus["status"])["status"] != "dnd" {
		t.Fatalf("get_user_status after set = %v", gotStatus)
	}
	if errText := callToolError(t, cs, "set_status", map[string]any{"status": "invisible"}); !strings.Contains(errText, "invalid status") {
		t.Fatalf("invalid status error = %q", errText)
	}
	custom := callTool(t, cs, "set_custom_status", map[string]any{"emoji": "house", "text": "Working", "duration": "one_hour"})
	if custom["updated"] != true || custom["emoji"] != "house" {
		t.Fatalf("set_custom_status = %v", custom)
	}
	if errText := callToolError(t, cs, "set_custom_status", map[string]any{"emoji": "house", "text": "Working", "duration": "forever"}); !strings.Contains(errText, "invalid duration") {
		t.Fatalf("invalid custom status duration error = %q", errText)
	}

	// Channel operations.
	created := callTool(t, cs, "create_channel", map[string]any{"team_name": "eng", "name": "new-channel", "display_name": "New Channel", "type": "P", "purpose": "Testing"})
	createdCh := asMap(created["channel"])
	if createdCh["name"] != "new-channel" || createdCh["type"] != "P" || createdCh["team_id"] != "team-eng" {
		t.Fatalf("create_channel = %v", created)
	}
	if errText := callToolError(t, cs, "create_channel", map[string]any{"team_name": "eng", "name": "bad-name", "display_name": "Bad", "type": "D"}); !strings.Contains(errText, "expected O (public) or P (private)") {
		t.Fatalf("invalid channel type error = %q", errText)
	}
	if out := callTool(t, cs, "join_channel", map[string]any{"team_name": "eng", "channel_name": "random"}); out["joined"] != true {
		t.Fatalf("join_channel = %v", out)
	}
	addedMember := callTool(t, cs, "add_member", map[string]any{"team_name": "eng", "channel_name": "general", "username": "carol"})
	if asMap(addedMember["user"])["username"] != "carol" || addedMember["channel_id"] != "ch-general" {
		t.Fatalf("add_member = %v", addedMember)
	}
	members := callTool(t, cs, "get_channel_members", map[string]any{"channel_id": "ch-general"})
	if len(asSlice(members["members"])) != 4 {
		t.Fatalf("get_channel_members after add = %v", members)
	}
	if out := callTool(t, cs, "mark_channel_read", map[string]any{"team_name": "eng", "channel_name": "general"}); out["marked_read"] != true {
		t.Fatalf("mark_channel_read = %v", out)
	}
	unreadPosts := callTool(t, cs, "get_channel_posts", map[string]any{"channel_id": "ch-general", "unread_only": true})
	if len(asSlice(unreadPosts["posts"])) != 0 {
		t.Fatalf("mark_channel_read did not clear unread posts: %v", unreadPosts)
	}
	if out := callTool(t, cs, "create_dm", map[string]any{"username": "bob"}); asMap(out["channel"])["id"] != "ch-dm-bob" {
		t.Fatalf("create_dm = %v", out)
	}
	if out := callTool(t, cs, "leave_channel", map[string]any{"team_name": "eng", "channel_name": "random"}); out["left"] != true {
		t.Fatalf("leave_channel = %v", out)
	}

	// Uploads: allowlisted dir succeeds, outside dir is refused before any request.
	allowedFile := filepath.Join(uploadDir, "allowed.txt")
	if err := os.WriteFile(allowedFile, []byte("upload content"), 0o600); err != nil {
		t.Fatal(err)
	}
	uploaded := callTool(t, cs, "upload_file", map[string]any{"channel_id": "ch-general", "file_path": allowedFile, "filename": "renamed.txt"})
	uploadedFiles := asSlice(uploaded["files"])
	if len(uploadedFiles) != 1 || asMap(uploadedFiles[0])["name"] != "renamed.txt" {
		t.Fatalf("upload_file = %v", uploaded)
	}
	outsideFile := filepath.Join(t.TempDir(), "outside.txt")
	_ = os.WriteFile(outsideFile, []byte("nope"), 0o600)
	uploadsBefore := countRequests(fake, "POST", "/api/v4/files")
	if errText := callToolError(t, cs, "upload_file", map[string]any{"channel_id": "ch-general", "file_path": outsideFile}); !strings.Contains(errText, "outside MATTERMOST_UPLOAD_DIRS") {
		t.Fatalf("upload outside allowed dirs error = %q", errText)
	}
	if got := countRequests(fake, "POST", "/api/v4/files"); got != uploadsBefore {
		t.Fatalf("refused upload still called POST /files")
	}

	// Bookmarks CRUD (non-destructive parts).
	createdBM := callTool(t, cs, "create_bookmark", map[string]any{"channel_id": "ch-general", "type": "link", "display_name": "Docs", "link_url": "https://example.com/docs", "emoji": ":book:"})
	bmID := asMap(createdBM["bookmark"])["id"].(string)
	listed := callTool(t, cs, "list_bookmarks", map[string]any{"channel_id": "ch-general"})
	if len(asSlice(listed["bookmarks"])) != 1 {
		t.Fatalf("list_bookmarks after create = %v", listed)
	}
	updatedBM := callTool(t, cs, "update_bookmark", map[string]any{"channel_id": "ch-general", "bookmark_id": bmID, "display_name": "New Docs", "emoji": "star"})
	if asMap(asMap(updatedBM["result"])["updated"])["display_name"] != "New Docs" {
		t.Fatalf("update_bookmark = %v", updatedBM)
	}
	if errText := callToolError(t, cs, "update_bookmark", map[string]any{"channel_id": "ch-general", "bookmark_id": bmID}); !strings.Contains(errText, "at least one") {
		t.Fatalf("empty update_bookmark error = %q", errText)
	}
	sorted := callTool(t, cs, "update_bookmark_sort_order", map[string]any{"channel_id": "ch-general", "bookmark_id": bmID, "sort_order": 500})
	if asMap(asSlice(sorted["bookmarks"])[0])["sort_order"].(float64) != 500 {
		t.Fatalf("update_bookmark_sort_order = %v", sorted)
	}
	if errText := callToolError(t, cs, "create_bookmark", map[string]any{"channel_id": "ch-general", "type": "link", "display_name": "No URL"}); !strings.Contains(errText, "link_url is required") {
		t.Fatalf("create_bookmark missing URL error = %q", errText)
	}

	// Graceful bookmark passthrough error (license/unsupported) preserves API error.
	fake.BookmarkErrorStatus = 403
	fake.BookmarkErrorMsg = "Channel bookmarks are not available in this edition."
	errText := callToolError(t, cs, "list_bookmarks", map[string]any{"channel_id": "ch-general"})
	if !strings.Contains(errText, "HTTP 403") || !strings.Contains(errText, "Channel bookmarks are not available in this edition.") || !strings.Contains(errText, "Mattermost Entry or higher") {
		t.Fatalf("bookmark passthrough error = %q", errText)
	}
	fake.BookmarkErrorStatus = 0

	// Verify the uploaded + edited state directly through tools.
	gotNew := callTool(t, cs, "get_post", map[string]any{"post_id": newPostID})
	if asMap(gotNew["post"])["message"] != "hello from test" {
		t.Fatalf("get_post new post = %v", gotNew)
	}
}

func TestDestructiveToolsAndConfirmGate(t *testing.T) {
	fake := mmtest.New()
	defer fake.Close()
	app := newTestApp(t, fake, func(c *config.Config) {
		c.WriteEnabled = true
		c.DestructiveEnabled = true
		c.WriteLimit = 0
	})
	cs := connectApp(t, app)

	// Destructive tools refuse without confirm=true and make no API calls.
	delsBefore := countRequests(fake, "DELETE", "/api/v4/posts/post-2")
	if errText := callToolError(t, cs, "delete_post", map[string]any{"post_id": "post-2", "confirm": false}); !strings.Contains(errText, "confirm: true") {
		t.Fatalf("delete_post confirm=false error = %q", errText)
	}
	if got := countRequests(fake, "DELETE", "/api/v4/posts/post-2"); got != delsBefore {
		t.Fatalf("unconfirmed delete_post still called API")
	}
	// Missing confirm is rejected by schema validation.
	if res := callToolRaw(t, cs, "delete_post", map[string]any{"post_id": "post-2"}); !res.IsError {
		t.Fatalf("delete_post without confirm should fail validation")
	}
	out := callTool(t, cs, "delete_post", map[string]any{"post_id": "post-2", "confirm": true})
	if out["deleted"] != true {
		t.Fatalf("delete_post = %v", out)
	}
	if errText := callToolError(t, cs, "get_post", map[string]any{"post_id": "post-2"}); !strings.Contains(errText, "404") {
		t.Fatalf("deleted post still accessible: %q", errText)
	}

	// archive_channel
	if errText := callToolError(t, cs, "archive_channel", map[string]any{"channel_id": "ch-random", "confirm": false}); !strings.Contains(errText, "confirm: true") {
		t.Fatalf("archive_channel confirm=false error = %q", errText)
	}
	if out := callTool(t, cs, "archive_channel", map[string]any{"channel_id": "ch-random", "confirm": true}); out["archived"] != true {
		t.Fatalf("archive_channel = %v", out)
	}
	if errText := callToolError(t, cs, "get_channel", map[string]any{"channel_id": "ch-random"}); !strings.Contains(errText, "404") {
		t.Fatalf("archived channel still available: %q", errText)
	}

	// remove_member
	if out := callTool(t, cs, "remove_member", map[string]any{"channel_id": "ch-general", "username": "bob", "confirm": true}); out["removed"] != true {
		t.Fatalf("remove_member = %v", out)
	}
	members := callTool(t, cs, "get_channel_members", map[string]any{"channel_id": "ch-general"})
	for _, m := range asSlice(members["members"]) {
		if asMap(m)["user_id"] == "user-bob" {
			t.Fatalf("bob still a channel member after remove_member")
		}
	}

	// delete_bookmark
	bm := callTool(t, cs, "create_bookmark", map[string]any{"channel_id": "ch-general", "type": "link", "display_name": "Temp", "link_url": "https://example.com"})
	bmID := asMap(bm["bookmark"])["id"].(string)
	if errText := callToolError(t, cs, "delete_bookmark", map[string]any{"channel_id": "ch-general", "bookmark_id": bmID, "confirm": false}); !strings.Contains(errText, "confirm: true") {
		t.Fatalf("delete_bookmark confirm=false error = %q", errText)
	}
	if out := callTool(t, cs, "delete_bookmark", map[string]any{"channel_id": "ch-general", "bookmark_id": bmID, "confirm": true}); out["deleted"] != true {
		t.Fatalf("delete_bookmark = %v", out)
	}
}

func TestHandlerLevelDefenseInDepth(t *testing.T) {
	fake := mmtest.New()
	defer fake.Close()
	ctx := context.Background()

	readOnly := newTestApp(t, fake, nil)
	if _, err := readOnly.toolPostMessage(ctx, postMessageArgs{TeamChannelArgs: TeamChannelArgs{ChannelRef: ChannelRef{ChannelID: "ch-general"}}, Message: "nope"}); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("read-only handler defense failed: %v", err)
	}
	if _, err := readOnly.toolSendDM(ctx, sendDMArgs{Username: "alex", Message: "nope"}); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("read-only send_dm defense failed: %v", err)
	}
	if countRequests(fake, "POST", "/api/v4/posts") != 0 || countRequests(fake, "POST", "/api/v4/channels/direct") != 0 {
		t.Fatalf("read-only handlers made mutating API calls")
	}

	writeOnly := newTestApp(t, fake, func(c *config.Config) { c.WriteEnabled = true })
	if _, err := writeOnly.toolDeletePost(ctx, deletePostArgs{PostID: "post-1", Confirm: true}); err == nil || !strings.Contains(err.Error(), "destructive tools are disabled") {
		t.Fatalf("destructive handler defense failed: %v", err)
	}
	if _, err := writeOnly.toolArchiveChannel(ctx, archiveChannelArgs{TeamChannelArgs: TeamChannelArgs{ChannelRef: ChannelRef{ChannelID: "ch-general"}}, Confirm: true}); err == nil || !strings.Contains(err.Error(), "destructive tools are disabled") {
		t.Fatalf("archive handler defense failed: %v", err)
	}
	if countRequests(fake, "DELETE", "/api/v4/posts/post-1") != 0 || countRequests(fake, "DELETE", "/api/v4/channels/ch-general") != 0 {
		t.Fatalf("non-destructive-mode handlers made destructive API calls")
	}
}

func TestWriteRateLimit(t *testing.T) {
	fake := mmtest.New()
	defer fake.Close()
	app := newTestApp(t, fake, func(c *config.Config) {
		c.WriteEnabled = true
		c.WriteLimit = 2
	})
	cs := connectApp(t, app)
	for i := 0; i < 2; i++ {
		callTool(t, cs, "post_message", map[string]any{"channel_id": "ch-general", "message": "rate limited hello"})
	}
	errText := callToolError(t, cs, "post_message", map[string]any{"channel_id": "ch-general", "message": "third"})
	if !strings.Contains(errText, "rate limit exceeded") || !strings.Contains(errText, "maximum 2 writes per 10m") {
		t.Fatalf("third write error = %q", errText)
	}
	// Rate limit applies to all mutating tools, not only posting.
	errText = callToolError(t, cs, "set_status", map[string]any{"status": "away"})
	if !strings.Contains(errText, "rate limit exceeded") {
		t.Fatalf("set_status rate limit error = %q", errText)
	}
	if got := countRequests(fake, "POST", "/api/v4/posts"); got != 2 {
		t.Fatalf("POST /posts count = %d, want 2", got)
	}
	// Denied validation errors do not consume write budget.
	fake2 := mmtest.New()
	defer fake2.Close()
	app2 := newTestApp(t, fake2, func(c *config.Config) { c.WriteEnabled = true; c.WriteLimit = 2 })
	cs2 := connectApp(t, app2)
	_ = callToolError(t, cs2, "post_message", map[string]any{"channel_id": "ch-general", "message": "bad @channel"})
	callTool(t, cs2, "post_message", map[string]any{"channel_id": "ch-general", "message": "one"})
	callTool(t, cs2, "post_message", map[string]any{"channel_id": "ch-general", "message": "two"})
}

func TestMessageLengthLimit(t *testing.T) {
	fake := mmtest.New()
	defer fake.Close()
	app := newTestApp(t, fake, func(c *config.Config) {
		c.WriteEnabled = true
		c.MaxMessageLen = 5
		c.WriteLimit = 0
	})
	cs := connectApp(t, app)
	// Five Unicode code points (multi-byte emoji) fit exactly.
	callTool(t, cs, "post_message", map[string]any{"channel_id": "ch-general", "message": "😀😀😀😀😀"})
	errText := callToolError(t, cs, "post_message", map[string]any{"channel_id": "ch-general", "message": "😀😀😀😀😀😀"})
	if !strings.Contains(errText, "6 Unicode code points (limit 5)") {
		t.Fatalf("max length error = %q", errText)
	}
	if errText := callToolError(t, cs, "send_dm", map[string]any{"username": "alex", "message": "123456"}); !strings.Contains(errText, "limit 5") {
		t.Fatalf("send_dm max length error = %q", errText)
	}
}

func TestAllowlistEnforcement(t *testing.T) {
	fake := mmtest.New()
	defer fake.Close()

	// team/channel grammar.
	app := newTestApp(t, fake, func(c *config.Config) {
		c.WriteEnabled = true
		c.DestructiveEnabled = true
		c.WriteLimit = 0
		c.AllowlistRaw = "eng/general"
	})
	cs := connectApp(t, app)

	teams := callTool(t, cs, "list_teams", nil)
	teamList := asSlice(teams["teams"])
	if len(teamList) != 1 || asMap(teamList[0])["name"] != "eng" {
		t.Fatalf("allowlist eng/general list_teams = %v", teams)
	}
	if errText := callToolError(t, cs, "get_team", map[string]any{"team_name": "other"}); !strings.Contains(errText, "access denied by allowlist") {
		t.Fatalf("get_team other error = %q", errText)
	}
	gotCh := callTool(t, cs, "get_channel", map[string]any{"team_name": "eng", "channel_name": "general"})
	if asMap(gotCh["channel"])["id"] != "ch-general" {
		t.Fatalf("allowed channel get = %v", gotCh)
	}
	if errText := callToolError(t, cs, "get_channel", map[string]any{"channel_id": "ch-alerts"}); !strings.Contains(errText, "access denied by allowlist") {
		t.Fatalf("get_channel alerts error = %q", errText)
	}
	if errText := callToolError(t, cs, "get_channel", map[string]any{"team_name": "other", "channel_name": "general"}); !strings.Contains(errText, "access denied by allowlist") {
		t.Fatalf("get_channel other/general error = %q", errText)
	}
	lc := callTool(t, cs, "list_channels", nil)
	chList := asSlice(lc["channels"])
	if len(chList) != 1 || asMap(chList[0])["id"] != "ch-general" {
		t.Fatalf("allowlist eng/general list_channels = %v", chList)
	}
	pub := callTool(t, cs, "list_public_channels", map[string]any{"team_name": "eng"})
	if len(asSlice(pub["channels"])) != 1 || asMap(asSlice(pub["channels"])[0])["id"] != "ch-general" {
		t.Fatalf("allowlist list_public_channels = %v", pub)
	}
	// Message-scoped read resolves post -> channel and enforces the allowlist.
	if errText := callToolError(t, cs, "get_post", map[string]any{"post_id": "post-6"}); !strings.Contains(errText, "access denied by allowlist") {
		t.Fatalf("get_post post-6 error = %q", errText)
	}
	if errText := callToolError(t, cs, "get_thread", map[string]any{"post_id": "post-4"}); !strings.Contains(errText, "access denied by allowlist") {
		t.Fatalf("get_thread post-4 error = %q", errText)
	}
	// Writes outside scope are refused before any API call.
	writesBefore := countRequests(fake, "POST", "/api/v4/posts")
	if errText := callToolError(t, cs, "post_message", map[string]any{"channel_id": "ch-alerts", "message": "should fail"}); !strings.Contains(errText, "access denied by allowlist") {
		t.Fatalf("post_message alerts error = %q", errText)
	}
	if got := countRequests(fake, "POST", "/api/v4/posts"); got != writesBefore {
		t.Fatalf("denied post_message still called POST /posts")
	}
	// Creating channels requires team-level access; only eng/general is granted.
	if errText := callToolError(t, cs, "create_channel", map[string]any{"team_name": "eng", "name": "new-one", "display_name": "New"}); !strings.Contains(errText, "team-level allowlist access") {
		t.Fatalf("create_channel under channel allowlist error = %q", errText)
	}
	// Group messages require * or all participants allowlisted; DMs are denied here.
	if errText := callToolError(t, cs, "send_dm", map[string]any{"username": "alex", "message": "no dm"}); !strings.Contains(errText, "access denied by allowlist") {
		t.Fatalf("send_dm under channel allowlist error = %q", errText)
	}
	// Search filters out denied channels/posts.
	search := callTool(t, cs, "search_posts", map[string]any{"terms": "hello"})
	if len(asSlice(search["posts"])) != 1 {
		t.Fatalf("search_posts allowlisted = %v", search)
	}
	searchSecret := callTool(t, cs, "search_posts", map[string]any{"terms": "secret"})
	if len(asSlice(searchSecret["posts"])) != 0 {
		t.Fatalf("search_posts leaked denied channel post: %v", searchSecret)
	}
	// Mentions only from allowed channels.
	mentions := callTool(t, cs, "get_mentions", nil)
	if len(asSlice(mentions["mentions"])) != 1 {
		t.Fatalf("get_mentions allowlisted = %v", mentions)
	}
	// Unknown channel error only lists accessible channels.
	errText := callToolError(t, cs, "get_channel", map[string]any{"team_name": "eng", "channel_name": "nope"})
	if !strings.Contains(errText, "available channels:") || !strings.Contains(errText, "general") || strings.Contains(errText, "ops-alerts") {
		t.Fatalf("allowlisted unknown-channel options leaked: %q", errText)
	}

	// Team-level grammar: "eng".
	teamApp := newTestApp(t, fake, func(c *config.Config) { c.AllowlistRaw = "eng"; c.WriteEnabled = true; c.WriteLimit = 0 })
	teamCS := connectApp(t, teamApp)
	lc = callTool(t, teamCS, "list_channels", nil)
	for _, c := range asSlice(lc["channels"]) {
		if asMap(c)["team_name"] != "eng" {
			t.Fatalf("allowlist eng returned non-eng channel: %v", c)
		}
	}
	if lc["total"].(float64) != 3 {
		t.Fatalf("allowlist eng total = %v, want 3 team channels", lc["total"])
	}
	if errText := callToolError(t, teamCS, "get_channel", map[string]any{"channel_id": "ch-other"}); !strings.Contains(errText, "access denied") {
		t.Fatalf("allowlist eng ch-other error = %q", errText)
	}
	if errText := callToolError(t, teamCS, "get_direct_messages", map[string]any{"username": "alex"}); !strings.Contains(errText, "access denied") {
		t.Fatalf("allowlist eng should block DMs: %q", errText)
	}

	// DM grammar: @alex.
	dmApp := newTestApp(t, fake, func(c *config.Config) { c.AllowlistRaw = "@alex"; c.WriteEnabled = true; c.WriteLimit = 0 })
	dmCS := connectApp(t, dmApp)
	dm := callTool(t, dmCS, "get_direct_messages", map[string]any{"username": "alex"})
	if asMap(dm["channel"])["id"] != "ch-dm-alex" {
		t.Fatalf("@alex get_direct_messages = %v", dm)
	}
	if errText := callToolError(t, dmCS, "send_dm", map[string]any{"username": "bob", "message": "nope"}); !strings.Contains(errText, "access denied by allowlist") {
		t.Fatalf("@alex send_dm bob error = %q", errText)
	}
	if errText := callToolError(t, dmCS, "get_direct_messages", map[string]any{"username": "bob"}); !strings.Contains(errText, "access denied by allowlist") {
		t.Fatalf("@alex get_direct_messages bob error = %q", errText)
	}
	dmList := callTool(t, dmCS, "list_channels", nil)
	dmChannels := asSlice(dmList["channels"])
	if len(dmChannels) != 1 || asMap(dmChannels[0])["id"] != "ch-dm-alex" {
		t.Fatalf("@alex list_channels = %v", dmChannels)
	}
	if errText := callToolError(t, dmCS, "get_channel", map[string]any{"channel_id": "ch-group-ab"}); !strings.Contains(errText, "access denied") {
		t.Fatalf("@alex group channel error = %q", errText)
	}
	// Group message with all participants allowlisted fails for bob (not allowlisted).
	if errText := callToolError(t, dmCS, "send_group_message", map[string]any{"usernames": []string{"alex", "bob"}, "message": "hi"}); !strings.Contains(errText, "access denied by allowlist") {
		t.Fatalf("@alex group with bob error = %q", errText)
	}
	// @alex allows DMs with alex only; a group with only alex impossible (needs 2).
	if out := callTool(t, dmCS, "send_dm", map[string]any{"username": "alex", "message": "allowed dm"}); asMap(out["channel"])["id"] != "ch-dm-alex" {
		t.Fatalf("@alex send_dm alex = %v", out)
	}
	// Teams should not be visible under DM-only allowlist.
	teamsDM := callTool(t, dmCS, "list_teams", nil)
	if len(asSlice(teamsDM["teams"])) != 0 {
		t.Fatalf("@alex list_teams should be empty: %v", teamsDM)
	}

	// Wildcard "*" allows everything, including other team and group channels.
	allApp := newTestApp(t, fake, func(c *config.Config) { c.AllowlistRaw = "*" })
	allCS := connectApp(t, allApp)
	if out := callTool(t, allCS, "get_channel", map[string]any{"channel_id": "ch-other"}); asMap(out["channel"])["id"] != "ch-other" {
		t.Fatalf("* get_channel other = %v", out)
	}
	if out := callTool(t, allCS, "get_channel", map[string]any{"channel_id": "ch-group-ab"}); asMap(out["channel"])["type"] != "G" {
		t.Fatalf("* get_channel group = %v", out)
	}
	dmAll := callTool(t, allCS, "list_channels", nil)
	if dmAll["total"].(float64) != 7 {
		t.Fatalf("* list_channels total = %v, want 7", dmAll["total"])
	}

	// ID allowlists.
	idApp := newTestApp(t, fake, func(c *config.Config) {
		c.TeamAllowlist = []string{"team-other"}
		c.ChannelAllowlist = []string{"ch-alerts"}
	})
	idCS := connectApp(t, idApp)
	if out := callTool(t, idCS, "get_channel", map[string]any{"channel_id": "ch-other"}); asMap(out["channel"])["id"] != "ch-other" {
		t.Fatalf("team ID allowlist get ch-other = %v", out)
	}
	if out := callTool(t, idCS, "get_channel", map[string]any{"channel_id": "ch-alerts"}); asMap(out["channel"])["id"] != "ch-alerts" {
		t.Fatalf("channel ID allowlist get ch-alerts = %v", out)
	}
	if errText := callToolError(t, idCS, "get_channel", map[string]any{"channel_id": "ch-general"}); !strings.Contains(errText, "access denied by allowlist") {
		t.Fatalf("ID allowlist should deny ch-general: %q", errText)
	}
	lcID := callTool(t, idCS, "list_channels", nil)
	ids := map[string]bool{}
	for _, c := range asSlice(lcID["channels"]) {
		ids[asMap(c)["id"].(string)] = true
	}
	if !ids["ch-other"] || !ids["ch-alerts"] || len(ids) != 2 {
		t.Fatalf("ID allowlists list_channels = %v", ids)
	}
	// Channel-scoped search works when the channel ID is allowlisted even if the team itself is not.
	searchID := callTool(t, idCS, "search_posts", map[string]any{"terms": "alert", "channel_id": "ch-alerts"})
	if len(asSlice(searchID["posts"])) != 2 {
		t.Fatalf("channel-ID allowlist search_posts = %v", searchID)
	}
}

// TestToolJSONBodies ensures request JSON key names are what the Mattermost API expects.
func TestToolJSONBodies(t *testing.T) {
	fake := mmtest.New()
	defer fake.Close()
	app := newTestApp(t, fake, func(c *config.Config) { c.WriteEnabled = true; c.WriteLimit = 0 })
	cs := connectApp(t, app)
	callTool(t, cs, "post_message", map[string]any{"channel_id": "ch-general", "message": "body check"})
	found := false
	for _, r := range fake.RequestsCopy() {
		if r.Method == "POST" && r.Path == "/api/v4/posts" {
			var body map[string]any
			if err := json.Unmarshal(r.Body, &body); err != nil {
				t.Fatalf("post body not JSON: %v", err)
			}
			if body["channel_id"] == "ch-general" && body["message"] == "body check" {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("POST /posts JSON body mismatch")
	}
}

func TestChannelIDAllowlistAllowsExistingDMOnly(t *testing.T) {
	fake := mmtest.New()
	defer fake.Close()
	app := newTestApp(t, fake, func(c *config.Config) {
		c.ChannelAllowlist = []string{"ch-dm-bob"}
		c.WriteEnabled = true
		c.WriteLimit = 0
	})
	cs := connectApp(t, app)

	// Reading and sending to the allowlisted existing DM channel by username works.
	dm := callTool(t, cs, "get_direct_messages", map[string]any{"username": "bob"})
	if asMap(dm["channel"])["id"] != "ch-dm-bob" {
		t.Fatalf("channel-ID allowlist get_direct_messages bob = %v", dm)
	}
	directBefore := countRequests(fake, "POST", "/api/v4/channels/direct")
	sent := callTool(t, cs, "send_dm", map[string]any{"username": "bob", "message": "via allowlisted DM channel"})
	if asMap(sent["channel"])["id"] != "ch-dm-bob" {
		t.Fatalf("channel-ID allowlist send_dm bob = %v", sent)
	}
	if got := countRequests(fake, "POST", "/api/v4/channels/direct"); got != directBefore {
		t.Fatalf("send_dm to existing allowlisted DM channel should not create a channel (calls %d -> %d)", directBefore, got)
	}
	if out := callTool(t, cs, "create_dm", map[string]any{"username": "bob"}); asMap(out["channel"])["id"] != "ch-dm-bob" {
		t.Fatalf("channel-ID allowlist create_dm bob = %v", out)
	}
	// A non-allowlisted DM user is refused before any create-direct-channel call.
	before := countRequests(fake, "POST", "/api/v4/channels/direct")
	if msg := callToolError(t, cs, "send_dm", map[string]any{"username": "alex", "message": "denied"}); !strings.Contains(msg, "access denied by allowlist") {
		t.Fatalf("channel-ID allowlist send_dm alex error = %q", msg)
	}
	if got := countRequests(fake, "POST", "/api/v4/channels/direct"); got != before {
		t.Fatalf("denied send_dm still called create-direct-channel")
	}
	// Reading a DM not in the allowlist by username is refused.
	if msg := callToolError(t, cs, "get_direct_messages", map[string]any{"username": "alex"}); !strings.Contains(msg, "access denied by allowlist") {
		t.Fatalf("channel-ID allowlist get_direct_messages alex error = %q", msg)
	}
	// Files without post/channel linkage remain readable, but files linked to a denied channel are refused.
	created := callTool(t, cs, "upload_file", map[string]any{"channel_id": "ch-dm-bob", "file_path": func() string {
		p := filepath.Join(t.TempDir(), "dm.txt")
		_ = os.WriteFile(p, []byte("dm file"), 0o600)
		return p
	}()})
	fileID := asMap(asSlice(created["files"])[0])["id"].(string)
	if out := callTool(t, cs, "get_file_info", map[string]any{"file_id": fileID}); asMap(out["file"])["name"] != "dm.txt" {
		t.Fatalf("file linked to allowed DM channel should be readable: %v", out)
	}
	// Seed file-1 belongs to post-1 in ch-general, which is not allowlisted.
	if msg := callToolError(t, cs, "get_file_info", map[string]any{"file_id": "file-1"}); !strings.Contains(msg, "access denied by allowlist") {
		t.Fatalf("file linked to denied channel should be refused, got %q", msg)
	}
}
