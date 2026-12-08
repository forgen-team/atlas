package collector

// The stages of a collect run: 지금 모으기 on the standalone screen shows
// 수집 → 분석 (→ 올림 when the build links to Witems), and the Mac reports the
// same stages of a Witems request (받음 → 수집 → 분석 → 올림).
const (
	StageRequested = "requested" // made on the screen, the Mac has not seen it yet
	StageReceived  = "received"
	StageCollect   = "collect"
	StageAnalyze   = "analyze"
	StageUpload    = "upload"
	StageDone      = "done" // the request is removed; Run (if any) becomes the plan's last run
)
