package fsutil

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSanitizeFilename(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"report.txt", "report.txt"},
		{"../../etc/passwd", "passwd"},
		{`..\..\windows\system32\cmd.exe`, "cmd.exe"},
		{"CON.txt", "_CON.txt"},
		{"nul", "_nul"},
		{"LPT1.log", "_LPT1.log"},
		{"com9", "_com9"},
		{"console.txt", "console.txt"},
		{"report.txt. ", "report.txt"},
		{"trailing...   ", "trailing"},
		{`a<b>c:d"e|f?g*h`, "a_b_c_d_e_f_g_h"},
		{"bad\x00name\x1f\n\t.txt", "badname.txt"},
		{"", "download"},
		{".", "download"},
		{"..", "download"},
		{"...", "download"},
		{"  spaced name .txt  ", "spaced name .txt"},
		{"project.2026-01-01.tar.gz", "project.2026-01-01.tar.gz"},
	}
	for _, tc := range cases {
		if got := SanitizeFilename(tc.in); got != tc.want {
			t.Errorf("SanitizeFilename(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	// 255-byte UTF-8 shortening preserves the extension.
	longASCII := strings.Repeat("a", 300) + ".txt"
	got := SanitizeFilename(longASCII)
	if len(got) != 255 || !strings.HasSuffix(got, ".txt") || strings.HasSuffix(got, "..txt") {
		t.Errorf("long ASCII sanitize len=%d suffix=%q", len(got), got[len(got)-8:])
	}
	longUTF8 := strings.Repeat("é", 200) + ".md"
	got = SanitizeFilename(longUTF8)
	if len(got) > 255 || !utf8.ValidString(got) || !strings.HasSuffix(got, ".md") {
		t.Errorf("long UTF-8 sanitize len=%d valid=%v suffix=%q", len(got), utf8.ValidString(got), got[len(got)-5:])
	}
	longEmoji := strings.Repeat("😀", 100) + ".json"
	got = SanitizeFilename(longEmoji)
	if len(got) > 255 || !utf8.ValidString(got) || !strings.HasSuffix(got, ".json") {
		t.Errorf("long emoji sanitize len=%d valid=%v", len(got), utf8.ValidString(got))
	}
	// Path components never survive.
	if got := SanitizeFilename("/tmp/../secret/" + strings.Repeat("z", 400) + ".bin"); strings.ContainsAny(got, "/\\") || len(got) > 255 {
		t.Errorf("sanitized path still contains separators or exceeds 255 bytes: len=%d", len(got))
	}
}

func TestCreateUniqueNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	f1, p1, err := CreateUnique(dir, "report.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f1.WriteString("first")
	_ = f1.Close()
	f2, p2, err := CreateUnique(dir, "report.txt")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f2.WriteString("second")
	_ = f2.Close()
	f3, p3, err := CreateUnique(dir, "report.txt")
	if err != nil {
		t.Fatal(err)
	}
	_ = f3.Close()
	if filepath.Base(p1) != "report.txt" || filepath.Base(p2) != "report (1).txt" || filepath.Base(p3) != "report (2).txt" {
		t.Fatalf("unexpected unique names: %s, %s, %s", filepath.Base(p1), filepath.Base(p2), filepath.Base(p3))
	}
	d1, _ := os.ReadFile(p1)
	d2, _ := os.ReadFile(p2)
	if string(d1) != "first" || string(d2) != "second" {
		t.Fatalf("existing files were overwritten: %q %q", d1, d2)
	}
	info, _ := os.Stat(p1)
	if info.Mode().Perm() != 0o600 {
		t.Errorf("created file mode = %o, want 600", info.Mode().Perm())
	}

	// Traversal names are confined to dir.
	_, p4, err := CreateUnique(dir, "../../etc/passwd")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(p4) != dir || filepath.Base(p4) != "passwd" {
		t.Fatalf("traversal name escaped dir: %s", p4)
	}
	// Reserved names are prefixed.
	_, p5, err := CreateUnique(dir, "CON.txt")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(p5) != "_CON.txt" {
		t.Fatalf("reserved name = %s", filepath.Base(p5))
	}
	// Long names keep extension and 255-byte limit even with numeric suffix.
	long := strings.Repeat("x", 300) + ".tar.gz"
	_, lp1, err := CreateUnique(dir, long)
	if err != nil {
		t.Fatal(err)
	}
	_, lp2, err := CreateUnique(dir, long)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{lp1, lp2} {
		base := filepath.Base(p)
		if len(base) > 255 || !utf8.ValidString(base) || !strings.HasSuffix(base, ".gz") {
			t.Errorf("long unique name invalid: len=%d suffix=%q", len(base), base[len(base)-6:])
		}
	}
	if filepath.Base(lp2) == filepath.Base(lp1) {
		t.Fatalf("long name collision: %s", filepath.Base(lp1))
	}
}

func TestConfinedDirAndUploadAllowlist(t *testing.T) {
	root := filepath.Join(t.TempDir(), "Downloads", "mattermost")
	inside, err := ConfinedDir("", root)
	if err != nil {
		t.Fatalf("ConfinedDir empty: %v", err)
	}
	if inside != root {
		t.Fatalf("ConfinedDir empty = %s, want %s", inside, root)
	}
	sub, err := ConfinedDir("nested/sub", root)
	if err != nil || sub != filepath.Join(root, "nested", "sub") {
		t.Fatalf("ConfinedDir relative = %s, err=%v", sub, err)
	}
	if _, err := ConfinedDir("../escape", root); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("ConfinedDir traversal should fail, got %v", err)
	}
	outsideDir := t.TempDir()
	if _, err := ConfinedDir(outsideDir, root); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("ConfinedDir absolute outside should fail, got %v", err)
	}
	// Symlink inside root pointing outside must be rejected.
	link := filepath.Join(root, "link-out")
	if err := os.Symlink(outsideDir, link); err != nil {
		t.Fatal(err)
	}
	if _, err := ConfinedDir("link-out", root); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("ConfinedDir symlink escape should fail, got %v", err)
	}
	insideOK, err := Within(sub, root)
	if err != nil || !insideOK {
		t.Fatalf("Within(inside) = %v, %v", insideOK, err)
	}
	outsideOK, err := Within(link, root)
	if err != nil || outsideOK {
		t.Fatalf("Within(symlink escape) = %v, %v", outsideOK, err)
	}
	siblingOK, _ := Within(filepath.Join(root, "..", "mattermost-other"), root)
	if siblingOK {
		t.Fatalf("sibling directory with shared prefix must not be within root")
	}

	// Upload allowlist.
	uploadRoot := t.TempDir()
	otherRoot := t.TempDir()
	allowedFile := filepath.Join(uploadRoot, "doc.txt")
	if err := os.WriteFile(allowedFile, []byte("doc"), 0o600); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(otherRoot, "secret.txt")
	if err := os.WriteFile(outsideFile, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkFile := filepath.Join(uploadRoot, "link.txt")
	if err := os.Symlink(outsideFile, linkFile); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveUploadPath(allowedFile, []string{uploadRoot}); err != nil {
		t.Fatalf("allowed upload rejected: %v", err)
	}
	if _, err := ResolveUploadPath(outsideFile, []string{uploadRoot}); err == nil || !strings.Contains(err.Error(), "outside MATTERMOST_UPLOAD_DIRS") {
		t.Fatalf("outside upload should be refused, got %v", err)
	}
	if _, err := ResolveUploadPath(linkFile, []string{uploadRoot}); err == nil {
		t.Fatalf("symlink upload escape should be refused")
	}
	if _, err := ResolveUploadPath(uploadRoot, []string{uploadRoot}); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("directory upload should be refused, got %v", err)
	}
	if _, err := ResolveUploadPath(outsideFile, nil); err != nil {
		t.Fatalf("empty upload allowlist should permit any readable regular file: %v", err)
	}
	if _, err := ResolveUploadPath(filepath.Join(uploadRoot, "missing.txt"), nil); err == nil {
		t.Fatalf("missing upload file should fail")
	}
}
