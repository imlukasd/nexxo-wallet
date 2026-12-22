// nexxo-fp: f7223f9a
package main

import (
	"strings"
	"testing"
	"time"
)

// Every password published in compose.yaml is public, not only the app's.
func TestLiveRejectsPublishedPasswords(t *testing.T) {
	for _, password := range []string{"local-demo-app", "local-demo-migrator", "local-demo-superuser"} {
		t.Run(password, func(t *testing.T) {
			t.Parallel()
			cmd, stderr, _ := startLive(t, map[string]string{"PGPASSWORD": password})
			timer := time.AfterFunc(3*time.Second, func() { cmd.Process.Kill() })
			defer timer.Stop()
			if cmd.Wait() == nil || !strings.Contains(stderr.String(), `"error":"live mode needs its own database password"`) {
				t.Fatal("expected the published password to be refused")
			}
		})
	}
}
