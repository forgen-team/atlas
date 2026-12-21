package main

import "github.com/forgen-team/atlas/internal/i18n"

// Messages of `atlas embed` (cli_embed.go).
func init() {
	i18n.Register(map[string]i18n.Msg{
		"usage.embed": {
			En: "  atlas [--data-dir DIR] embed <workspace> [--budget 30m]   (embed the code pieces of the latest snapshots that have none yet; ATLAS_EMBED_URL, ATLAS_EMBED_MODEL)",
			Ko: "  atlas [--data-dir DIR] embed <작업공간> [--budget 30m]   (최신 스냅샷의 아직 없는 코드 조각 임베딩 만들기; ATLAS_EMBED_URL, ATLAS_EMBED_MODEL)"},
		"embed.done": {En: "embeddings: %d made, %d removed, %d left · %s", Ko: "임베딩: %d개 만듦, %d개 지움, %d개 남음 · %s"},
	})
}
