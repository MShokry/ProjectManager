package server

import (
	"strings"
	"testing"

	"projectmanager/internal/update"
)

func TestUpdateSettingsAndDismiss(t *testing.T) {
	e := newEnv(t)
	var status updateStatus
	e.want(200, "GET", "/api/update", "", &status)
	if status.Enabled || !status.Automatic || status.Version != "test" {
		t.Fatal(status)
	}
	code, b, _ := e.do("POST", "/api/update/check", "")
	if code != 502 || !strings.Contains(string(b), "updates are not set up") {
		t.Fatal(string(b))
	}
	e.want(400, "PUT", "/api/settings", `{"update_check":"never"}`, nil)
	e.want(200, "PUT", "/api/settings", `{"update_check":"off"}`, nil)
	e.srv.offer = &update.Offer{Version: "0.2.0"}
	e.want(409, "POST", "/api/update/dismiss", `{"version":"0.3.0"}`, nil)
	e.want(204, "POST", "/api/update/dismiss", `{"version":"0.2.0"}`, nil)
	e.want(200, "GET", "/api/update", "", &status)
	if status.Automatic || !status.Dismissed || status.Available != nil {
		t.Fatal(status)
	}
	e.srv.offer = &update.Offer{Version: "0.3.0"}
	e.want(200, "GET", "/api/update", "", &status)
	if status.Dismissed || status.Available.Version != "0.3.0" {
		t.Fatal(status)
	}
}

func TestUpdateBusyWhileReading(t *testing.T) {
	e := newEnv(t)
	e.ing.busy = true
	code, b, _ := e.do("POST", "/api/update/apply", `{"version":"0.2.0"}`)
	if code != 409 || !strings.Contains(string(b), "documents to finish") {
		t.Fatal(string(b))
	}
}
