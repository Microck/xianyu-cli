package cli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Microck/xianyu-cli/internal/galleton"
	"github.com/Microck/xianyu-cli/internal/output"
)

// TestServiceUnitQuotesEveryPath pins finding 9's service bug: the unit used to
// interpolate paths unquoted, so an executable path with spaces registered a
// unit systemd split into several arguments. Every path and variable now goes
// through one quoting rule.
func TestServiceUnitQuotesEveryPath(t *testing.T) {
	app := unitFixture(t)
	unit, err := app.serviceUnit(filepath.Join(t.TempDir(), "x.service"))
	if err != nil {
		t.Fatal(err)
	}
	// Every line that carries a path or a value is quoted; the bare keywords
	// (Type=simple, Restart=on-failure) are not.
	for _, line := range strings.Split(unit, "\n") {
		for _, prefix := range []string{"ExecStart=", "WorkingDirectory=", "Environment="} {
			if strings.HasPrefix(line, prefix) && !strings.HasPrefix(line, prefix+"\"") {
				t.Errorf("unquoted value: %s", line)
			}
		}
	}
	if !strings.Contains(unit, `Environment="XIANYU_PROFILE=default"`) {
		t.Errorf("the profile is not carried into the unit:\n%s", unit)
	}
}

// TestServiceUnitCarriesNoCredential keeps the boundary: the unit holds a proxy
// URL and never a credential.
func TestServiceUnitCarriesNoCredential(t *testing.T) {
	app := unitFixture(t)
	unit, err := app.serviceUnit(filepath.Join(t.TempDir(), "x.service"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(unit, "password") || strings.Contains(unit, "user:") {
		t.Errorf("the unit holds a credential:\n%s", unit)
	}
}

// unitFixture is the minimal App the unit renderer reads.
func unitFixture(t *testing.T) *App {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	return &App{Profile: "default"}
}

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
