package desktop_test

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gechr/prl/internal/desktop"
	"github.com/gechr/prl/internal/desktop/desktoptest"
	xos "github.com/gechr/x/os"
	"github.com/stretchr/testify/require"
)

func TestOpenBrowserWSL(t *testing.T) {
	argsFile, inputFile := desktoptest.FakeWSLCommands(t)
	urls := []string{
		"https://github.com/owner/repo/pull/42",
		"https://github.com/search?q=is%3Apr&text='quoted';$value&unicode=é",
	}
	require.NoError(t, desktop.OpenURL(urls...))
	args, err := os.ReadFile(argsFile)
	require.NoError(t, err)
	const wantArgs = "-NoLogo\x00-NoProfile\x00-NonInteractive\x00-STA\x00-Command\x00" +
		"$ErrorActionPreference = 'Stop'; [Console]::InputEncoding = [System.Text.Encoding]::UTF8; " +
		"Start-Process -FilePath ([Console]::In.ReadToEnd())\x00"
	require.Equal(t, strings.Repeat(wantArgs, len(urls)), string(args))
	input, err := os.ReadFile(inputFile)
	require.NoError(t, err)
	require.Equal(t, strings.Join(urls, ""), string(input))
}

func TestOpenBrowserLinux(t *testing.T) {
	argsFile, _ := desktoptest.FakeWSLCommands(t)
	t.Setenv("WSL_DISTRO_NAME", "")
	const url = "https://github.com/owner/repo/pull/42"
	require.NoError(t, desktop.OpenURL(url))
	args, err := os.ReadFile(argsFile)
	require.NoError(t, err)
	require.Equal(t, url+"\x00", string(args))
}

func TestOpenBrowserNoURLs(t *testing.T) {
	argsFile, _ := desktoptest.FakeWSLCommands(t)
	require.NoError(t, desktop.OpenURL())
	_, err := os.Stat(argsFile)
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestBrowserCommand(t *testing.T) {
	argsFile, _ := desktoptest.FakeWSLCommands(t)
	const url = "https://github.com/search?q=is%3Apr&text='quoted';$value"
	powerShellArgs := []string{
		"-NoLogo",
		"-NoProfile",
		"-NonInteractive",
		"-STA",
		"-Command",
		"$ErrorActionPreference = 'Stop'; [Console]::InputEncoding = [System.Text.Encoding]::UTF8; " +
			"Start-Process -FilePath ([Console]::In.ReadToEnd())",
	}
	for _, tc := range []struct {
		name     string
		platform string
		wsl      bool
		program  string
		args     []string
		stdin    string
	}{
		{
			name: "macOS", platform: xos.PlatformDarwin,
			program: "open", args: []string{url},
		},
		{
			name: "Linux", platform: xos.PlatformLinux,
			program: "xdg-open", args: []string{url},
		},
		{
			name: "Windows", platform: xos.PlatformWindows,
			program: "powershell.exe", args: powerShellArgs, stdin: url,
		},
		{
			name: "WSL", platform: xos.PlatformLinux, wsl: true,
			program: "powershell.exe", args: powerShellArgs, stdin: url,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cmd, err := desktop.BrowserCommand(url, tc.platform, tc.wsl)
			require.NoError(t, err)
			require.NoError(t, cmd.Err)
			require.Equal(t, filepath.Join(os.Getenv("PATH"), tc.program), cmd.Path)
			require.Equal(t, tc.args, cmd.Args[1:])
			if tc.stdin == "" {
				require.Nil(t, cmd.Stdin)
			} else {
				input, readErr := io.ReadAll(cmd.Stdin)
				require.NoError(t, readErr)
				require.Equal(t, tc.stdin, string(input))
			}
			_, err = os.Stat(argsFile)
			require.ErrorIs(t, err, os.ErrNotExist, "building a command must not execute it")
		})
	}
}

func TestBrowserCommandMissingPowerShell(t *testing.T) {
	desktoptest.FakeWSLCommands(t)
	t.Setenv("PATH", t.TempDir())
	cmd, err := desktop.BrowserCommand(
		"https://github.com/owner/repo/pull/42",
		xos.PlatformWindows,
		false,
	)
	require.Nil(t, cmd)
	require.ErrorIs(t, err, exec.ErrNotFound)
	lookupErr := &exec.Error{Name: "powershell.exe", Err: exec.ErrNotFound}
	require.EqualError(
		t,
		err,
		"windows desktop integration requires powershell.exe: "+lookupErr.Error(),
	)
}

