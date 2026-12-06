package main

import (
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"getsteep.dev/steep/reel"
	"github.com/gechr/primer/key"
	"github.com/gechr/prl/internal/constant"
	"github.com/gechr/prl/internal/github"
	xos "github.com/gechr/x/os"
	"github.com/gechr/x/shell"
	"github.com/gechr/x/terminal/emulator"
	"github.com/stretchr/testify/require"
)

// herdrEnvVar marks a Herdr pane for emulator detection.
const herdrEnvVar = "HERDR_ENV"

func TestCurrentAIReviewLauncherHerdr(t *testing.T) {
	t.Setenv("WSL_DISTRO_NAME", "")
	t.Setenv("WT_SESSION", "")
	if _, err := exec.LookPath("herdr"); err != nil {
		t.Skip("herdr not in PATH")
	}

	t.Run("herdr session wins over the host emulator", func(t *testing.T) {
		t.Setenv(herdrEnvVar, "1")
		t.Setenv("KITTY_WINDOW_ID", "1")
		t.Setenv("TERM_PROGRAM", "ghostty")
		require.Equal(t, aiReviewLauncherHerdr, currentAIReviewLauncher())
	})

	t.Run("unset herdr env falls through", func(t *testing.T) {
		t.Setenv(herdrEnvVar, "")
		t.Setenv("KITTY_WINDOW_ID", "")
		t.Setenv("TERM_PROGRAM", "Apple_Terminal")
		require.Equal(t, aiReviewLauncherNone, currentAIReviewLauncher())
	})
}

func TestCurrentAIReviewLauncher(t *testing.T) {
	t.Setenv(herdrEnvVar, "")
	t.Setenv("WSL_DISTRO_NAME", "")
	t.Setenv("WT_SESSION", "")

	if !xos.IsDarwin() {
		t.Run("non-darwin always returns none", func(t *testing.T) {
			t.Setenv("KITTY_WINDOW_ID", "1")
			t.Setenv("TERM_PROGRAM", "ghostty")
			require.Equal(t, aiReviewLauncherNone, currentAIReviewLauncher())
		})
		return
	}

	t.Run("kitty via KITTY_WINDOW_ID", func(t *testing.T) {
		if _, err := exec.LookPath("kitty"); err != nil {
			t.Skip("kitty not in PATH")
		}
		t.Setenv("KITTY_WINDOW_ID", "1")
		t.Setenv("TERM_PROGRAM", "")
		require.Equal(t, aiReviewLauncherKitty, currentAIReviewLauncher())
	})
	t.Run("kitty takes precedence over TERM_PROGRAM", func(t *testing.T) {
		if _, err := exec.LookPath("kitty"); err != nil {
			t.Skip("kitty not in PATH")
		}
		t.Setenv("KITTY_WINDOW_ID", "2")
		t.Setenv("TERM_PROGRAM", "ghostty")
		require.Equal(t, aiReviewLauncherKitty, currentAIReviewLauncher())
	})

	t.Setenv("KITTY_WINDOW_ID", "") // ensure kitty not detected for remaining cases
	t.Setenv("TERM_PROGRAM", "ghostty")
	require.Equal(t, aiReviewLauncherGhostty, currentAIReviewLauncher())

	t.Setenv("TERM_PROGRAM", "iTerm.app")
	require.Equal(t, aiReviewLauncherITerm2, currentAIReviewLauncher())

	t.Setenv("TERM_PROGRAM", "Apple_Terminal")
	require.Equal(t, aiReviewLauncherNone, currentAIReviewLauncher())
}

func TestCurrentAIReviewLauncherWSL(t *testing.T) {
	if !xos.IsLinux() {
		t.Skip("WSL detection requires Linux")
	}

	binDir := t.TempDir()
	t.Setenv("PATH", binDir)
	t.Setenv(herdrEnvVar, "")
	t.Setenv("TERM_PROGRAM", "")
	t.Setenv("KITTY_WINDOW_ID", "")
	t.Setenv("WSL_DISTRO_NAME", "Ubuntu")
	t.Setenv("WT_SESSION", "test-session")

	t.Run("detection does not require Windows executables on PATH", func(t *testing.T) {
		require.Equal(t, aiReviewLauncherWindowsTerminal, currentAIReviewLauncher())
	})
	t.Run("WSL without Windows Terminal", func(t *testing.T) {
		t.Setenv("WT_SESSION", "")
		require.Equal(t, aiReviewLauncherNone, currentAIReviewLauncher())
	})
	t.Run("Windows Terminal without WSL", func(t *testing.T) {
		t.Setenv("WSL_DISTRO_NAME", "")
		require.Equal(t, aiReviewLauncherNone, currentAIReviewLauncher())
	})
	t.Run("Herdr takes precedence", func(t *testing.T) {
		require.NoError(
			t,
			os.WriteFile(filepath.Join(binDir, "herdr"), []byte("#!/bin/sh\nexit 0\n"), 0o700),
		)
		t.Setenv(herdrEnvVar, "1")
		require.Equal(t, aiReviewLauncherHerdr, currentAIReviewLauncher())
	})
}

func TestCurrentAIReviewLauncherRex(t *testing.T) {
	binDir := t.TempDir()
	t.Setenv("PATH", binDir)
	t.Setenv(herdrEnvVar, "")
	t.Setenv("KITTY_WINDOW_ID", "")
	t.Setenv("WSL_DISTRO_NAME", "")
	t.Setenv("WT_SESSION", "")
	t.Setenv("TERM_PROGRAM", emulator.Rex)

	t.Run("rex missing from PATH falls through", func(t *testing.T) {
		require.NotEqual(t, aiReviewLauncherRex, currentAIReviewLauncher())
	})

	for _, name := range []string{"rex", "herdr"} {
		require.NoError(
			t,
			os.WriteFile(filepath.Join(binDir, name), []byte("#!/bin/sh\nexit 0\n"), 0o700),
		)
	}
	t.Run("rex terminal", func(t *testing.T) {
		require.Equal(t, aiReviewLauncherRex, currentAIReviewLauncher())
	})
	t.Run("rex takes precedence over Windows Terminal", func(t *testing.T) {
		t.Setenv("WSL_DISTRO_NAME", "Ubuntu")
		t.Setenv("WT_SESSION", "test-session")
		require.Equal(t, aiReviewLauncherRex, currentAIReviewLauncher())
	})
	t.Run("Herdr takes precedence", func(t *testing.T) {
		t.Setenv(herdrEnvVar, "1")
		require.Equal(t, aiReviewLauncherHerdr, currentAIReviewLauncher())
	})
}

