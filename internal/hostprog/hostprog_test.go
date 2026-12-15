package hostprog

import (
	"context"
	"strings"
	"testing"
)

func TestRunEnvAddsToTheEnvironment(t *testing.T) {
	t.Setenv("CONSOLE_PROBE_KEPT", "kept")
	p := Programs{"env": "/usr/bin/env"}
	res, err := p.RunEnv(context.Background(), "", []string{"TERM=dumb"}, "env")
	if err != nil {
		t.Fatal(err)
	}
	out := string(res.Stdout)
	if !strings.Contains(out, "TERM=dumb\n") || !strings.Contains(out, "CONSOLE_PROBE_KEPT=kept\n") {
		t.Errorf("environment was %q", out)
	}
}
