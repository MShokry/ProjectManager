package main

import (
	"bufio"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"runtime"
	"testing"
	"time"
)

func TestMCPCommandExitsOnEOFAndSignal(t *testing.T) {
	const child = "PM_TEST_MCP_COMMAND"
	if os.Getenv(child) == "1" {
		os.Args = []string{"pm", "mcp", "--portfolio"}
		main()
		return
	}
	for _, mode := range []string{"stdin EOF", "signal"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "signal" && runtime.GOOS == "windows" {
				t.Skip("Go does not send console interrupts on Windows")
			}
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestMCPCommandExitsOnEOFAndSignal$")
			cmd.Env = append(os.Environ(), child+"=1", "PM_HOME="+t.TempDir())
			stdin, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			defer stdin.Close()
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer cmd.Process.Kill()
			if _, err := io.WriteString(stdin, "{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"ping\"}\n"); err != nil {
				t.Fatal(err)
			}
			replies := make(chan []byte, 1)
			go func() {
				first, _ := bufio.NewReader(stdout).ReadBytes('\n')
				replies <- first
			}()
			select {
			case reply := <-replies:
				var result struct {
					ID int `json:"id"`
				}
				if err := json.Unmarshal(reply, &result); err != nil || result.ID != 1 {
					t.Fatalf("MCP reply: %s (%v)", reply, err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("MCP did not respond")
			}
			if mode == "signal" {
				err = cmd.Process.Signal(os.Interrupt)
			} else {
				err = stdin.Close()
			}
			if err != nil {
				t.Fatal(err)
			}
			finished := make(chan error, 1)
			go func() { finished <- cmd.Wait() }()
			select {
			case err := <-finished:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("MCP stayed alive")
			}
		})
	}
}
