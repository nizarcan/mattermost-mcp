package mcpserver

import (
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nizarcan/mattermost-mcp/internal/config"
	"github.com/nizarcan/mattermost-mcp/internal/fsutil"
	"github.com/nizarcan/mattermost-mcp/internal/mm"
)

func boolPtr(v bool) *bool { return &v }

const defaultFileContentBytes = 8 << 20

func (a *App) registerFiles(srv *mcp.Server) {
	addWrite(a, srv, toolSpec{Name: "upload_file", Title: "Upload file",
		Description: "Upload a local file to a channel and return its file metadata (file id). Add the returned file id to a post_message file_ids array to attach it. Enforces MATTERMOST_UPLOAD_DIRS when configured.",
		Idempotent:  false}, a.toolUploadFile)
	addRead(a, srv, toolSpec{Name: "get_file_info", Title: "Get file info",
		Description: "Get metadata for an uploaded file by file_id.",
		Idempotent:  true}, a.toolGetFileInfo)
	addRead(a, srv, toolSpec{Name: "get_file_link", Title: "Get file link",
		Description: "Get a public link and the server download URL for a file by file_id. Fails verbatim if public links are disabled.",
		Idempotent:  true}, a.toolGetFileLink)
	addRead(a, srv, toolSpec{Name: "get_file_content", Title: "Get file content",
		Description: "Download a file and return its bytes base64-encoded (default cap 8 MiB, bounded by MATTERMOST_MAX_DOWNLOAD_MB). Use download_file for larger files.",
		Idempotent:  true}, a.toolGetFileContent)
	addRead(a, srv, toolSpec{Name: "download_file", Title: "Download file to disk",
		Description:      "Download a file into the local downloads directory (default ~/Downloads/mattermost), choosing a safe, never-overwritten filename. Only writes a new local file; does not change Mattermost. destination_dir must stay inside the downloads directory.",
		Idempotent:       false,
		ReadOnlyOverride: boolPtr(false)}, a.toolDownloadFile)
}

func (a *App) getAllowedFileInfo(ctx context.Context, fileID string) (*mm.FileInfo, error) {
	fileID = strings.TrimSpace(fileID)
	if fileID == "" {
		return nil, fmt.Errorf("file_id is required")
	}
	fi, err := a.Client.GetFileInfo(ctx, fileID)
	if err != nil {
		return nil, fmt.Errorf("file %q: %w", fileID, err)
	}
	if err := a.checkFileChannel(ctx, fi); err != nil {
		return nil, err
	}
	return fi, nil
}

type uploadFileArgs struct {
	TeamChannelArgs
	FilePath string `json:"file_path" jsonschema:"Local path of the file to upload (absolute, relative to the server process, or ~/...)"`
	Filename string `json:"filename,omitempty" jsonschema:"Optional filename override shown in Mattermost"`
}

func (a *App) toolUploadFile(ctx context.Context, args uploadFileArgs) (any, error) {
	if err := a.Guard.CheckWrite(); err != nil {
		return nil, err
	}
	ch, err := a.resolveAllowedChannel(ctx, args.ChannelRef, args.TeamRef)
	if err != nil {
		return nil, err
	}
	expanded := config.ExpandHome(args.FilePath, nil)
	resolved, err := fsutil.ResolveUploadPath(expanded, a.Cfg.UploadDirs)
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(resolved)
	if err != nil {
		return nil, fmt.Errorf("read upload file: %w", err)
	}
	filename := strings.TrimSpace(args.Filename)
	if filename == "" {
		filename = filepath.Base(resolved)
	}
	filename = fsutil.SanitizeFilename(filename)
	if err := a.Guard.RecordWrite(); err != nil {
		return nil, err
	}
	resp, err := a.Client.UploadFile(ctx, ch.ID, filename, data)
	if err != nil {
		return nil, err
	}
	files := make([]map[string]any, 0, len(resp.FileInfos))
	for i := range resp.FileInfos {
		files = append(files, fileInfoView(&resp.FileInfos[i]))
	}
	return map[string]any{
		"channel_id": ch.ID, "channel_name": ch.Name,
		"files": files, "count": len(files), "uploaded": true,
	}, nil
}

type fileIDArgs struct {
	FileID string `json:"file_id" jsonschema:"Mattermost file ID"`
}

func (a *App) toolGetFileInfo(ctx context.Context, args fileIDArgs) (any, error) {
	fi, err := a.getAllowedFileInfo(ctx, args.FileID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"file": fileInfoView(fi)}, nil
}