func TestLaunchAIReviewRex(t *testing.T) {
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "args")
	require.NoError(t, os.WriteFile(filepath.Join(binDir, "rex"), []byte(`#!/bin/sh
printf '%s\000' "$@" > "$PRL_TEST_ARGS"
if [ "$PRL_TEST_FAIL" = 1 ]; then
  echo 'session not found' >&2
  exit 3
fi
`), 0o700))
	t.Setenv("PATH", binDir)
	t.Setenv("PRL_TEST_ARGS", argsFile)
	t.Setenv("PRL_TEST_FAIL", "")
	t.Setenv(herdrEnvVar, "")
	t.Setenv("TERM_PROGRAM", emulator.Rex)

	t.Run("passes the launch file to a new tab", func(t *testing.T) {
		tempDir := t.TempDir()
		t.Setenv("TMPDIR", tempDir)
		require.NoError(t, launchAIReview(
			testReviewPullRequest(),
			"test prompt",
			nil,
			reviewLaunch{provider: reviewProviderCodex},
		))
		data, err := os.ReadFile(argsFile)
		require.NoError(t, err)
		args := strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00")
		require.Len(t, args, 10)
		require.Equal(t, []string{
			"window", "new", "repo#42", "--interactive", "--",
			"/bin/sh", "-c", rexReviewShellScript, "sh",
		}, args[:9])
		require.Equal(t, tempDir, filepath.Dir(args[9]))
		require.FileExists(t, args[9])
	})
	t.Run("leading hyphen title falls back to the owner", func(t *testing.T) {
		t.Setenv("TMPDIR", t.TempDir())
		pr := testReviewPullRequest()
		pr.Repository.Name, pr.Repository.NameWithOwner = "-repo", "owner/-repo"
		require.NoError(t, launchAIReview(
			pr, "test prompt", nil, reviewLaunch{provider: reviewProviderCodex},
		))
		data, err := os.ReadFile(argsFile)
		require.NoError(t, err)
		require.Equal(t, "owner/-repo#42", strings.Split(string(data), "\x00")[2])
	})
	t.Run("failure reports output and removes temp files", func(t *testing.T) {
		tempDir := t.TempDir()
		t.Setenv("TMPDIR", tempDir)
		t.Setenv("PRL_TEST_FAIL", "1")
		err := launchAIReview(
			testReviewPullRequest(),
			"test prompt",
			nil,
			reviewLaunch{provider: reviewProviderCodex},
		)
		require.EqualError(t, err, "rex window new: exit status 3: session not found")
		files, err := os.ReadDir(tempDir)
		require.NoError(t, err)
		require.Empty(t, files)
	})
}

func TestRexReviewShellScriptStartsLoginShellAfterReview(t *testing.T) {
	launchFile := filepath.Join(t.TempDir(), "review launch.sh")
	require.NoError(
		t,
		os.WriteFile(launchFile, []byte("echo review ran\nexit 3\n"), 0o600),
	)
	t.Setenv("SHELL", "/bin/echo")
	output, err := exec.CommandContext(
		t.Context(), "/bin/sh", "-c", rexReviewShellScript, "sh", launchFile,
	).Output()
	require.NoError(t, err)
	require.Equal(t, "review ran\n-l\n", string(output))
}

