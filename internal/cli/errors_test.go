package cli

import (
	"strings"
	"testing"

	galleton "github.com/Microck/galleton/client"

	"github.com/Microck/xianyu-cli/internal/output"
)

func TestEngineLoginAdvice(t *testing.T) {
	for _, code := range []string{"renewal_uncertain", "reauth_required", "configuration_error", "unauthorized"} {
		err := managedError(&galleton.Error{Status: 401, Code: code})
		env := output.Classify(err, "test", "auth refresh")
		login := strings.Contains(env.Message+strings.Join(env.SuggestedCommands, " "), "auth login")
		if env.Reason == "" || login != (code == "reauth_required") {
			t.Errorf("%s: %+v", code, env)
		}
	}
}
