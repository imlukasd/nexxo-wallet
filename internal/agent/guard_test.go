// nexxo-fp: 91b75866
package agent

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A fault in one tool must not end the process, which also serves transfers.
func TestGuardSurvivesPanic(t *testing.T) {
	var log bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&log, nil)))
	defer slog.SetDefault(before)

	call := guard(func(context.Context, string, mcp.Request) (mcp.Result, error) { panic("synthetic secret") })
	ctx := context.WithValue(t.Context(), callerKey{}, caller{requestID: "synthetic-id"})
	result, err := call(ctx, "tools/call", nil)
	if result != nil || err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("got %v and %v, want an error without the cause", result, err)
	}
	line := log.String()
	if strings.Count(line, "\n") != 1 || !strings.Contains(line, `"outcome":"panic"`) || !strings.Contains(line, `"request_id":"synthetic-id"`) {
		t.Fatalf("log %q, want one line with the cause and the request ID", line)
	}
	if strings.Contains(line, "secret") {
		t.Fatal("the log repeats the panic")
	}
}