func TestLaunchAIReviewWindowsTerminal(t *testing.T) {
	binDir := t.TempDir()
	argsFile := filepath.Join(t.TempDir(), "args")
	require.NoError(t, os.WriteFile(filepath.Join(binDir, "cmd.exe"), []byte(`#!/bin/sh
printf '%s\000' "$@" > "$PRL_TEST_ARGS"
if [ "$PRL_TEST_FAIL" = 1 ]; then
  echo 'wt.exe unavailable' >&2
  exit 7
fi
`), 0o700))
	t.Setenv("PATH", binDir)
	t.Setenv("PRL_TEST_ARGS", argsFile)
	t.Setenv("PRL_TEST_FAIL", "")
	t.Setenv("WSL_DISTRO_NAME", "Ubuntu Dev")
	currentUser, err := user.Current()
	require.NoError(t, err)

	t.Run("direct wt without cmd", func(t *testing.T) {
		directDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(directDir, "wt.exe"), []byte(`#!/bin/sh
printf '%s\000' "$@" > "$PRL_TEST_ARGS"
`), 0o700))
		t.Setenv("PATH", directDir)
		err := launchAIReviewWindowsTerminal(t.Context(), "/tmp/review files/launch.sh", "repo#42")
		require.NoError(t, err)
		data, err := os.ReadFile(argsFile)
		require.NoError(t, err)
		require.Equal(t, []string{
			"--window", "0", "new-tab", "--title", "repo#42",
			"wsl.exe", "--distribution", "Ubuntu Dev", "--user", currentUser.Username,
			"--exec", "/bin/sh", "/tmp/review files/launch.sh",
		}, strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00"))
	})
	t.Run("unexecutable wt alias falls back to cmd", func(t *testing.T) {
		aliasDir := t.TempDir()
		require.NoError(
			t,
			os.WriteFile(filepath.Join(aliasDir, "wt.exe"), []byte("not an executable"), 0o700),
		)
		t.Setenv("PATH", aliasDir+string(os.PathListSeparator)+binDir)
		require.NoError(t, launchAIReviewWindowsTerminal(t.Context(), "/tmp/launch.sh", "repo#42"))
		data, err := os.ReadFile(argsFile)
		require.NoError(t, err)
		require.True(t, strings.HasPrefix(string(data), "/d\x00/v:off\x00/c\x00wt.exe\x00"))
	})
	t.Run("direct wt preserves cmd metacharacters as literal arguments", func(t *testing.T) {
		directDir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(directDir, "wt.exe"), []byte(`#!/bin/sh
printf '%s\000' "$@" > "$PRL_TEST_ARGS"
`), 0o700))
		t.Setenv("PATH", directDir)
		const launchFile = `/tmp/review & (draft) %TEMP% ^|<>"!.sh`
		err := launchAIReviewWindowsTerminal(t.Context(), launchFile, "repo#42")
		require.NoError(t, err)
		data, err := os.ReadFile(argsFile)
		require.NoError(t, err)
		args := strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00")
		require.Equal(t, launchFile, args[len(args)-1])

		for _, separator := range []string{";", "\r", "\n", "\x00"} {
			t.Run(fmt.Sprintf("reject separator %q", separator), func(t *testing.T) {
				captureFile := filepath.Join(t.TempDir(), "args")
				t.Setenv("PRL_TEST_ARGS", captureFile)
				path := "/tmp/review" + separator + ".sh"
				err := launchAIReviewWindowsTerminal(t.Context(), path, "repo#42")
				require.EqualError(
					t,
					err,
					fmt.Sprintf(
						"windows terminal: unsupported command character in argument %q",
						path,
					),
				)
				require.NoFileExists(t, captureFile)
			})
		}
	})
	t.Run("wt failure does not launch a duplicate through cmd", func(t *testing.T) {
		directDir := t.TempDir()
		require.NoError(
			t,
			os.WriteFile(
				filepath.Join(directDir, "wt.exe"),
				[]byte("#!/bin/sh\necho 'direct failure' >&2\nexit 8\n"),
				0o700,
			),
		)
		t.Setenv("PATH", directDir+string(os.PathListSeparator)+binDir)
		captureFile := filepath.Join(t.TempDir(), "args")
		t.Setenv("PRL_TEST_ARGS", captureFile)
		err := launchAIReviewWindowsTerminal(t.Context(), "/tmp/launch.sh", "repo#42")
		require.EqualError(t, err, "windows terminal: exit status 8: direct failure")
		require.NoFileExists(t, captureFile)
	})

	t.Run("same distro and user with Linux script path", func(t *testing.T) {
		err := launchAIReviewWindowsTerminal(t.Context(), "/tmp/review files/launch.sh", "repo#42")
		require.NoError(t, err)
		data, err := os.ReadFile(argsFile)
		require.NoError(t, err)
		require.Equal(t, []string{
			"/d", "/v:off", "/c", "wt.exe", "--window", "0", "new-tab", "--title", "repo#42",
			"wsl.exe", "--distribution", "Ubuntu Dev", "--user", currentUser.Username,
			"--exec", "/bin/sh", "/tmp/review files/launch.sh",
		}, strings.Split(strings.TrimSuffix(string(data), "\x00"), "\x00"))
	})
	t.Run("launcher failure reports stderr", func(t *testing.T) {
		t.Setenv("PRL_TEST_FAIL", "1")
		err := launchAIReviewWindowsTerminal(t.Context(), "/tmp/launch.sh", "repo#42")
		require.EqualError(t, err, "windows terminal: exit status 7: wt.exe unavailable")
	})
	t.Run("reject Windows command expansion", func(t *testing.T) {
		values := []string{
			"a&b", "a|b", "a<b", "a>b", "a^b", "a;b", "a(b", "a)b",
			`a"b`, "%TEMP%", "a\nb", "a\rb", "a\x00b",
		}
		for _, value := range values {
			t.Run(fmt.Sprintf("%q", value), func(t *testing.T) {
				captureFile := filepath.Join(t.TempDir(), "args")
				t.Setenv("PRL_TEST_ARGS", captureFile)
				t.Cleanup(func() { require.NoFileExists(t, captureFile) })
				require.EqualError(
					t,
					launchAIReviewWindowsTerminal(t.Context(), "/tmp/"+value, "repo#42"),
					fmt.Sprintf(
						"windows terminal: unsupported command character in argument %q",
						"/tmp/"+value,
					),
				)
				require.EqualError(
					t,
					launchAIReviewWindowsTerminal(t.Context(), "/tmp/launch.sh", value),
					fmt.Sprintf(
						"windows terminal: unsupported command character in argument %q",
						value,
					),
				)
				if strings.ContainsRune(value, '\x00') {
					return // Environment variables cannot contain NUL.
				}
				t.Setenv("WSL_DISTRO_NAME", value)
				require.EqualError(
					t,
					launchAIReviewWindowsTerminal(t.Context(), "/tmp/launch.sh", "repo#42"),
					fmt.Sprintf(
						"windows terminal: unsupported command character in argument %q",
						value,
					),
				)
			})
		}
	})
}

func TestFindWSLCommandInterpreter(t *testing.T) {
	for _, tt := range []struct {
		name      string
		available string
		wantCalls []string
	}{
		{
			name: "PATH takes precedence", available: "cmd.exe",
			wantCalls: []string{"cmd.exe"},
		},
		{
			name: "default Windows mount without PATH", available: "/mnt/c/Windows/System32/cmd.exe",
			wantCalls: []string{"cmd.exe", "/mnt/c/Windows/System32/cmd.exe"},
		},
		{
			name:      "neither available",
			wantCalls: []string{"cmd.exe", "/mnt/c/Windows/System32/cmd.exe"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := []string{}
			interpreter, err := findWSLCommandInterpreter(func(name string) (string, error) {
				calls = append(calls, name)
				if name == tt.available {
					return name, nil
				}
				return "", exec.ErrNotFound
			})
			if tt.available == "" {
				require.ErrorIs(t, err, exec.ErrNotFound)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, tt.available, interpreter)
			require.Equal(t, tt.wantCalls, calls)
		})
	}
}

func TestBuildWSLReviewCommand(t *testing.T) {
	shellPath := filepath.Join(t.TempDir(), "login shell")
	require.NoError(t, os.WriteFile(shellPath, []byte(`#!/bin/sh
test "$1" = -ilc || exit 12
export PRL_TEST_LOGIN=loaded
exec /bin/sh -c "$2"
`), 0o700))
	t.Setenv(shell.EnvShell, shellPath)
	t.Setenv("PRL_TEST_LOGIN", "")
	// Exercise nested quoting with spaces, quotes, metacharacters, and newlines.
	want := "it's a \"review\"; $HOME & %PATH%\nsecond line"
	command := `test "$PRL_TEST_LOGIN" = loaded && printf '%s' ` + shell.Quote(want)
	output, err := exec.CommandContext(t.Context(), "/bin/sh", "-c", buildWSLReviewCommand(command)).
		CombinedOutput()
	require.NoError(t, err, "%s", output)
	require.Equal(t, want, string(output))

	t.Run("shell fallback", func(t *testing.T) {
		t.Setenv(shell.EnvShell, "")
		require.Equal(
			t,
			"/bin/sh -ilc "+shell.Quote("/bin/sh -c "+shell.Quote("true")),
			buildWSLReviewCommand("true"),
		)
	})
}

