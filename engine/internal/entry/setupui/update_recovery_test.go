package setupui

import (
	"errors"
	"strings"
	"testing"
	"testing/synctest"

	tea "github.com/charmbracelet/bubbletea"
)

type recoveryUpdater struct {
	fake
	apply func() error
	roll  func(string) error
	ends  []bool
}

func (u *recoveryUpdater) Update(Release) error    { return u.apply() }
func (u *recoveryUpdater) Rollback(v string) error { return u.roll(v) }
func (u *recoveryUpdater) FinishUpdate(accept bool) error {
	u.ends = append(u.ends, accept)
	return nil
}

func TestUpdateWizardRollbackRetryKeepsItsTarget(t *testing.T) {
	s := recoveryWizard(t)
	var versions []string
	original := errors.New("synthetic incomplete recovery")
	u := &recoveryUpdater{fake: fake{latest: Release{Current: "0.2.0", Latest: "0.2.0", Previous: "0.1.0"}},
		apply: func() error { t.Error("retry called Update"); return nil },
		roll: func(v string) error {
			versions = append(versions, v)
			if len(versions) == 1 {
				return original
			}
			return nil
		}}
	s.Updates = u
	err := runWizard(s, ModeUpdate, rose, func(initial Model) (tea.Model, error) {
		m := press(start(t, initial, 100, 24), "right", "enter")
		contains(t, screen(m), original.Error(), "Retry")
		if has := screen(m); strings.Contains(has, "Nothing changed") {
			t.Errorf("failure claimed that nothing changed:\n%s", has)
		}
		m = press(m, "enter")
		contains(t, screen(m), "Rollback ready", "0.1.0")
		return press(m, "enter"), nil
	})
	if err != nil || len(versions) != 2 || versions[0] != "0.1.0" || versions[1] != "0.1.0" || len(u.ends) != 1 || !u.ends[0] {
		t.Errorf("err = %v, rollback targets = %v, settlement = %v", err, versions, u.ends)
	}
}

func TestUpdateWizardBlocksQueuedApplyAfterGracefulQuit(t *testing.T) {
	s := recoveryWizard(t)
	u := &recoveryUpdater{fake: fake{latest: Release{Current: "0.2.0", Latest: "0.3.0"}},
		apply: func() error { t.Error("queued Update ran after the wizard returned"); return nil }}
	s.Updates = u
	var queued tea.Cmd
	err := runWizard(s, ModeUpdate, rose, func(initial Model) (tea.Model, error) {
		m := start(t, initial, 100, 24)
		m, queued = m.Update(key("enter"))
		return m, nil
	})
	if !errors.Is(err, errUpdateCancelled) || len(u.ends) != 1 || u.ends[0] {
		t.Fatalf("graceful quit returned %v and settled %v", err, u.ends)
	}
	if msg := queued().(appliedMsg); !errors.Is(msg.err, errUpdateCancelled) {
		t.Errorf("queued command returned %v", msg.err)
	}
}

func TestUpdateWizardDrainsCommandsBeforeTerminalRecovery(t *testing.T) {
	for _, rollback := range []bool{false, true} {
		name := "update"
		if rollback {
			name = "rollback"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s := recoveryWizard(t)
				entered, resume := make(chan struct{}), make(chan struct{})
				terminal := errors.New("synthetic terminal failure")
				operation := errors.New("synthetic operation failure")
				work := func() error { close(entered); <-resume; return operation }
				u := &recoveryUpdater{apply: work, roll: func(string) error { return work() }}
				u.latest = Release{Current: "0.2.0", Latest: "0.3.0"}
				if rollback {
					u.latest = Release{Current: "0.2.0", Latest: "0.2.0", Previous: "0.1.0"}
				}
				s.Updates = u
				result := make(chan error, 1)
				go func() {
					result <- runWizard(s, ModeUpdate, rose, func(initial Model) (tea.Model, error) {
						m := start(t, initial, 100, 24)
						if rollback {
							m = press(m, "right")
						}
						m, cmd := m.Update(key("enter"))
						go cmd()
						<-entered
						return m, terminal
					})
				}()
				<-entered
				synctest.Wait()
				select {
				case err := <-result:
					close(resume)
					t.Fatalf("returned before active command completed: %v", err)
				default:
				}
				close(resume)
				if got := <-result; !errors.Is(got, terminal) || !errors.Is(got, operation) || got.Error() != terminal.Error()+"\n"+operation.Error() {
					t.Errorf("terminal and operation errors = %v", got)
				}
				if len(u.ends) != 1 || u.ends[0] {
					t.Errorf("settlement = %v; want [false]", u.ends)
				}
			})
		})
	}
}