func (a *App) toolGetFileLink(ctx context.Context, args fileIDArgs) (any, error) {
	fi, err := a.getAllowedFileInfo(ctx, args.FileID)
	if err != nil {
		return nil, err
	}
	link, err := a.Client.GetFileLink(ctx, fi.ID)
	if err != nil {
		return nil, err
	}
	downloadURL := strings.TrimRight(a.Cfg.ServerURL, "/") + "/api/v4/files/" + url.PathEscape(fi.ID) + "?download=1"
	out := map[string]any{
		"file_id":      fi.ID,
		"name":         fi.Name,
		"link":         link,
		"download_url": downloadURL,
	}
	return out, nil
}

type getFileContentArgs struct {
	FileID   string `json:"file_id" jsonschema:"Mattermost file ID"`
	MaxBytes int    `json:"max_bytes,omitempty" jsonschema:"Maximum bytes to return (default 8 MiB, capped by MATTERMOST_MAX_DOWNLOAD_MB)"`
}

func (a *App) toolGetFileContent(ctx context.Context, args getFileContentArgs) (any, error) {
	fi, err := a.getAllowedFileInfo(ctx, args.FileID)
	if err != nil {
		return nil, err
	}
	hardMax := int64(a.Cfg.MaxDownloadMB) << 20
	maxBytes := int64(defaultFileContentBytes)
	if args.MaxBytes < 0 {
		return nil, fmt.Errorf("max_bytes must be 0 or greater")
	}
	if args.MaxBytes > 0 {
		maxBytes = int64(args.MaxBytes)
	}
	cappedByConfig := false
	if maxBytes > hardMax {
		maxBytes = hardMax
		cappedByConfig = true
	}
	if fi.Size > maxBytes {
		return nil, fmt.Errorf("file %q is %d bytes, which exceeds max_bytes=%d; use download_file or request a larger max_bytes (up to %d bytes)", fi.Name, fi.Size, maxBytes, hardMax)
	}
	resp, err := a.Client.GetFileStream(ctx, fi.ID)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read file %s: %w", fi.ID, err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("file %q exceeds max_bytes=%d; use download_file instead", fi.Name, maxBytes)
	}
	mimeType := fi.MimeType
	if mimeType == "" {
		mimeType = resp.Header.Get("Content-Type")
	}
	out := map[string]any{
		"file_id":        fi.ID,
		"name":           fi.Name,
		"mime_type":      mimeType,
		"bytes":          len(data),
		"encoding":       "base64",
		"content_base64": base64.StdEncoding.EncodeToString(data),
		"max_bytes":      maxBytes,
	}
	if cappedByConfig {
		out["max_bytes_capped"] = true
	}
	return out, nil
}

type downloadFileArgs struct {
	FileID         string `json:"file_id" jsonschema:"Mattermost file ID"`
	DestinationDir string `json:"destination_dir,omitempty" jsonschema:"Optional destination directory inside MATTERMOST_DOWNLOADS_DIR (relative paths are resolved inside it)"`
}

func (a *App) toolDownloadFile(ctx context.Context, args downloadFileArgs) (any, error) {
	fi, err := a.getAllowedFileInfo(ctx, args.FileID)
	if err != nil {
		return nil, err
	}
	root, err := filepath.Abs(config.ExpandHome(a.Cfg.DownloadsDir, nil))
	if err != nil {
		return nil, fmt.Errorf("resolve downloads directory: %w", err)
	}
	destDir, err := fsutil.ConfinedDir(args.DestinationDir, root)
	if err != nil {
		return nil, err
	}
	maxBytes := int64(a.Cfg.MaxDownloadMB) << 20
	if fi.Size > maxBytes {
		return nil, fmt.Errorf("file %q is %d bytes, which exceeds MATTERMOST_MAX_DOWNLOAD_MB=%d", fi.Name, fi.Size, a.Cfg.MaxDownloadMB)
	}
	resp, err := a.Client.GetFileStream(ctx, fi.ID)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	sourceName := fi.Name
	if strings.TrimSpace(sourceName) == "" {
		sourceName = "download"
	}
	f, finalPath, err := fsutil.CreateUnique(destDir, sourceName)
	if err != nil {
		return nil, err
	}
	cleanup := func() {
		_ = f.Close()
		_ = os.Remove(finalPath)
	}
	n, copyErr := io.Copy(f, io.LimitReader(resp.Body, maxBytes+1))
	if copyErr != nil {
		cleanup()
		return nil, fmt.Errorf("download file %s: %w", fi.ID, copyErr)
	}
	if n > maxBytes {
		cleanup()
		return nil, fmt.Errorf("file %q exceeds MATTERMOST_MAX_DOWNLOAD_MB=%d; partial download was removed", fi.Name, a.Cfg.MaxDownloadMB)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(finalPath)
		return nil, fmt.Errorf("finalize download %s: %w", finalPath, err)
	}
	return map[string]any{
		"file_id":     fi.ID,
		"name":        filepath.Base(finalPath),
		"path":        finalPath,
		"bytes":       n,
		"source_name": fi.Name,
	}, nil
}