func TestLaunchAIReviewWSLCleansFilesOnFailure(t *testing.T) {
	if !xos.IsLinux() {
		t.Skip("WSL detection requires Linux")
	}
	binDir := t.TempDir()
	require.NoError(
		t,
		os.WriteFile(filepath.Join(binDir, "cmd.exe"), []byte("#!/bin/sh\nexit 7\n"), 0o700),
	)
	t.Setenv("PATH", binDir)
	t.Setenv(herdrEnvVar, "")
	t.Setenv("WSL_DISTRO_NAME", "Ubuntu")
	t.Setenv("WT_SESSION", "test-session")
	tempDir := t.TempDir()
	t.Setenv("TMPDIR", tempDir)

	err := launchAIReview(
		testReviewPullRequest(),
		"test prompt",
		nil,
		reviewLaunch{provider: reviewProviderCodex},
	)
	require.EqualError(t, err, "windows terminal: exit status 7: ")
	files, err := os.ReadDir(tempDir)
	require.NoError(t, err)
	require.Empty(t, files)
}

func TestBuildAIReviewAppleScriptGhosttyUsesNewTab(t *testing.T) {
	script, err := buildAIReviewAppleScript(aiReviewLauncherGhostty)

	require.NoError(t, err)
	require.Equal(t, `on run argv
	set shellCmd to item 1 of argv
	tell application "Ghostty"
	tell application "System Events" to tell process "Ghostty" to set frontmost to true
	set cfg to new surface configuration
	set initial input of cfg to shellCmd
	new tab in front window with configuration cfg
	end tell
end run`, script)
}

func TestBuildAIReviewAppleScriptITerm2UsesNewTab(t *testing.T) {
	script, err := buildAIReviewAppleScript(aiReviewLauncherITerm2)

	require.NoError(t, err)
	require.Equal(t, `on run argv
	set shellCmd to item 1 of argv
	tell application "iTerm2"
	activate
	tell current window
		set newTab to (create tab with default profile)
		tell current session of newTab
			write text " " & shellCmd
		end tell
	end tell
	end tell
end run`, script)
}

func TestReviewMergedPR(t *testing.T) {
	bin := t.TempDir()
	require.NoError(
		t,
		os.WriteFile(filepath.Join(bin, "herdr"), []byte("#!/bin/sh\nexit 0\n"), 0o700),
	)
	t.Setenv("PATH", bin)
	t.Setenv(herdrEnvVar, "1")
	pr := testReviewPullRequest()
	pr.State = "MERGED"
	for view, hints := range map[tuiView]func(tuiModel) []key.Hint{
		tuiViewList: tuiModel.listHelpPairs, tuiViewDetail: tuiModel.detailHelpPairs, tuiViewDiff: tuiModel.diffHelpPairs,
	} {
		m := actionViewTestModel(view, pr)
		m.cli.State = constant.ValueAll
		require.Contains(t, hints(m), key.Hint{Key: tuiKeybindReview, Desc: tuiHelpReview})
		m, _ = pressKey(t, m, tuiKeybindReview)
		require.Equal(t, tuiActionReview, m.confirmAction, "view %v", view)
		require.Equal(t, pr.URL, m.confirmReviewPR.URL)
	}
	m := actionViewTestModel(tuiViewList, pr)
	m.cli.State = constant.ValueAll
	m, _ = pressKey(t, m, tuiKeybindReviewNoConfirm)
	require.Equal(t, 1, m.actionsInFlight)
}

func TestBuildAIReviewAppleScriptUnsupported(t *testing.T) {
	_, err := buildAIReviewAppleScript(aiReviewLauncherNone)

	require.EqualError(t, err, `unsupported terminal ""`)
}

func TestReviewDialogDefaults(t *testing.T) {
	for _, provider := range []reviewProvider{defaultReviewProvider, reviewProviderGemini} {
		t.Run(string(provider), func(t *testing.T) {
			pr := testReviewPullRequest()
			m := listTUIModel(pr)
			m.width, m.height = 120, 40
			if provider == reviewProviderGemini {
				m.cfg.TUI.Review.Default = TUIReviewDefaultConfig{
					Provider: string(provider), Model: geminiReviewModel31Pro,
				}
			}
			m = m.prepareAIReviewConfirm(pr, 0)
			require.NotNil(t, m.confirmCmdFn)
			require.Equal(t, reviewPrompt(pr, m.cfg, provider), m.confirmInputValue)
			m.syncConfirmDialog()
			h := newTUIHarness(t, m)
			model := configuredReviewModel(m.cfg, provider)
			rows := []struct{ label, value string }{
				{"Provider", string(provider)},
				{"Model", model},
				{"Effort", configuredReviewEffort(m.cfg, provider, model)},
				{"YOLO", "no"},
			}
			title := h.Locate(reel.Contains("Launch AI review for " + pr.Ref() + "?"))
			lastY := title.Y
			for _, row := range rows {
				want := regexp.QuoteMeta(row.label) + " +❮ " + regexp.QuoteMeta(row.value) + " ❯"
				at := h.Locate(reel.Matches(regexp.MustCompile(want)))
				require.Greater(t, at.Y, lastY)
				lastY = at.Y
			}
			require.Greater(t, h.Locate(reel.Contains("Prompt (optional)")).Y, lastY)
			h.Key("tab").Key("tab").Key("tab").KeyRight().Wait("❮ yes ❯")
			h.KeyLeft().Wait("❮ no ❯")
		})
	}
}

