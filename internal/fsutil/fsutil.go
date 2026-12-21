// Package fsutil implements safe local-file handling for uploads and
// downloads: portable filename sanitization, never-overwrite numeric suffixes,
// and directory confinement.
package fsutil

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const maxFilenameBytes = 255

var windowsReserved = map[string]bool{
	"CON": true, "PRN": true, "AUX": true, "NUL": true,
	"COM1": true, "COM2": true, "COM3": true, "COM4": true, "COM5": true,
	"COM6": true, "COM7": true, "COM8": true, "COM9": true,
	"LPT1": true, "LPT2": true, "LPT3": true, "LPT4": true, "LPT5": true,
	"LPT6": true, "LPT7": true, "LPT8": true, "LPT9": true,
}

func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	n := 0
	for _, r := range s {
		l := utf8.RuneLen(r)
		if l < 0 {
			l = 1
		}
		if n+l > maxBytes {
			break
		}
		n += l
	}
	return s[:n]
}

func splitExt(name string) (base, ext string) {
	idx := strings.LastIndex(name, ".")
	if idx <= 0 || idx == len(name)-1 {
		return name, ""
	}
	ext = name[idx:]
	if len(ext) > 128 {
		return name, ""
	}
	return name[:idx], ext
}

// SanitizeFilename turns an arbitrary remote filename into a safe single path
// component. It removes directory components and control characters, replaces
// Windows-invalid characters, strips trailing dots/spaces, protects reserved
// device names, and shortens long names to 255 UTF-8 bytes while preserving
// the extension where possible.
func SanitizeFilename(name string) string {
	s := strings.ReplaceAll(name, "\\", "/")
	if i := strings.LastIndex(s, "/"); i >= 0 {
		s = s[i+1:]
	}
	// Strip NUL, control characters, and invalid Windows filename chars.
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == 0 || r < 0x20 || r == 0x7f:
			continue
		case strings.ContainsRune(`<>:"/\|?*`, r):
			b.WriteRune('_')
		default:
			b.WriteRune(r)
		}
	}
	s = strings.TrimSpace(b.String())
	s = strings.TrimRight(s, " .")
	if s == "" || s == "." || s == ".." {
		s = "download"
	}
	base, ext := splitExt(s)
	reservedBase := strings.ToUpper(strings.TrimRight(strings.SplitN(base, ".", 2)[0], " "))
	if windowsReserved[reservedBase] {
		s = "_" + s
		base, ext = splitExt(s)
	}
	// Preserve the extension when shortening. If the extension alone is too
	// large, truncate the whole name instead.
	if len(s) > maxFilenameBytes {
		if ext != "" && len(ext) < maxFilenameBytes-1 {
			base = truncateUTF8(base, maxFilenameBytes-len(ext))
			if base == "" {
				base = "download"
				if len(base)+len(ext) > maxFilenameBytes {
					base = truncateUTF8(base, maxFilenameBytes-len(ext))
				}
			}
			s = base + ext
		} else {
			s = truncateUTF8(s, maxFilenameBytes)
		}
	}
	s = strings.TrimRight(s, " .")
	if s == "" {
		s = "download"
	}
	return s
}

func candidateName(base, ext string, n int) string {
	suffix := ""
	if n > 0 {
		suffix = fmt.Sprintf(" (%d)", n)
	}
	maxBase := maxFilenameBytes - len(suffix) - len(ext)
	if maxBase <= 0 {
		// Extension too large to combine with the suffix: drop it.
		ext = ""
		maxBase = maxFilenameBytes - len(suffix)
	}
	if len(base) > maxBase {
		base = truncateUTF8(base, maxBase)
	}
	if base == "" {
		base = truncateUTF8("file", maxBase)
		if base == "" {
			base = "f"
		}
	}
	return base + suffix + ext
}

// CreateUnique creates a brand-new file in dir using sanitized name and a
// numeric suffix ("name (1).ext", "name (2).ext", ...) when needed. It never
// overwrites an existing path. The returned file is opened read/write with
// mode 0600.
func CreateUnique(dir, name string) (*os.File, string, error) {
	safe := SanitizeFilename(name)
	base, ext := splitExt(safe)
	for n := 0; n < 100000; n++ {
		candidate := candidateName(base, ext, n)
		path := filepath.Join(dir, candidate)
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil {
			return f, path, nil
		}
		if errors.Is(err, os.ErrExist) {
			continue
		}
		return nil, "", fmt.Errorf("create %s: %w", path, err)
	}
	return nil, "", fmt.Errorf("could not find a free filename for %q in %s", safe, dir)
}

