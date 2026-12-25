package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"projectmanager/internal/filelock"
)

// Instance is what <home>/server.json holds about a running server.
type Instance struct {
	Port  int    `json:"port"`
	PID   int    `json:"pid"`
	Token string `json:"token"`
}

// URL opens the dashboard with its token.
func (i Instance) URL() string {
	return "http://127.0.0.1:" + strconv.Itoa(i.Port) + "/?t=" + i.Token
}

func instanceFile(home string) string { return filepath.Join(home, "server.json") }

func readInstance(home string) (Instance, error) {
	var i Instance
	b, err := os.ReadFile(instanceFile(home))
	if err != nil {
		return i, err
	}
	return i, json.Unmarshal(b, &i)
}

// alive asks the server at the recorded port whether it knows the token.
func alive(ctx context.Context, i Instance) bool {
	req, err := http.NewRequestWithContext(ctx, "GET", "http://127.0.0.1:"+strconv.Itoa(i.Port)+"/api/settings", nil)
	if err != nil {
		return false
	}
	req.AddCookie(&http.Cookie{Name: "pm_" + strconv.Itoa(i.Port), Value: i.Token})
	client := &http.Client{
		Timeout:       3 * time.Second,
		Transport:     &http.Transport{DisableKeepAlives: true},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	res, err := client.Do(req)
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode == 200
}

// Running returns the server that already serves this data folder.
func Running(home string) (Instance, bool) {
	return running(context.Background(), home)
}

func running(ctx context.Context, home string) (Instance, bool) {
	i, err := readInstance(home)
	if err != nil || i.Port <= 0 || !alive(ctx, i) {
		return Instance{}, false
	}
	return i, true
}

// AcquireInstance locks the data folder before any server state is opened.
func AcquireInstance(home string) (*os.File, error) {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(home, "server.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	locked, err := filelock.Try(f)
	if err != nil || !locked {
		f.Close()
		return nil, err
	}
	return f, nil
}

// WaitInstance allows a server that holds the lock time to publish its record.
// It can also take over when the lock holder exits during startup.
func WaitInstance(ctx context.Context, home string) (*os.File, Instance, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for {
		f, err := AcquireInstance(home)
		if err != nil || f != nil {
			return f, Instance{}, err
		}
		if i, ok := running(ctx, home); ok {
			return nil, i, nil
		}
		select {
		case <-ctx.Done():
			return nil, Instance{}, fmt.Errorf("another PM server holds the data folder lock: %w", ctx.Err())
		case <-time.After(100 * time.Millisecond):
		}
	}
}

// PublishInstance replaces any stale record while lock is held.
func PublishInstance(lock *os.File, me Instance) error {
	home := filepath.Dir(lock.Name())
	b, err := json.Marshal(me)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(home, ".server-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(b)
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), instanceFile(home))
}

// ReleaseInstance clears the record before unlocking.
func ReleaseInstance(lock *os.File) {
	_ = os.Remove(instanceFile(filepath.Dir(lock.Name())))
	_ = lock.Close()
}