func TestClaudeReviewDefaultsUseOpusHighAndIncludeFable(t *testing.T) {
	require.Equal(
		t,
		[]filterChoice{
			{label: claudeReviewModelSonnet, value: claudeReviewModelSonnet},
			{label: claudeReviewModelOpus, value: claudeReviewModelOpus},
			{label: claudeReviewModelFable, value: claudeReviewModelFable},
		},
		reviewModelChoices(nil, reviewProviderClaude),
	)
	require.Equal(t, claudeReviewModelOpus, defaultReviewModel(nil, reviewProviderClaude))
	require.Equal(
		t,
		claudeReviewEffortHigh,
		defaultReviewEffort(nil, reviewProviderClaude, claudeReviewModelOpus),
	)
}

func TestBuildAIReviewCommandUsesSelectedModel(t *testing.T) {
	pr := testReviewPullRequest()
	const promptFile = "/tmp/prl-prompt.txt"
	promptExpr := fmt.Sprintf(`"$(/bin/cat %s)"`, shell.Quote(promptFile))
	cleanup := fmt.Sprintf("; rm -f %s", shell.Quote(promptFile))
	baseCmd := expectedAIReviewBaseCommand(pr)

	cmd := buildAIReviewCommand(
		pr,
		promptFile,
		nil,
		reviewLaunch{
			provider: reviewProviderClaude,
			model:    claudeReviewModelSonnet,
			effort:   claudeReviewEffortHigh,
		},
	)
	require.Equal(
		t,
		baseCmd+"claude --permission-mode plan --model=sonnet "+
			"--effort=high --system-prompt 'You are an expert code reviewer. "+
			"Be thorough, precise, and actionable.' "+promptExpr+cleanup,
		cmd,
	)

	cmd = buildAIReviewCommand(pr, promptFile, nil, reviewLaunch{provider: reviewProviderClaude})
	require.Equal(
		t,
		baseCmd+"claude --permission-mode plan --model=opus "+
			"--effort=high --system-prompt 'You are an expert code reviewer. "+
			"Be thorough, precise, and actionable.' "+promptExpr+cleanup,
		cmd,
	)

	cmd = buildAIReviewCommand(
		pr,
		promptFile,
		nil,
		reviewLaunch{
			provider: reviewProviderCodex,
			model:    codexReviewModel6Luna,
			effort:   codexReviewEffortXHigh,
		},
	)
	require.Equal(
		t,
		baseCmd+"codex --sandbox read-only -m gpt-6-luna "+
			"-c model_reasoning_effort=xhigh "+promptExpr+cleanup,
		cmd,
	)

	cmd = buildAIReviewCommand(
		pr,
		promptFile,
		nil,
		reviewLaunch{provider: reviewProviderGemini},
	)
	require.Equal(
		t,
		baseCmd+"agy --sandbox --mode plan --model gemini-4-neon-high --effort high "+
			"--prompt-interactive "+promptExpr+cleanup,
		cmd,
	)
}

func TestBuildAIReviewCommandReadsPromptFromFile(t *testing.T) {
	pr := testReviewPullRequest()
	const promptFile = "/tmp/prl-prompt.txt"

	cmd := buildAIReviewCommand(
		pr,
		promptFile,
		nil,
		reviewLaunch{
			provider: reviewProviderCodex,
			model:    codexReviewModel6Sol,
			effort:   codexReviewEffortMedium,
		},
	)

	require.Equal(
		t,
		expectedAIReviewBaseCommand(pr)+
			`codex --sandbox read-only -m gpt-6-sol -c model_reasoning_effort=medium "$(/bin/cat /tmp/prl-prompt.txt)"; rm -f /tmp/prl-prompt.txt`,
		cmd,
	)
}

func TestBuildAIReviewCommandUsesRevisionSpecificReviewDirectory(t *testing.T) {
	pr := testReviewPullRequest()
	pr.HeadSHA = "abc123"

	cacheHome, err := shell.CacheDir()
	require.NoError(t, err)
	require.Equal(
		t,
		filepath.Join(cacheHome, "prl", "reviews", "owner", "repo", "42", "abc123"),
		aiReviewDir(pr, "/tmp/prl-review-prompt.txt"),
	)
}

func TestSafeReviewPathComponentRejectsTraversal(t *testing.T) {
	require.Equal(t, "owner", safeReviewPathComponent("owner", "fallback"))
	require.Equal(t, "fallback", safeReviewPathComponent("..", "fallback"))
	require.Equal(t, "fallback", safeReviewPathComponent("../../tmp", "fallback"))
	require.Equal(t, "fallback", safeReviewPathComponent("owner/repo", "fallback"))
}

func expectedAIReviewBaseCommand(pr github.PullRequest) string {
	const promptFile = "/tmp/prl-prompt.txt"
	reviewDir := aiReviewDir(pr, promptFile)
	headGuard := ""
	if pr.HeadSHA != "" {
		headGuard = fmt.Sprintf(
			`test "$(git rev-parse HEAD)" = %s && `,
			shell.Quote(pr.HeadSHA),
		)
	}
	return fmt.Sprintf(
		"/usr/bin/trash %s 2>/dev/null; /bin/mkdir -p %s && cd %s && git clone --quiet --depth 1 %s . && git fetch origin refs/pull/%d/head:pr-%d --no-tags && git checkout pr-%d && %s",
		shell.Quote(reviewDir),
		shell.Quote(reviewDir),
		shell.Quote(reviewDir),
		shell.Quote("git@github.com:"+pr.Repository.NameWithOwner),
		pr.Number,
		pr.Number,
		pr.Number,
		headGuard,
	)
}

func TestWriteReviewPromptFilePreservesContent(t *testing.T) {
	prompt := "line one\n\nline two\nwith 'single quotes' and \"doubles\""
	path, err := writeReviewPromptFile(prompt)
	require.NoError(t, err)
	defer os.Remove(path)

	got, err := os.ReadFile(path)
	require.NoError(t, err)
	require.Equal(t, prompt, string(got))
}

