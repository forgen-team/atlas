package flow

import "slices"

// FeatureGroup is a business group of features (업무 묶음): a name people use,
// one line, its features in work order, then the ones whose place is unknown.
type FeatureGroup struct {
	ID      string      `json:"id"`
	Name    string      `json:"name"`
	Line    string      `json:"line,omitempty"`
	Renamed bool        `json:"renamed,omitempty"` // a person set the name
	Steps   []GroupStep `json:"steps"`
	Other   []string    `json:"other"` // feature ids with no known place in the order
}

// GroupStep is one feature in the group's work order. Weak: the code shows no
// table handed on along the order to or from it — only the model's reading of
// names and screens puts it here.
type GroupStep struct {
	ID    string `json:"id"`
	Weak  bool   `json:"weak,omitempty"`
	After string `json:"after,omitempty"` // an earlier step whose written table it reads
	Table string `json:"table,omitempty"` // that table
}

// OrderGroup keeps the work order (the model's reading of names and screens:
// tables shared by many features would pull it apart) and checks each step
// against the code: a step that reads a table an earlier step writes, or
// writes one a later step reads, has evidence; the rest are weak.
func OrderGroup(order []string, byID map[string]Feature) []GroupStep {
	var ids []string
	for _, id := range order {
		if _, ok := byID[id]; ok && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	steps := make([]GroupStep, len(ids))
	feeds := make([]bool, len(ids))
	for i, id := range ids {
		steps[i].ID = id
		b := byID[id]
		for j := i - 1; j >= 0 && steps[i].After == ""; j-- { // the nearest earlier step
			for _, t := range byID[ids[j]].Tables {
				if t.Write && reads(b, t.Name) && !writes(b, t.Name) {
					steps[i].After, steps[i].Table = ids[j], t.Name
					feeds[j] = true
					break
				}
			}
		}
	}
	for i := range steps {
		steps[i].Weak = steps[i].After == "" && !feeds[i]
	}
	return steps
}

func writes(f Feature, table string) bool {
	return slices.ContainsFunc(f.Tables, func(t FeatureTable) bool { return t.Name == table && t.Write })
}

func reads(f Feature, table string) bool {
	return slices.ContainsFunc(f.Tables, func(t FeatureTable) bool { return t.Name == table })
}
