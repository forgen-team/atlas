package collector

import "github.com/forgen-team/atlas/internal/i18n"

// Texts of the public part (Scan) in the server language.
func init() {
	i18n.Register(map[string]i18n.Msg{
		"srv.collector.no_home": {En: "cannot expand ~: the home folder is unknown", Ko: "홈 폴더를 몰라 ~ 를 풀지 못했어요"},
		"srv.collector.not_abs": {En: "a root folder must be an absolute path or start with ~/: %q", Ko: "루트 폴더는 절대 경로나 ~/ 로 시작해야 해요: %q"},
	})
}
