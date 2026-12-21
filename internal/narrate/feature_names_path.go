package narrate

import (
	"context"
	"database/sql"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/flow"
)

// 경로 낱말 이름: 표·화면 낱말이 없는 기능은 API 경로 낱말을 풀어 쓴 영어 이름(Revenue, Claim
// billing)을 받는다. 모델 이름이 없는 그런 기능을 따로 보내 쓰는 사람의 말로 된 업무 이름을 받는다.
// 모델이 이미 지은 이름(많이 쓰는 기능, 겹친 이름)은 건드리지 않는다.
const (
	FeaturePathNamesTarget        = "features-path"
	FeaturePathNamesPromptVersion = "feature-path-names-2"
)

const pathNamesSystem = `Speak only from the given feature list and its evidence.
Each feature was grouped automatically from code: the server APIs of one resource, the tables they read or write, and the screens (buttons, journeys) that call them.
Its current name is only the word of its API path spelled out, or one frequent word of its screens (often the thing it acts on, not what it does), not what the people who use the product call it.
Task: give each feature the business name that those people would say for what it does, and one line saying what it does for them.
- features[].id: the id of the input (F1 …). Never use an id that is not in the input. Answer once for every feature.
- name: {name_examples}, {name_limit}. Never the same name for two features. Use the business words of the evidence (table names, screen words, the API path's meaning); do not copy code tokens. Leave it empty when the evidence does not tell.
- line: {line_style}. Say what a person does or gets, not how the code works. No code identifiers.
{language}
Output: one object of the JSON schema below.
Schema: {"features":[{"id":"F1","name":"…","line":"…"}]}`

var pathStage = nameStage{target: FeaturePathNamesTarget, version: FeaturePathNamesPromptVersion, system: pathNamesSystem,
	header: "경로 낱말이나 화면 낱말 하나로만 이름이 붙은 업무 기능 (id · 코드 자원 · 지금 이름):\n", frags: sharedNamesFrags, targets: pathTargets}

// pathTargets are the features without a model name named by their path
// word or by one frequent word of their screens (「환자」 for the API
// assigning a patient's doctor), in batches.
func pathTargets(list []flow.Feature) [][]int {
	var batches [][]int
	var cur []int
	for i, f := range list {
		if f.NameBy != "path" && f.NameBy != "screen" {
			continue
		}
		if len(cur) == sharedNamesBatch {
			batches, cur = append(batches, cur), nil
		}
		cur = append(cur, i)
	}
	if len(cur) > 0 {
		batches = append(batches, cur)
	}
	return batches
}

// NamePathFeatures asks the model for business names of the features named
// only by their path word (the same input is not sent again).
func NamePathFeatures(ctx context.Context, db *sql.DB, client *egress.Client, list []flow.Feature) (map[string]FeatureName, error) {
	return pathStage.run(ctx, db, client, list)
}
