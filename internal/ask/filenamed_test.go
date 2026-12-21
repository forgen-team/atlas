package ask

import "testing"

func TestFileNamedBy(t *testing.T) {
	concepts := []Concept{{Key: "patient", Terms: []string{"patient", "환자"}, Ident: true}, {Key: "merge", Terms: []string{"merge", "병합"}, Ident: true}}
	for _, c := range []struct {
		path string
		want bool
	}{
		{"src/growth-habit/services/patient-merge.ts", true},
		{"src/patients/patientMerge.vue", true},
		{"src/patients/patient_merges.ts", true},
		{"src/patients/merge.ts", false},                     // one word says no subject
		{"scripts/tools/merge-duplicate-patients.ts", false}, // a word the question does not say
		{"src/components/patient-memo/usePatientNoteCallMerge.ts", false},
	} {
		if got := fileNamedBy(concepts, c.path); got != c.want {
			t.Errorf("%s: got %v, want %v", c.path, got, c.want)
		}
	}
}