func TestWriteReviewLaunchFileQuarantinesShellCommand(t *testing.T) {
	const promptFile = "/tmp/prl-review-prompt.txt"
	const shellCmd = "printf '%s\\n' 'line one' 'line two'"

	path, err := writeReviewLaunchFile(shellCmd, promptFile)
	require.NoError(t, err)
	defer os.Remove(path)

	got, err := os.ReadFile(path)
	require.NoError(t, err)
	cleanup := "/bin/rm -f " + shell.Quote(promptFile) + " " + shell.Quote(path)
	require.Equal(
		t,
		"#!/bin/sh\ntrap "+shell.Quote(cleanup)+" EXIT HUP INT TERM\n"+shellCmd+"\n",
		string(got),
	)
	info, err := os.Stat(path)
	require.NoError(t, err)
	require.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	err = exec.Command("/bin/sh", "-n", path).Run()
	require.NoError(t, err)
}

func TestDefaultAIReviewPromptUsesParagraphs(t *testing.T) {
	pr := testReviewPullRequest()

	prompt := reviewPrompt(pr, nil, reviewProviderClaude)
	require.Equal(
		t,
		fmt.Sprintf(
			`Perform a comprehensive code review of PR #%d in %s.

The PR branch is checked out.

First read the PR context with:
gh pr view %[1]d --repo %[2]s

Then get the diff with:
gh pr diff %[1]d --repo %[2]s

Focus on: correctness, edge cases, error handling, performance, readability, and style.

Be thorough but concise.`,
			pr.Number,
			pr.Repository.NameWithOwner,
		),
		prompt,
	)
}

func TestGeminiReviewHasEffortOptions(t *testing.T) {
	require.Equal(t, geminiReviewModel4Neon, defaultReviewModel(nil, reviewProviderGemini))
	require.Equal(t, reviewChoices([]string{
		geminiReviewModel4Neon, geminiReviewModel4Carbon, geminiReviewModel4Hydrogen,
		geminiReviewModel37Flash, geminiReviewModel36Flash, geminiReviewModel31Pro,
	}), reviewModelChoices(nil, reviewProviderGemini))
	for _, model := range []string{geminiReviewModel4Neon, geminiReviewModel4Hydrogen} {
		require.Equal(t, reviewChoices([]string{"low", "medium", "high", "xhigh"}),
			reviewEffortChoices(nil, reviewProviderGemini, model))
	}
	require.Equal(t, []filterChoice{
		{label: geminiReviewEffortLow, value: geminiReviewEffortLow},
		{label: geminiReviewEffortHigh, value: geminiReviewEffortHigh},
	}, reviewEffortChoices(nil, reviewProviderGemini, geminiReviewModel31Pro))
	require.False(
		t,
		isValidReviewEffort(
			nil,
			reviewProviderGemini,
			geminiReviewModel31Pro,
			geminiReviewEffortMedium,
		),
	)
	for _, model := range []string{geminiReviewModel36Flash, geminiReviewModel37Flash, geminiReviewModel4Carbon} {
		require.Equal(t, []filterChoice{
			{label: geminiReviewEffortLow, value: geminiReviewEffortLow},
			{label: geminiReviewEffortMedium, value: geminiReviewEffortMedium},
			{label: geminiReviewEffortHigh, value: geminiReviewEffortHigh},
		}, reviewEffortChoices(nil, reviewProviderGemini, model))
	}
	require.True(t, reviewProviderHasEffort(nil, reviewProviderGemini, geminiReviewModel31Pro))
	require.True(t, reviewProviderHasEffort(nil, reviewProviderClaude, claudeReviewModelSonnet))
	require.True(t, reviewProviderHasEffort(nil, reviewProviderCodex, codexReviewModel6Sol))
}

func TestReviewPromptUsesConfigTemplate(t *testing.T) {
	pr := testReviewPullRequest()
	pr.Title = "Improve AI review prompts"

	cfg := &Config{
		TUI: TUIConfig{
			Review: TUIReviewConfig{
				Providers: TUIReviewProvidersConfig{
					Claude: TUIReviewProviderConfig{
						Prompt: `Review PR {prNumber} in {ownerWithRepo}.
Repo: {repo}
Owner: {owner}
Ref: {prRef}
URL: {prURL}
Title: {title}`,
					},
				},
			},
		},
	}

	require.Equal(
		t,
		`Review PR 42 in owner/repo.
Repo: repo
Owner: owner
Ref: owner/repo#42
URL: https://github.com/owner/repo/pull/42
Title: Improve AI review prompts`,
		reviewPrompt(pr, cfg, reviewProviderClaude),
	)
}

func TestReviewConfigUsesConfiguredChoices(t *testing.T) {
	cfg := &Config{
		TUI: TUIConfig{
			Review: TUIReviewConfig{
				Providers: TUIReviewProvidersConfig{
					Codex: TUIReviewProviderConfig{
						Models:  []string{"gpt-5.5", "gpt-5.5-mini"},
						Efforts: []string{"minimal", "deep"},
					},
				},
			},
		},
	}

	require.Equal(
		t,
		[]filterChoice{
			{label: "gpt-5.5", value: "gpt-5.5"},
			{label: "gpt-5.5-mini", value: "gpt-5.5-mini"},
		},
		reviewModelChoices(cfg, reviewProviderCodex),
	)
	require.Equal(t, "gpt-5.5", defaultReviewModel(cfg, reviewProviderCodex))
	require.Equal(
		t,
		[]filterChoice{
			{label: "minimal", value: "minimal"},
			{label: "deep", value: "deep"},
		},
		reviewEffortChoices(cfg, reviewProviderCodex, "gpt-5.5"),
	)
	require.Equal(t, "minimal", defaultReviewEffort(cfg, reviewProviderCodex, "gpt-5.5"))
}

func TestBuildAIReviewCommandUsesConfiguredFallbackChoices(t *testing.T) {
	pr := testReviewPullRequest()
	cfg := &Config{
		TUI: TUIConfig{
			Review: TUIReviewConfig{
				Providers: TUIReviewProvidersConfig{
					Codex: TUIReviewProviderConfig{
						Models:  []string{"gpt-5.5"},
						Efforts: []string{"deep"},
					},
				},
			},
		},
	}

	cmd := buildAIReviewCommand(
		pr,
		"/tmp/prl-prompt.txt",
		cfg,
		reviewLaunch{provider: reviewProviderCodex},
	)

	require.Equal(
		t,
		expectedAIReviewBaseCommand(pr)+
			`codex --sandbox read-only -m gpt-5.5 -c model_reasoning_effort=deep "$(/bin/cat /tmp/prl-prompt.txt)"; rm -f /tmp/prl-prompt.txt`,
		cmd,
	)
}

