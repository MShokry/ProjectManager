// Package desktop opens the system's own folder dialog, folders and Obsidian.
package desktop

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// ErrUnsupported means that this system has no dialog we know of.
var ErrUnsupported = errors.New("choosing a folder is supported on macOS and Windows only; type the path")

const macScript = `on run argv
	activate
	try
		return POSIX path of (choose folder with prompt (item 1 of argv))
	on error number -128
		return ""
	end try
end run`

// The title comes from the environment, so it is never parsed as code. The
// hidden topmost owner keeps the dialog in front of the browser.
const windowsScript = `$ErrorActionPreference = 'Stop'
[Console]::OutputEncoding = New-Object System.Text.UTF8Encoding($false)
Add-Type -AssemblyName System.Windows.Forms
$owner = New-Object System.Windows.Forms.Form
$owner.TopMost = $true
$owner.ShowInTaskbar = $false
$dialog = New-Object System.Windows.Forms.FolderBrowserDialog
$dialog.Description = $env:PM_DIALOG_TITLE
if ($dialog.ShowDialog($owner) -eq [System.Windows.Forms.DialogResult]::OK) { [Console]::Write($dialog.SelectedPath) }`

// PickFolder shows the dialog and returns the folder, or "" if the user
// cancelled. Ending ctx closes the dialog.
func PickFolder(ctx context.Context, title string) (string, error) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.CommandContext(ctx, "/usr/bin/osascript", "-e", macScript, title)
	case "windows":
		cmd = exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-STA", "-Command", windowsScript)
		cmd.Env = append(cmd.Environ(), "PM_DIALOG_TITLE="+title)
		hide(cmd)
	default:
		return "", ErrUnsupported
	}
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", fmt.Errorf("the folder dialog did not open: %w", err)
	}
	return cleanPath(string(out)), nil
}

func cleanPath(s string) string {
	s = strings.TrimRight(s, "\r\n")
	if s == "" {
		return ""
	}
	return filepath.Clean(s)
}

// ObsidianURL opens the vault that contains file. Obsidian must know the vault.
func ObsidianURL(file string) string {
	return "obsidian://open?path=" + strings.ReplaceAll(url.QueryEscape(file), "+", "%20")
}

// Open shows a folder, or passes a URL to the program registered for it.
func Open(target string) error {
	switch runtime.GOOS {
	case "darwin":
		if out, err := exec.Command("/usr/bin/open", target).CombinedOutput(); err != nil {
			return fmt.Errorf("%s", strings.TrimSpace(string(out)))
		}
		return nil
	case "windows":
		return exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", target).Run()
	default:
		return exec.Command("xdg-open", target).Run()
	}
}
