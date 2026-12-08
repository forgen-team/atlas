package httpapi

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestNoiseSettings(t *testing.T) {
	h := auditServer(t)
	rec := raw(t, h, http.MethodGet, "/v1/workspaces/acme/noise", "")
	var v noiseView
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || rec.Code != http.StatusOK || len(v.Rules) != 4 || len(v.Settings.ExcludePaths) != 0 {
		t.Fatalf("get = %d %s %v", rec.Code, rec.Body, err)
	}
	rec = raw(t, h, http.MethodPut, "/v1/workspaces/acme/noise", `{"excludePaths":[" legacy ","legacy","*.snap"],"repoRoles":{}}`)
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil || rec.Code != http.StatusOK || len(v.Settings.ExcludePaths) != 2 {
		t.Fatalf("put = %d %s %v", rec.Code, rec.Body, err)
	}
	if rec = raw(t, h, http.MethodPut, "/v1/workspaces/acme/noise", `{"excludePaths":["*"]}`); rec.Code != http.StatusBadRequest {
		t.Errorf("a pattern matching everything = %d %s", rec.Code, rec.Body)
	}
	if rec = raw(t, h, http.MethodPut, "/v1/workspaces/acme/noise", `{"repoRoles":{"x":"spec"}}`); rec.Code != http.StatusBadRequest {
		t.Errorf("an unknown repository role = %d %s", rec.Code, rec.Body)
	}
	// ?noise=1 reaches the reads
	rec = raw(t, h, http.MethodGet, "/v1/workspaces/acme/map?noise=1", "")
	var m struct {
		NoiseIncluded bool `json:"noiseIncluded"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil || !m.NoiseIncluded {
		t.Errorf("map?noise=1 = %d %s", rec.Code, rec.Body)
	}
}
