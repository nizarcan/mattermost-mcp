package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nizarcan/mattermost-mcp/internal/mm"
)

func (a *App) registerBookmarks(srv *mcp.Server) {
	addRead(a, srv, toolSpec{Name: "list_bookmarks", Title: "List channel bookmarks",
		Description: "List bookmarks on a channel (Mattermost Entry+ channel bookmarks feature; returns the server's API error verbatim with a hint if unsupported).",
		Idempotent:  true}, a.toolListBookmarks)
	addWrite(a, srv, toolSpec{Name: "create_bookmark", Title: "Create channel bookmark",
		Description: "Create a link or file bookmark on a channel (Mattermost Entry+).",
		Idempotent:  false}, a.toolCreateBookmark)
	addWrite(a, srv, toolSpec{Name: "update_bookmark", Title: "Update channel bookmark",
		Description: "Update fields of a channel bookmark (Mattermost Entry+).",
		Idempotent:  true}, a.toolUpdateBookmark)
	addDestructive(a, srv, toolSpec{Name: "delete_bookmark", Title: "Delete channel bookmark",
		Description: "Delete a channel bookmark (Mattermost Entry+). Destructive: requires confirm=true and destructive tools enabled.",
		Idempotent:  true}, a.toolDeleteBookmark)
	addWrite(a, srv, toolSpec{Name: "update_bookmark_sort_order", Title: "Update bookmark sort order",
		Description: "Set the sort order of a channel bookmark (Mattermost Entry+).",
		Idempotent:  true}, a.toolUpdateBookmarkSortOrder)
}

type listBookmarksArgs struct {
	TeamChannelArgs
	BookmarksSince int64 `json:"bookmarks_since,omitempty" jsonschema:"Optional epoch-millisecond timestamp: return bookmarks added, updated, or deleted since then"`
}

func (a *App) toolListBookmarks(ctx context.Context, args listBookmarksArgs) (any, error) {
	if args.BookmarksSince < 0 {
		return nil, fmt.Errorf("bookmarks_since must be 0 or greater")
	}
	ch, err := a.resolveAllowedChannel(ctx, args.ChannelRef, args.TeamRef)
	if err != nil {
		return nil, err
	}
	bookmarks, err := a.Client.ListBookmarks(ctx, ch.ID, args.BookmarksSince)
	if err != nil {
		return nil, bookmarkHint(err)
	}
	if bookmarks == nil {
		bookmarks = []mm.ChannelBookmark{}
	}
	return map[string]any{
		"channel_id": ch.ID, "channel_name": ch.Name,
		"bookmarks": bookmarks, "count": len(bookmarks),
	}, nil
}

type createBookmarkArgs struct {
	TeamChannelArgs
	Type        string `json:"type" jsonschema:"Bookmark type: 'link' or 'file'"`
	DisplayName string `json:"display_name" jsonschema:"Bookmark display name"`
	LinkURL     string `json:"link_url,omitempty" jsonschema:"URL for a 'link' bookmark (required when type=link)"`
	FileID      string `json:"file_id,omitempty" jsonschema:"File ID for a 'file' bookmark (required when type=file)"`
	ImageURL    string `json:"image_url,omitempty" jsonschema:"Optional image URL for a 'link' bookmark"`
	Emoji       string `json:"emoji,omitempty" jsonschema:"Optional emoji for the bookmark"`
}

func (a *App) toolCreateBookmark(ctx context.Context, args createBookmarkArgs) (any, error) {
	if err := a.Guard.CheckWrite(); err != nil {
		return nil, err
	}
	bmType := strings.ToLower(strings.TrimSpace(args.Type))
	displayName := strings.TrimSpace(args.DisplayName)
	if displayName == "" {
		return nil, fmt.Errorf("display_name is required")
	}
	body := map[string]any{"type": bmType, "display_name": displayName}
	switch bmType {
	case "link":
		if strings.TrimSpace(args.LinkURL) == "" {
			return nil, fmt.Errorf("link_url is required for a link bookmark")
		}
		body["link_url"] = args.LinkURL
		if args.ImageURL != "" {
			body["image_url"] = args.ImageURL
		}
	case "file":
		if strings.TrimSpace(args.FileID) == "" {
			return nil, fmt.Errorf("file_id is required for a file bookmark")
		}
		body["file_id"] = args.FileID
	default:
		return nil, fmt.Errorf("invalid bookmark type %q: expected 'link' or 'file'", args.Type)
	}
	if args.Emoji != "" {
		body["emoji"] = args.Emoji
	}
	ch, err := a.resolveAllowedChannel(ctx, args.ChannelRef, args.TeamRef)
	if err != nil {
		return nil, err
	}
	if err := a.Guard.RecordWrite(); err != nil {
		return nil, err
	}
	bookmark, err := a.Client.CreateBookmark(ctx, ch.ID, body)
	if err != nil {
		return nil, bookmarkHint(err)
	}
	return map[string]any{"bookmark": bookmark, "channel_id": ch.ID, "channel_name": ch.Name}, nil
}