func TestBuildAIReviewCommandUsesAntigravity(t *testing.T) {
	for _, modelChoice := range reviewModelChoices(nil, reviewProviderGemini) {
		model := modelChoice.value
		t.Run(model, func(t *testing.T) {
			for _, choice := range reviewEffortChoices(nil, reviewProviderGemini, model) {
				t.Run(choice.value, func(t *testing.T) {
					pr := testReviewPullRequest()
					cmd := buildAIReviewCommand(pr, "/tmp/prl-prompt.txt", nil, reviewLaunch{
						provider: reviewProviderGemini,
						model:    model,
						effort:   choice.value,
					})
					require.Equal(t, expectedAIReviewBaseCommand(pr)+
						"agy --sandbox --mode plan --model "+model+"-"+choice.value+
						" --effort "+choice.value+
						` --prompt-interactive "$(/bin/cat /tmp/prl-prompt.txt)"; rm -f /tmp/prl-prompt.txt`, cmd)
				})
			}
		})
	}
}

func TestGeminiCustomModelSlugs(t *testing.T) {
	for _, tc := range []struct{ model, slug string }{
		{geminiReviewModel4Argon, "gemini-4-argon-high"},
		{geminiReviewModel38Flash, "gemini-3.8-flash-high"},
		{"custom-model", "custom-model"},
	} {
		require.Equal(t, "agy --sandbox --mode plan --model "+tc.slug+
			" --effort high --prompt-interactive review",
			buildGeminiReviewCommand(tc.model, "high", "review", false))
	}
}

func TestMatchesPatternTreatsPlainStringsAsExact(t *testing.T) {
	require.True(t, matchesPattern("sonnet", "sonnet"))
	require.False(t, matchesPattern("sonnet", "sonnet-4"))
}

func TestMatchesPatternTreatsWildcardsAsGlobs(t *testing.T) {
	require.True(t, matchesPattern("gemini-3*", "gemini-3-pro"))
	require.True(t, matchesPattern("gemini-*", "gemini-2.5-flash"))
	require.False(t, matchesPattern("gemini-3*", "gemini-2.5-flash"))
}

func TestClaudeEffortRulesUseGlobFallback(t *testing.T) {
	require.Equal(
		t,
		[]filterChoice{
			{label: claudeReviewEffortLow, value: claudeReviewEffortLow},
			{label: claudeReviewEffortMedium, value: claudeReviewEffortMedium},
			{label: claudeReviewEffortHigh, value: claudeReviewEffortHigh},
			{label: claudeReviewEffortXHigh, value: claudeReviewEffortXHigh},
			{label: claudeReviewEffortMax, value: claudeReviewEffortMax},
			{label: claudeReviewEffortAuto, value: claudeReviewEffortAuto},
		},
		reviewEffortChoices(nil, reviewProviderClaude, "claude-3.7-sonnet"),
	)
	require.Equal(
		t,
		claudeReviewEffortHigh,
		defaultReviewEffort(nil, reviewProviderClaude, "claude-3.7-sonnet"),
	)
}

func TestClaudeSonnetAndFableDefaultToMediumEffort(t *testing.T) {
	require.Equal(
		t,
		claudeReviewEffortMedium,
		defaultReviewEffort(nil, reviewProviderClaude, claudeReviewModelSonnet),
	)
	require.Equal(
		t,
		claudeReviewEffortMedium,
		defaultReviewEffort(nil, reviewProviderClaude, claudeReviewModelFable),
	)
}

func TestCodexEffortRulesUseGlobFallback(t *testing.T) {
	require.Equal(
		t,
		[]filterChoice{
			{label: codexReviewEffortLow, value: codexReviewEffortLow},
			{label: codexReviewEffortMedium, value: codexReviewEffortMedium},
			{label: codexReviewEffortHigh, value: codexReviewEffortHigh},
			{label: codexReviewEffortXHigh, value: codexReviewEffortXHigh},
		},
		reviewEffortChoices(nil, reviewProviderCodex, "gpt-5.5"),
	)
	require.Equal(
		t,
		codexReviewEffortXHigh,
		defaultReviewEffort(nil, reviewProviderCodex, "gpt-5.5"),
	)
}

func TestCodex56ModelsIncludeMaxEffort(t *testing.T) {
	require.Equal(
		t,
		[]filterChoice{
			{label: codexReviewModel62Sol, value: codexReviewModel62Sol},
			{label: codexReviewModel62Astra, value: codexReviewModel62Astra},
			{label: codexReviewModel61Terra, value: codexReviewModel61Terra},
			{label: codexReviewModel61Sol, value: codexReviewModel61Sol},
			{label: codexReviewModel6Astra, value: codexReviewModel6Astra},
			{label: codexReviewModel6Sol, value: codexReviewModel6Sol},
			{label: codexReviewModel6Luna, value: codexReviewModel6Luna},
			{label: codexReviewModel56Sol, value: codexReviewModel56Sol},
			{label: codexReviewModel56Terra, value: codexReviewModel56Terra},
			{label: codexReviewModel56Luna, value: codexReviewModel56Luna},
		},
		reviewModelChoices(nil, reviewProviderCodex),
	)
	require.Equal(t, codexReviewModel62Astra, defaultReviewModel(nil, reviewProviderCodex))
	require.Equal(
		t,
		[]filterChoice{
			{label: codexReviewEffortLow, value: codexReviewEffortLow},
			{label: codexReviewEffortMedium, value: codexReviewEffortMedium},
			{label: codexReviewEffortHigh, value: codexReviewEffortHigh},
			{label: codexReviewEffortXHigh, value: codexReviewEffortXHigh},
			{label: codexReviewEffortMax, value: codexReviewEffortMax},
		},
		reviewEffortChoices(nil, reviewProviderCodex, codexReviewModel56Luna),
	)
	require.Equal(
		t,
		codexReviewEffortHigh,
		defaultReviewEffort(nil, reviewProviderCodex, codexReviewModel56Sol),
	)
}

