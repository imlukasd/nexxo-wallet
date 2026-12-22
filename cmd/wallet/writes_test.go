// nexxo-fp: 1b9398ad
package main

import (
	"strings"
	"testing"
	"time"
)

// A typing mistake must not leave writes on while the operator believes they are off.
func TestInvalidWritesSetting(t *testing.T) {
	for _, value := range []string{"stop", "Stopped", "on", "0"} {
		t.Run(value, func(t *testing.T) {
			t.Parallel()
			cmd, stderr, _ := startLive(t, map[string]string{"WALLET_WRITES": value})
			timer := time.AfterFunc(3*time.Second, func() { cmd.Process.Kill() })
			defer timer.Stop()
			if cmd.Wait() == nil || !strings.Contains(stderr.String(), `"error":"invalid WALLET_WRITES"`) {
				t.Fatal("expected startup to reject WALLET_WRITES")
			}
		})
	}
}
