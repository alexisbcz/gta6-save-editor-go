package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestHelpFlags(t *testing.T) {
	for _, cmd := range []string{"prepare", "info", "missions", "complete", "skip", "rewind", "money", "export", "import"} {
		for _, h := range []string{"-h", "--help", "-help"} {
			var out, errb bytes.Buffer
			env := OS()
			env.Out, env.Err = &out, &errb
			if code := Run(env, []string{cmd, h}); code != 0 {
				t.Errorf("%s %s: exit %d: %s", cmd, h, code, errb.String())
			}
			if !strings.Contains(errb.String(), "Usage of gta6save "+cmd) {
				t.Errorf("%s %s: no usage: %q", cmd, h, errb.String())
			}
		}
	}
}

func TestUnknownFlag(t *testing.T) {
	var out, errb bytes.Buffer
	env := OS()
	env.Out, env.Err = &out, &errb
	if code := Run(env, []string{"money", "x", "--nope"}); code != 1 || !strings.Contains(errb.String(), "unknown flag --nope") {
		t.Errorf("exit %d: %q", code, errb.String())
	}
}
