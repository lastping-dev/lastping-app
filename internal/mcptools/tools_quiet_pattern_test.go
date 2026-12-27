package mcptools_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/lastping-dev/lastping-app/internal/mcptools"
)

// get_monitor and list_monitors both pass quiet_pattern through the typed
// decode, its message included, and print nothing for a monitor without one.
func TestMonitorReads_CarryTheQuietPattern(t *testing.T) {
	const message = "This monitor went quiet for about 10 hours on 13 of the last 14 days, then reported again."
	const quiet = `{"id":"q-1","name":"n","quiet_pattern":{"pause_s":36000,"days":13,"window_days":14,"limit_s":28800,"message":"` + message + `"}}`
	const plain = `{"id":"q-2","name":"n","quiet_pattern":null}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		body := "[]"
		switch r.URL.Path {
		case "/api/v1/checks/q-1":
			body = quiet
		case "/api/v1/checks/q-2":
			body = plain
		case "/api/v1/checks":
			body = "[" + quiet + "," + plain + "]"
		}
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	call := func(tool string, args map[string]interface{}) string {
		res := callTool(t, newTestServer(t, "https://ping.lastping.dev"), mcptools.NewAPIClient(srv.URL, "k"), tool, args)
		require.False(t, res.IsError, extractText(res))
		return extractText(res)
	}
	for _, text := range []string{call("get_monitor", map[string]interface{}{"id": "q-1"}), call("list_monitors", map[string]interface{}{})} {
		require.Contains(t, text, message)
		require.Contains(t, text, `"pause_s": 36000`)
		require.Contains(t, text, `"limit_s": 28800`)
	}
	require.NotContains(t, call("get_monitor", map[string]interface{}{"id": "q-2"}), "quiet_pattern")
}
