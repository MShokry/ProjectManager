package server

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestPickFolder(t *testing.T) {
	e := newEnv(t)
	var got struct{ Path string }
	e.srv.PickFolder = func(context.Context, string) (string, error) { return "/a/b", nil }
	if e.want(200, "POST", "/api/pick-folder", "", &got); got.Path != "/a/b" {
		t.Errorf("%+v", got)
	}
	e.srv.PickFolder = func(context.Context, string) (string, error) { return "", errors.New("no dialog") }
	e.want(409, "POST", "/api/pick-folder", "", nil)

	// Only one dialog, and shutdown closes it.
	open := make(chan struct{})
	e.srv.PickFolder = func(ctx context.Context, _ string) (string, error) {
		close(open)
		<-ctx.Done()
		return "", ctx.Err()
	}
	done := make(chan int)
	go func() { code, _, _ := e.do("POST", "/api/pick-folder", ""); done <- code }()
	<-open
	e.want(409, "POST", "/api/pick-folder", "", nil)
	e.srv.Stop()
	if code := <-done; code != 200 {
		t.Errorf("after shutdown: %d", code)
	}
}

func TestVaultOpen(t *testing.T) {
	e := newEnv(t)
	p := e.newProject("Vault")
	path := fmt.Sprintf("/api/projects/%d/vault/open", p.ID)
	var opened []string
	e.srv.Open = func(s string) error { opened = append(opened, s); return nil }
	e.want(200, "POST", path, `{"with":"folder"}`, nil)
	e.want(200, "POST", path, `{"with":"obsidian"}`, nil)
	e.want(400, "POST", path, `{"with":"/etc"}`, nil)
	if len(opened) != 2 || opened[0] != filepath.Join(p.RootDir, "vault") || !strings.HasPrefix(opened[1], "obsidian://open?path=") {
		t.Errorf("%q", opened)
	}
	e.srv.Open = func(string) error { return errors.New("x") }
	e.want(409, "POST", path, `{"with":"obsidian"}`, nil)
}