func TestCopyToClipboardWSL(t *testing.T) {
	argsFile, inputFile := desktoptest.FakeWSLCommands(t)
	const text = "PR #42: café \u4e16\u754c 🐱\nsecond line\n'\";$value & %PATH%"
	require.NoError(t, desktop.Copy(text))
	args, err := os.ReadFile(argsFile)
	require.NoError(t, err)
	const wantArgs = "-NoLogo\x00-NoProfile\x00-NonInteractive\x00-STA\x00-Command\x00" +
		"$ErrorActionPreference = 'Stop'; [Console]::InputEncoding = [System.Text.Encoding]::UTF8; " +
		"Set-Clipboard -Value ([Console]::In.ReadToEnd())\x00"
	require.Equal(t, wantArgs, string(args))
	input, err := os.ReadFile(inputFile)
	require.NoError(t, err)
	require.Equal(t, text, string(input))
}

func TestDesktopWSLInteropDetection(t *testing.T) {
	_, inputFile := desktoptest.FakeWSLCommands(t)
	t.Setenv("WSL_DISTRO_NAME", "")
	t.Setenv("WSL_INTEROP", "/run/WSL/123_interop")
	require.NoError(t, desktop.Copy("interop-only"))
	input, err := os.ReadFile(inputFile)
	require.NoError(t, err)
	require.Equal(t, "interop-only", string(input))
}

func TestFindDesktopPowerShell(t *testing.T) {
	const fallback = "/mnt/c/Windows/System32/WindowsPowerShell/v1.0/powershell.exe"
	for _, tc := range []struct {
		name      string
		wsl       bool
		available string
		wantCalls []string
	}{
		{"WSL PATH", true, "powershell.exe", []string{"powershell.exe"}},
		{"WSL fallback", true, fallback, []string{"powershell.exe", fallback}},
		{"WSL missing", true, "", []string{"powershell.exe", fallback}},
		{"native PATH", false, "powershell.exe", []string{"powershell.exe"}},
		{"native missing", false, "", []string{"powershell.exe"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			lookPath := func(name string) (string, error) {
				calls = append(calls, name)
				if name == tc.available {
					return name, nil
				}
				return "", exec.ErrNotFound
			}
			path, err := desktop.FindDesktopPowerShell(lookPath, tc.wsl)
			if tc.available == "" {
				require.ErrorIs(t, err, exec.ErrNotFound)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tc.available, path)
			require.Equal(t, tc.wantCalls, calls)
		})
	}
}

func TestDesktopCommandFailures(t *testing.T) {
	desktoptest.FakeWSLCommands(t)
	t.Setenv("PRL_TEST_FAIL", "1")
	for _, tc := range []struct {
		name string
		run  func() error
	}{
		{"open", func() error { return desktop.OpenURL("https://github.com/owner/repo/pull/42") }},
		{"copy", func() error { return desktop.Copy("text") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.run()
			require.EqualError(t, err, fmt.Sprintf("%s: exit status 7: desktop action failed",
				filepath.Join(os.Getenv("PATH"), "powershell.exe")))
		})
	}
}

func TestOpenBrowserStopsAfterFailure(t *testing.T) {
	_, inputFile := desktoptest.FakeWSLCommands(t)
	t.Setenv("PRL_TEST_FAIL", "1")
	const first = "https://github.com/owner/repo/pull/42"
	err := desktop.OpenURL(first, "https://github.com/owner/repo/pull/43")
	var exitErr *exec.ExitError
	require.ErrorAs(t, err, &exitErr)
	require.Equal(t, 7, exitErr.ExitCode())
	input, err := os.ReadFile(inputFile)
	require.NoError(t, err)
	require.Equal(t, first, string(input))
}

func TestRunDesktopCommandSilentFailure(t *testing.T) {
	desktoptest.FakeWSLCommands(t)
	t.Setenv("PRL_TEST_FAIL", "silent")
	cmd, err := desktop.DesktopPowerShellCommand("Set-Clipboard -Value", "text", true)
	require.NoError(t, err)
	err = desktop.RunDesktopCommand(cmd)
	require.EqualError(t, err, cmd.Path+": exit status 7")
	var exitErr *exec.ExitError
	require.ErrorAs(t, err, &exitErr)
	require.Equal(t, 7, exitErr.ExitCode())
}
