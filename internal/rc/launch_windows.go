package rc

import (
	"os"
	"slices"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

func launchWindows(p Plan) error {
	exe, err := windows.UTF16PtrFromString(p.executable)
	if err != nil {
		return err
	}
	command, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{p.executable}, p.args...)))
	if err != nil {
		return err
	}
	dir, err := windows.UTF16PtrFromString(p.Folder)
	if err != nil {
		return err
	}
	env := slices.DeleteFunc(os.Environ(), func(entry string) bool {
		key, _, _ := strings.Cut(entry, "=")
		return strings.EqualFold(key, "PM_HOME")
	})
	env = append(env, "PM_HOME="+p.home)
	slices.SortFunc(env, func(a, b string) int {
		return strings.Compare(strings.ToUpper(a), strings.ToUpper(b))
	})
	block := utf16.Encode([]rune(strings.Join(env, "\x00") + "\x00\x00"))
	// Let the new console supply stdin and stdout. Passing inherited handles
	// here would send the interactive CLI to the server's pipes or NUL.
	start := windows.StartupInfo{}
	start.Cb = uint32(unsafe.Sizeof(start))
	var child windows.ProcessInformation
	if err := windows.CreateProcess(exe, command, nil, nil, false,
		windows.CREATE_NEW_CONSOLE|windows.CREATE_UNICODE_ENVIRONMENT, &block[0], dir, &start, &child); err != nil {
		return err
	}
	_ = windows.CloseHandle(child.Thread)
	return windows.CloseHandle(child.Process)
}
