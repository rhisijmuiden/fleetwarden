package agentproto

import "testing"

func TestAptArgs(t *testing.T) {
	for _, bad := range []string{"-oDPkg::Pre-Invoke::=sh", "-o Dpkg::Pre-Invoke::=x", "-c /tmp/x", "--option=APT::x", "--config-file=/tmp/a",
		"--target-release=a;b", "extra-package"} {
		if _, ok := AptArgs(bad); ok {
			t.Errorf("%q accepted", bad)
		}
	}
	got, ok := AptArgs("--purge  --auto-remove --target-release=trixie-backports")
	if !ok || len(got) != 3 {
		t.Errorf("safe flags: %v %v", got, ok)
	}
}
