package snapshot

import "github.com/forgen-team/atlas/internal/i18n"

func init() {
	i18n.Register(map[string]i18n.Msg{
		"srv.snapshot.skipped": {En: "Folder not found or not a git repository: %s", Ko: "폴더가 없거나 git 저장소가 아니에요: %s"},
		"srv.snapshot.not_git": {En: "Folder not found or not a git repository", Ko: "폴더가 없거나 git 저장소가 아니에요"},
	})
	// Shown texts are short; the path and git's own error go to the server log.
	// Older versions saved a source's last_error (and printed the skipped
	// line) in Korean with the path and git's error: those are shown in the
	// current language without them (oss-r4 B3).
	i18n.MarkStored("srv.snapshot.not_git", "%s: 폴더가 없거나 git 저장소가 아니에요(%v)")
	i18n.MarkStored("srv.snapshot.skipped", "건너뛴 저장소(폴더가 없거나 git 저장소가 아님): %s")
}