type updateBookmarkArgs struct {
	TeamChannelArgs
	BookmarkID  string `json:"bookmark_id" jsonschema:"Bookmark ID"`
	DisplayName string `json:"display_name,omitempty" jsonschema:"New display name"`
	LinkURL     string `json:"link_url,omitempty" jsonschema:"New link URL (for link bookmarks)"`
	FileID      string `json:"file_id,omitempty" jsonschema:"New file ID (for file bookmarks)"`
	ImageURL    string `json:"image_url,omitempty" jsonschema:"New image URL"`
	Emoji       string `json:"emoji,omitempty" jsonschema:"New emoji"`
}

func (a *App) toolUpdateBookmark(ctx context.Context, args updateBookmarkArgs) (any, error) {
	if err := a.Guard.CheckWrite(); err != nil {
		return nil, err
	}
	bookmarkID := strings.TrimSpace(args.BookmarkID)
	if bookmarkID == "" {
		return nil, fmt.Errorf("bookmark_id is required")
	}
	body := map[string]any{}
	if args.DisplayName != "" {
		body["display_name"] = args.DisplayName
	}
	if args.LinkURL != "" {
		body["link_url"] = args.LinkURL
	}
	if args.FileID != "" {
		body["file_id"] = args.FileID
	}
	if args.ImageURL != "" {
		body["image_url"] = args.ImageURL
	}
	if args.Emoji != "" {
		body["emoji"] = args.Emoji
	}
	if len(body) == 0 {
		return nil, fmt.Errorf("at least one of display_name, link_url, file_id, image_url, or emoji must be provided")
	}
	ch, err := a.resolveAllowedChannel(ctx, args.ChannelRef, args.TeamRef)
	if err != nil {
		return nil, err
	}
	if err := a.Guard.RecordWrite(); err != nil {
		return nil, err
	}
	resp, err := a.Client.UpdateBookmark(ctx, ch.ID, bookmarkID, body)
	if err != nil {
		return nil, bookmarkHint(err)
	}
	return map[string]any{"result": resp, "bookmark_id": bookmarkID, "channel_id": ch.ID}, nil
}

type deleteBookmarkArgs struct {
	TeamChannelArgs
	BookmarkID string `json:"bookmark_id" jsonschema:"Bookmark ID to delete"`
	Confirm    bool   `json:"confirm" jsonschema:"Must be true to confirm deleting this bookmark"`
}

func (a *App) toolDeleteBookmark(ctx context.Context, args deleteBookmarkArgs) (any, error) {
	if err := a.Guard.CheckDestructive(args.Confirm); err != nil {
		return nil, err
	}
	bookmarkID := strings.TrimSpace(args.BookmarkID)
	if bookmarkID == "" {
		return nil, fmt.Errorf("bookmark_id is required")
	}
	ch, err := a.resolveAllowedChannel(ctx, args.ChannelRef, args.TeamRef)
	if err != nil {
		return nil, err
	}
	if err := a.Guard.RecordWrite(); err != nil {
		return nil, err
	}
	bookmark, err := a.Client.DeleteBookmark(ctx, ch.ID, bookmarkID)
	if err != nil {
		return nil, bookmarkHint(err)
	}
	return map[string]any{"deleted": true, "bookmark_id": bookmarkID, "bookmark": bookmark, "channel_id": ch.ID}, nil
}

type bookmarkSortOrderArgs struct {
	TeamChannelArgs
	BookmarkID string `json:"bookmark_id" jsonschema:"Bookmark ID"`
	SortOrder  int64  `json:"sort_order" jsonschema:"New sort order (integer)"`
}

func (a *App) toolUpdateBookmarkSortOrder(ctx context.Context, args bookmarkSortOrderArgs) (any, error) {
	if err := a.Guard.CheckWrite(); err != nil {
		return nil, err
	}
	bookmarkID := strings.TrimSpace(args.BookmarkID)
	if bookmarkID == "" {
		return nil, fmt.Errorf("bookmark_id is required")
	}
	ch, err := a.resolveAllowedChannel(ctx, args.ChannelRef, args.TeamRef)
	if err != nil {
		return nil, err
	}
	if err := a.Guard.RecordWrite(); err != nil {
		return nil, err
	}
	bookmarks, err := a.Client.UpdateBookmarkSortOrder(ctx, ch.ID, bookmarkID, args.SortOrder)
	if err != nil {
		return nil, bookmarkHint(err)
	}
	if bookmarks == nil {
		bookmarks = []mm.ChannelBookmark{}
	}
	return map[string]any{"bookmarks": bookmarks, "count": len(bookmarks), "channel_id": ch.ID, "bookmark_id": bookmarkID, "sort_order": args.SortOrder}, nil
}
