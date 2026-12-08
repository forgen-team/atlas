package main

import "github.com/forgen-team/atlas/internal/i18n"

// Usage of `atlas rules` (cli_rules.go).
func init() {
	i18n.Register(map[string]i18n.Msg{
		"usage.rules": {
			En: "  atlas [--data-dir DIR] rules [<workspace>]   (list and check the extract rule packs: built-in + rules/ in the data folder + rules/ in the workspace)",
			Ko: "  atlas [--data-dir DIR] rules [<작업공간>]   (추출 규칙 팩 목록·검증: 내장 + 데이터 폴더 rules/ + 작업 공간 rules/)"},

		"rules.dir_missing": {En: "missing", Ko: "없음"},
		"rules.dir_present": {En: "present", Ko: "있음"},
		"rules.user_dir":    {En: "user pack folder (%s): %s\n", Ko: "사용자 팩 폴더 (%s): %s\n"},
		"rules.header":      {En: "pack\tversion\tlanguage\tlocation", Ko: "팩\t판\t언어\t위치"},
	})
}