func TestCodexSolAndLunaEfforts(t *testing.T) {
	for _, model := range []string{codexReviewModel62Sol, codexReviewModel61Sol, codexReviewModel6Sol, codexReviewModel6Luna} {
		t.Run(model, func(t *testing.T) {
			require.Equal(
				t,
				codexReviewEffortMedium,
				defaultReviewEffort(nil, reviewProviderCodex, model),
			)
			require.Subset(t, reviewEffortChoices(nil, reviewProviderCodex, model), []filterChoice{
				{label: codexReviewEffortLow, value: codexReviewEffortLow},
				{label: codexReviewEffortMedium, value: codexReviewEffortMedium},
				{label: codexReviewEffortHigh, value: codexReviewEffortHigh},
				{label: codexReviewEffortXHigh, value: codexReviewEffortXHigh},
				{label: codexReviewEffortMax, value: codexReviewEffortMax},
			})
			cmd := buildAIReviewCommand(
				testReviewPullRequest(),
				"/tmp/prl-prompt.txt",
				nil,
				reviewLaunch{
					provider: reviewProviderCodex,
					model:    model,
					effort:   codexReviewEffortMax,
				},
			)
			require.Equal(t, expectedAIReviewBaseCommand(testReviewPullRequest())+
				"codex --sandbox read-only -m "+model+` -c model_reasoning_effort=max "$(/bin/cat /tmp/prl-prompt.txt)"; rm -f /tmp/prl-prompt.txt`, cmd)
		})
	}
}

func TestBuildAIReviewCommandUsesCodex62AstraByDefault(t *testing.T) {
	pr := testReviewPullRequest()
	cmd := buildAIReviewCommand(
		pr,
		"/tmp/prl-prompt.txt",
		nil,
		reviewLaunch{provider: reviewProviderCodex},
	)

	require.Equal(
		t,
		expectedAIReviewBaseCommand(pr)+
			`codex --sandbox read-only -m gpt-6.2-astra -c model_reasoning_effort=high "$(/bin/cat /tmp/prl-prompt.txt)"; rm -f /tmp/prl-prompt.txt`,
		cmd,
	)
}

func TestBuildAIReviewCommandYoloDropsSandboxAndApprovals(t *testing.T) {
	pr := testReviewPullRequest()
	const promptFile = "/tmp/prl-prompt.txt"
	promptExpr := fmt.Sprintf(`"$(/bin/cat %s)"`, shell.Quote(promptFile))
	cleanup := fmt.Sprintf("; rm -f %s", shell.Quote(promptFile))
	baseCmd := expectedAIReviewBaseCommand(pr)

	cmd := buildAIReviewCommand(
		pr,
		promptFile,
		nil,
		reviewLaunch{
			provider: reviewProviderCodex,
			model:    codexReviewModel6Sol,
			effort:   codexReviewEffortHigh,
			isYolo:   true,
		},
	)
	require.Equal(
		t,
		baseCmd+"codex --dangerously-bypass-approvals-and-sandbox -m gpt-6-sol "+
			"-c model_reasoning_effort=high "+promptExpr+cleanup,
		cmd,
	)

	cmd = buildAIReviewCommand(
		pr,
		promptFile,
		nil,
		reviewLaunch{
			provider: reviewProviderClaude,
			model:    claudeReviewModelSonnet,
			effort:   claudeReviewEffortHigh,
			isYolo:   true,
		},
	)
	require.Equal(
		t,
		baseCmd+"claude --dangerously-skip-permissions --model=sonnet "+
			"--effort=high --system-prompt 'You are an expert code reviewer. "+
			"Be thorough, precise, and actionable.' "+promptExpr+cleanup,
		cmd,
	)

	cmd = buildAIReviewCommand(
		pr,
		promptFile,
		nil,
		reviewLaunch{
			provider: reviewProviderGemini,
			model:    geminiReviewModel31Pro,
			effort:   geminiReviewEffortHigh,
			isYolo:   true,
		},
	)
	require.Equal(
		t,
		baseCmd+"agy --dangerously-skip-permissions --model gemini-3.1-pro-high --effort high "+
			"--prompt-interactive "+promptExpr+cleanup,
		cmd,
	)
}

func TestGeminiEffortRulesUseCatchAllGlob(t *testing.T) {
	require.Equal(
		t,
		[]filterChoice{
			{label: geminiReviewEffortLow, value: geminiReviewEffortLow},
			{label: geminiReviewEffortMedium, value: geminiReviewEffortMedium},
			{label: geminiReviewEffortHigh, value: geminiReviewEffortHigh},
		},
		reviewEffortChoices(nil, reviewProviderGemini, "gemini-2.0-pro"),
	)
	require.Equal(
		t,
		geminiReviewEffortHigh,
		defaultReviewEffort(nil, reviewProviderGemini, "gemini-2.0-pro"),
	)
}

func TestCodexUltraEffortCommands(t *testing.T) {
	for _, model := range []string{
		codexReviewModel62Sol,
		codexReviewModel62Astra,
		codexReviewModel61Terra,
		codexReviewModel61Sol,
		codexReviewModel6Astra,
		codexReviewModel6Sol,
		codexReviewModel56Sol,
		codexReviewModel56Terra,
	} {
		t.Run(model, func(t *testing.T) {
			require.True(t, isValidReviewModel(nil, reviewProviderCodex, model))
			require.True(
				t,
				isValidReviewEffort(nil, reviewProviderCodex, model, codexReviewEffortUltra),
			)
			pr := testReviewPullRequest()
			cmd := buildAIReviewCommand(
				pr,
				"/tmp/prl-prompt.txt",
				nil,
				reviewLaunch{
					provider: reviewProviderCodex,
					model:    model,
					effort:   codexReviewEffortUltra,
				},
			)
			require.Equal(t, expectedAIReviewBaseCommand(pr)+
				"codex --sandbox read-only -m "+model+
				` -c model_reasoning_effort=ultra "$(/bin/cat /tmp/prl-prompt.txt)"; rm -f /tmp/prl-prompt.txt`, cmd)
		})
	}
	for _, model := range []string{codexReviewModel56Luna, codexReviewModel6Luna} {
		require.False(
			t,
			isValidReviewEffort(nil, reviewProviderCodex, model, codexReviewEffortUltra),
		)
	}
}
