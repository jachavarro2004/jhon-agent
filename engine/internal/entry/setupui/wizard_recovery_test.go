package setupui

import (
	"errors"
	"os"
	"testing"
	"testing/synctest"

	tea "github.com/charmbracelet/bubbletea"

	manifests "github.com/jachavarro2004/jhon-agent/engine/internal/distribution/integrations"
)

func recoveryWizard(t *testing.T) *System {
	t.Helper()
	s, _ := scratch(t, "git", "claude", "engram", "codegraph")
	s.Updates = &fake{latest: Release{Current: "0.1.0", Latest: "0.1.0"}}
	return s
}

func beginWizardInstall(t *testing.T, initial Model) (tea.Model, tea.Cmd) {
	t.Helper()
	m := start(t, initial, 100, 24)
	if initial.mode == ModeUpdate {
		contains(t, screen(m), "Change setup")
		m = press(m, "enter")
	}
	m = press(m, "enter", "enter", "enter", "enter")
	return m.Update(key("enter"))
}

func TestWizardRestoresSettingsWhenCancelled(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode Mode
	}{{"setup", ModeSetup}, {"update Change setup", ModeUpdate}} {
		t.Run(tc.name, func(t *testing.T) {
			s := recoveryWizard(t)
			s.Install = func(Choices) error { t.Error("cancel started the runtimes"); return nil }
			err := runWizard(s, tc.mode, rose, func(initial Model) (tea.Model, error) {
				m, first := beginWizardInstall(t, initial)
				m, _ = m.Update(key("q"))
				m, quit := m.Update(first())
				if _, ok := quit().(tea.QuitMsg); !ok {
					t.Fatal("wizard did not quit after the settings step")
				}
				return m, nil
			})
			if !errors.Is(err, errCancelled) || err.Error() != "setup stopped: "+errCancelled.Error() {
				t.Errorf("wizard returned %v", err)
			}
			if _, err := os.Lstat(s.SettingsPath); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("cancel left settings: %v", err)
			}
		})
	}
}

func TestWizardRecoversOnGracefulQuitDuringInstall(t *testing.T) {
	for _, tc := range []struct {
		name string
		mode Mode
	}{{"setup", ModeSetup}, {"update Change setup", ModeUpdate}} {
		t.Run(tc.name, func(t *testing.T) {
			s := recoveryWizard(t)
			s.Install = func(Choices) error { t.Error("quit started runtimes"); return nil }
			var queued tea.Cmd
			err := runWizard(s, tc.mode, rose, func(initial Model) (tea.Model, error) {
				m, first := beginWizardInstall(t, initial)
				m, queued = m.Update(first())
				// Bubble Tea returns the current model and nil on QuitMsg.
				return m, nil
			})
			if !errors.Is(err, errCancelled) || err.Error() != "setup stopped: "+errCancelled.Error() {
				t.Errorf("graceful quit returned %v", err)
			}
			if err := queued().(stepMsg).err; !errors.Is(err, errCancelled) {
				t.Errorf("queued runtime returned %v", err)
			}
			if _, err := os.Lstat(s.SettingsPath); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("graceful quit left settings: %v", err)
			}
		})
	}
}

func TestWizardWaitsForRunningInstallOnTerminalFailure(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{{"installer succeeds", nil}, {"installer also fails", errors.New("synthetic installer error")}} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := recoveryWizard(t)
				entered, release := make(chan struct{}), make(chan struct{})
				s.Install = func(Choices) error {
					close(entered)
					<-release
					return tc.err
				}
				settled := 0
				s.FinishTools = func(restore bool) []error {
					if !restore {
						t.Error("terminal failure committed the tool batch")
					}
					settled++
					return nil
				}
				terminalErr := errors.New("synthetic terminal error")
				result := make(chan error, 1)
				go func() {
					result <- runWizard(s, ModeUpdate, rose, func(initial Model) (tea.Model, error) {
						m, first := beginWizardInstall(t, initial)
						m, last := m.Update(first())
						go last()
						<-entered
						return m, terminalErr
					})
				}()
				<-entered
				synctest.Wait()
				var returned bool
				select {
				case err := <-result:
					returned = true
					t.Errorf("wizard returned before the installer finished: %v", err)
				default:
				}
				close(release)
				if !returned {
					want := terminalErr.Error()
					if tc.err != nil {
						want += "\n" + tc.err.Error()
					}
					if err := <-result; !errors.Is(err, terminalErr) || err.Error() != want {
						t.Errorf("terminal error = %v, want %q", err, want)
					}
				}
				synctest.Wait()
				if _, err := os.Lstat(s.SettingsPath); !errors.Is(err, os.ErrNotExist) || settled != 1 {
					t.Errorf("terminal failure left settings (%v) or settled %d times", err, settled)
				}
			})
		})
	}
}

