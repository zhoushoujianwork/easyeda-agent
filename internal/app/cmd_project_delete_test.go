package app

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestProjectDeletePreviewAndConfirmation(t *testing.T) {
	cfg, captured, cleanup := newCapturingDaemon(t)
	defer cleanup()
	var out, errOut bytes.Buffer
	c := newProjectCmd(cfg, &out, &errOut)
	c.SetArgs([]string{"delete", "--window", "w1", "--project-uuid", "1234567890abcdef", "--expected-name", "disposable", "--dry-run"})
	if err := c.Execute(); err != nil {
		t.Fatal(err)
	}
	if captured.action != "project.delete_preview" || captured.payload["expectedFriendlyName"] != "disposable" {
		t.Fatal(captured)
	}
	c = newProjectCmd(cfg, &out, &errOut)
	c.SetArgs([]string{"delete", "--window", "w1", "--project-uuid", "1234567890abcdef", "--expected-name", "disposable"})
	if err := c.Execute(); err == nil {
		t.Fatal("unconfirmed deletion accepted")
	}
	if captured.action != "project.delete_preview" {
		t.Fatal("unconfirmed request reached daemon")
	}
}

func TestProjectDeletionRequiresBooleanVerification(t *testing.T) {
	for _, input := range []string{`{}`, `{"result":{"deleted":true}}`, `{"result":{"deleted":"true","verified":true,"partial":false}}`, `{"result":{"deleted":true,"verified":true,"partial":true}}`} {
		if projectDeletionVerified([]byte(input)) {
			t.Fatalf("accepted %s", input)
		}
	}
	if !projectDeletionVerified([]byte(`{"result":{"deleted":true,"verified":true,"partial":false}}`)) {
		t.Fatal("complete verification rejected")
	}
}

func TestProjectDeletionErrorAppendsManualHintOnOfficialFalse(t *testing.T) {
	noopErr := projectDeletionError([]byte(`{"ok":true,"result":{"deleted":null,"verified":false,"partial":true,"officialReturn":false}}`))
	if noopErr == nil || !strings.Contains(noopErr.Error(), "project deletion is unverified or partial; preserve the response and do not retry blindly") {
		t.Fatalf("unexpected base error: %v", noopErr)
	}
	if !strings.Contains(noopErr.Error(), "project list") || !strings.Contains(noopErr.Error(), "工程列表") {
		t.Fatalf("expected manual project-list hint in error, got: %v", noopErr)
	}

	otherErr := projectDeletionError([]byte(`{"ok":true,"result":{"deleted":null,"verified":false,"partial":true,"officialReturn":true}}`))
	if otherErr == nil || otherErr.Error() != "project deletion is unverified or partial; preserve the response and do not retry blindly" {
		t.Fatalf("expected plain base error when officialReturn is not false, got: %v", otherErr)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/health":
			_, _ = w.Write([]byte(`{"service":"easyeda-agent","windows":[{"windowId":"w1"}]}`))
		case "/action":
			_, _ = w.Write([]byte(`{"ok":true,"result":{"deleted":null,"verified":false,"partial":true,"officialReturn":false,"hostVersion":"4.1.128","hostStatus":"unsupported","reason":"HOST_DELETE_PROJECT_NOOP"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	hostPort := strings.TrimPrefix(srv.URL, "http://")
	host, portStr, _ := strings.Cut(hostPort, ":")
	if _, err := strconv.Atoi(portStr); err != nil {
		t.Fatalf("parse test server port: %v", err)
	}
	cfg := &appConfig{host: host, ports: portStr + "-" + portStr}
	var out, errOut bytes.Buffer
	c := newProjectCmd(cfg, &out, &errOut)
	c.SetArgs([]string{"delete", "--window", "w1", "--project-uuid", "1234567890abcdef", "--expected-name", "disposable", "--expected-team", "team", "--yes"})
	err := c.Execute()
	if err == nil {
		t.Fatal("expected fail-closed error when officialReturn is false")
	}
	if !strings.Contains(err.Error(), "project list") || !strings.Contains(err.Error(), "工程列表") {
		t.Fatalf("expected manual project-list hint in CLI error, got: %v", err)
	}
}
