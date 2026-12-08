package llm

import (
	"context"
	"testing"
)

// The settings screen words the CLI state in its own language from ErrorCode.
func TestCheckClaudeCLIErrorCode(t *testing.T) {
	for body, want := range map[string]string{
		`echo '{"loggedIn":false}'`: CLIErrSignedOut,
		`echo 'not json'`:           CLIErrUnreadable,
		`echo '{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"max"}'`: "",
	} {
		st := CheckClaudeCLI(context.Background(), fakeClaude(t, t.TempDir(), body))
		if !st.Installed || st.ErrorCode != want || (want == "") != (st.Error == "") {
			t.Errorf("%s: %+v, want code %q", body, st, want)
		}
	}
}