func TestWizardDoesNotStartQueuedInstallAfterTerminalFailure(t *testing.T) {
	s := recoveryWizard(t)
	terminalErr := errors.New("synthetic terminal error")
	var queued tea.Cmd
	if err := runWizard(s, ModeUpdate, rose, func(initial Model) (tea.Model, error) {
		var m tea.Model
		m, queued = beginWizardInstall(t, initial)
		return m, terminalErr
	}); err != terminalErr {
		t.Errorf("terminal error = %v, want %v", err, terminalErr)
	}
	queued()
	if _, err := os.Lstat(s.SettingsPath); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("queued install wrote settings after the wizard returned: %v", err)
	}
}

func TestWizardKeepsToolRecoveryDuringReceiptCleanup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := recoveryWizard(t)
		entered, release := make(chan struct{}), make(chan struct{})
		s.InstallTool = func(manifests.Manifest) error { return nil }
		s.PrepareTools = func() error { close(entered); <-release; return nil }
		var decisions []bool
		s.FinishTools = func(restore bool) []error {
			decisions = append(decisions, restore)
			return nil
		}
		terminal := errors.New("synthetic terminal failure during receipt cleanup")
		result := make(chan error, 1)
		go func() {
			result <- runWizard(s, ModeUpdate, rose, func(initial Model) (tea.Model, error) {
				m := press(start(t, initial, 100, 24), "enter")
				wizard := m.(Model)
				c := Choices{ClaudeCode: true}
				c.set("integrations.studio", true)
				for i := 0; i < 2; i++ {
					if err := wizard.b.RunStep(c, i); err != nil {
						t.Error(err)
						return m, err
					}
				}
				go wizard.b.RunStep(c, 2)
				<-entered
				return m, terminal
			})
		}()
		<-entered
		synctest.Wait()
		select {
		case err := <-result:
			t.Errorf("wizard returned before cleanup finished: %v", err)
			close(release)
			return
		default:
		}
		close(release)
		if err := <-result; err != terminal {
			t.Errorf("wizard returned %v, want %v", err, terminal)
		}
		if len(decisions) != 1 || !decisions[0] {
			t.Errorf("irreversible settlement before terminal success: %v", decisions)
		}
		if _, err := os.Lstat(s.SettingsPath); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("failure during cleanup left settings: %v", err)
		}
	})
}

func TestWizardReceiptCleanupFailureCanRetry(t *testing.T) {
	s := recoveryWizard(t)
	prepares, installs := 0, 0
	var decisions []bool
	s.Install = func(Choices) error { installs++; return nil }
	s.PrepareTools = func() error {
		prepares++
		if prepares == 1 {
			return errors.New("synthetic receipt cleanup failure")
		}
		return nil
	}
	s.FinishTools = func(restore bool) []error { decisions = append(decisions, restore); return nil }
	if err := runWizard(s, ModeSetup, rose, func(initial Model) (tea.Model, error) {
		m, first := beginWizardInstall(t, initial)
		m = pump(m, first())
		contains(t, screen(m), "synthetic receipt cleanup failure", "Retry")
		if _, err := os.Lstat(s.SettingsPath); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("failed cleanup left settings: %v", err)
		}
		m = press(m, "enter")
		if m.(Model).step != sDone || len(decisions) != 1 || !decisions[0] {
			t.Errorf("retry did not finish with recovery pending: %v", decisions)
		}
		return m, nil
	}); err != nil {
		t.Fatal(err)
	}
	if installs != 2 || prepares != 2 || len(decisions) != 2 || decisions[1] {
		t.Errorf("installs = %d, cleanups = %d, settlement = %v", installs, prepares, decisions)
	}
	if got := values(t, s.SettingsPath)["runtimes.claude_code"]; got != true {
		t.Errorf("retry did not commit settings: claude_code = %v", got)
	}
}