// resolveExisting resolves symlinks for the longest existing prefix of path.
func resolveExisting(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	var tail []string
	cur := abs
	for {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			for i := len(tail) - 1; i >= 0; i-- {
				resolved = filepath.Join(resolved, tail[i])
			}
			return filepath.Clean(resolved), nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return abs, nil
		}
		tail = append(tail, filepath.Base(cur))
		cur = parent
	}
}

// Within reports whether path is equal to or inside root after resolving
// symlinks and relative components.
func Within(path, root string) (bool, error) {
	p, err := resolveExisting(path)
	if err != nil {
		return false, err
	}
	r, err := resolveExisting(root)
	if err != nil {
		return false, err
	}
	rel, err := filepath.Rel(r, p)
	if err != nil {
		return false, nil
	}
	if rel == "." {
		return true, nil
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)), nil
}

// ConfinedDir returns the resolved destination directory, creating it if
// needed, and refuses directories outside downloadsRoot.
func ConfinedDir(dir, downloadsRoot string) (string, error) {
	if err := os.MkdirAll(downloadsRoot, 0o700); err != nil {
		return "", fmt.Errorf("create downloads directory %s: %w", downloadsRoot, err)
	}
	rootResolved, err := filepath.EvalSymlinks(downloadsRoot)
	if err != nil {
		return "", fmt.Errorf("resolve downloads directory %s: %w", downloadsRoot, err)
	}
	rootAbs, err := filepath.Abs(rootResolved)
	if err != nil {
		return "", err
	}
	target := rootAbs
	if strings.TrimSpace(dir) != "" {
		target = dir
		if !filepath.IsAbs(target) {
			// Relative destination directories are interpreted relative to the
			// downloads root, never the process working directory.
			target = filepath.Join(rootAbs, target)
		}
	}
	inside, err := Within(target, rootAbs)
	if err != nil {
		return "", fmt.Errorf("check destination %s: %w", dir, err)
	}
	if !inside {
		return "", fmt.Errorf("destination_dir %q is outside the configured downloads directory %s; downloads are confined to MATTERMOST_DOWNLOADS_DIR", dir, rootAbs)
	}
	resolved, err := resolveExisting(target)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(resolved, 0o700); err != nil {
		return "", fmt.Errorf("create destination %s: %w", resolved, err)
	}
	// Re-check after creation (defends against symlink swaps).
	final, err := filepath.EvalSymlinks(resolved)
	if err != nil {
		return "", err
	}
	inside, err = Within(final, rootAbs)
	if err != nil || !inside {
		return "", fmt.Errorf("destination_dir %q resolves outside the configured downloads directory", dir)
	}
	return final, nil
}

// ResolveUploadPath validates a local upload path against optional allowed
// directories. Symlinks are resolved before checking containment, and only
// regular readable files are accepted. An empty allowedDirs list permits any
// readable regular file.
func ResolveUploadPath(path string, allowedDirs []string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", fmt.Errorf("file_path is required")
	}
	resolved, err := filepath.Abs(path)
	if err != nil {
		return "", fmt.Errorf("resolve file_path %q: %w", path, err)
	}
	resolved, err = filepath.EvalSymlinks(resolved)
	if err != nil {
		return "", fmt.Errorf("resolve file_path %q: %w", path, err)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", fmt.Errorf("stat file_path %q: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("file_path %q is not a regular file", path)
	}
	f, err := os.Open(resolved)
	if err != nil {
		return "", fmt.Errorf("open file_path %q: %w", path, err)
	}
	_ = f.Close()
	if len(allowedDirs) == 0 {
		return resolved, nil
	}
	for _, root := range allowedDirs {
		if strings.TrimSpace(root) == "" {
			continue
		}
		inside, err := Within(resolved, root)
		if err != nil {
			continue
		}
		if inside {
			return resolved, nil
		}
	}
	return "", fmt.Errorf("file_path %q is outside MATTERMOST_UPLOAD_DIRS (%s)", path, strings.Join(allowedDirs, ", "))
}
