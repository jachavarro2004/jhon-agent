package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/integrations"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/release"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/settings"
	"github.com/jachavarro2004/jhon-agent/engine/internal/distribution/update"
	"github.com/jachavarro2004/jhon-agent/engine/internal/foundation/project"
)

// The tools jhon installs from their releases (T242,
// odd/tasks/studio-integration-v1.md S5): each optional cli integration
// that is on and whose program is released on GitHub as jhon reads it
// (update.ToolOf: jhon-studio). `jhon setup` installs it at its Install
// step, `jhon update` updates it after jhon itself, `jhon update
// --rollback` links its previous version again, and `jhon doctor` says
// where it came from (and, with --remote, whether a newer release that
// supports this jhon is out). A development clone is left alone.

// releasedTools are those tools, by Order.
func releasedTools() []update.Tool {
	var out []update.Tool
	for _, m := range integrations.Optional() {
		if !settings.On(m.Setting) {
			continue
		}
		if t, ok := update.ToolOf(m); ok {
			out = append(out, t)
		}
	}
	return out
}

// Test seams for the release source and batches with multiple tools.
var (
	toolClient     = update.NewTools
	updateToolList = releasedTools
)

// toolReport is one tool's entry in `jhon update --json`'s "tools".
type toolReport struct {
	Name    string `json:"name"`
	Current string `json:"current,omitempty"`
	Latest  string `json:"latest,omitempty"`
	Status  string `json:"status"`
	Error   string `json:"error,omitempty"`
}

// Buffer tool lines until their batch outcome is known. A failed batch
// still reports skips and observations, but not successful publications.
type toolLine struct {
	text      string
	published bool
}

func printToolLines(w io.Writer, lines []toolLine, restore bool) {
	for _, line := range lines {
		if !restore || !line.published {
			fmt.Fprint(w, line.text)
		}
	}
}

func finishToolBatch(o *release.Out, batch toolRecoveryBatch, operationErr error, tx *release.ActivationTransaction) error {
	// Do fallible tool cleanup while both sides can still roll back. Keep
	// the link pins until the activation has committed; if that settlement
	// reports a problem, the tool links can still be put back.
	if tx != nil && operationErr == nil {
		operationErr = batch.prepare()
		if operationErr == nil {
			if err := tx.Finish(true); err != nil {
				// Finish is terminal, even if discarding a backup fails.
				operationErr = fmt.Errorf("the previous core activation was not restored: %w", err)
			}
			tx = nil
		}
	}
	problems := batch.finish(operationErr != nil)
	if tx != nil {
		problems = append(problems, tx.Finish(false))
	}
	all := append([]error{operationErr}, problems...)
	for _, problem := range all {
		if problem != nil {
			o.Die(problem.Error())
		}
	}
	return errors.Join(all...)
}

func updateTools(o *release.Out, jhon string, check bool, tx *release.ActivationTransaction) ([]toolReport, error) {
	return applyToolUpdates(o, jhon, check, func(batch toolRecoveryBatch, err error) error {
		return finishToolBatch(o, batch, err, tx)
	})
}

// applyToolUpdates uses the release that has just been activated. Check
// mode keeps looking at every tool without capturing receipts or publishing.
// The caller decides whether to settle the batch now or keep its receipts.
func applyToolUpdates(o *release.Out, jhon string, check bool, settle func(toolRecoveryBatch, error) error) (reports []toolReport, errOut error) {
	tools := updateToolList()
	if len(tools) == 0 {
		return nil, settle(nil, nil)
	}
	c, home, ctx := toolClient(), project.Home(), context.Background()
	var batch toolRecoveryBatch
	var lines []toolLine
	var operationErr error
	for _, t := range tools {
		p := t.PlaceIn(home)
		var res update.ToolResult
		var err error
		if check {
			res, err = c.InstallTool(ctx, t, p, jhon, true)
		} else {
			var receipt *update.ToolRecovery
			if receipt, err = batch.capture(t, p); err == nil {
				res, err = receipt.InstallTool(ctx, c, jhon)
			}
		}
		rep := toolReport{Name: t.Binary, Current: res.From, Latest: res.To, Status: string(res.Status)}
		if err != nil {
			rep.Status, rep.Error = "failed", err.Error()
			reports = append(reports, rep)
			err = fmt.Errorf("%s: %w", t.Binary, err)
			if !check {
				operationErr = err
				break
			}
			o.Die(err.Error())
			errOut = errors.Join(errOut, err)
			continue
		}
		reports = append(reports, rep)
		if check {
			printToolResult(o, t, p, jhon, res)
			continue
		}
		var b bytes.Buffer
		bufOut := *o
		bufOut.W = &b
		published := printToolResult(&bufOut, t, p, jhon, res)
		lines = append(lines, toolLine{b.String(), published})
	}
	batchErr := settle(batch, operationErr)
	if batchErr != nil {
		// Mutating reports correspond to lines in order, up to an operation
		// failure if there was one. Do not report failed publications as successes.
		for i, line := range lines {
			if line.published {
				reports[i].Status, reports[i].Error = "failed", "tool batch failed; link recovery was attempted"
			}
		}
	}
	printToolLines(o.W, lines, batchErr != nil)
	return reports, errors.Join(errOut, batchErr)
}

func printToolResult(o *release.Out, t update.Tool, p update.Place, jhon string, res update.ToolResult) (published bool) {
	switch {
	case res.Status == update.ToolDevelopment:
		fmt.Fprintf(o.W, "%s is a development clone at %s: jhon update leaves it alone\n", t.Binary, release.Tilde(p.Dir))
	case res.Status == update.ToolForeign:
		fmt.Fprintf(o.W, "%s: jhon update leaves it alone\n", res.Note)
	case res.Status == update.ToolAvailable && res.From == res.To:
		fmt.Fprintf(o.W, "%s %s needs reinstalling (its folder is missing, or is not the one jhon verified): run 'jhon update'\n", t.Binary, res.To)
	case res.Status == update.ToolUpToDate:
		fmt.Fprintf(o.W, "%s %s is up to date (the newest release of %s that supports jhon %s)\n", t.Binary, res.To, t.Source(), jhon)
	case res.Status == update.ToolAvailable && res.From == "":
		fmt.Fprintf(o.W, "%s is not installed; its release %s supports jhon %s: run 'jhon update' to install it\n", t.Binary, res.To, jhon)
	case res.Status == update.ToolAvailable:
		fmt.Fprintf(o.W, "update available: %s %s -> %s\nrun 'jhon update' to install it\n", t.Binary, res.From, res.To)
	default:
		o.OK(t.Binary + " " + res.To + ": sha256 and signature verified: signed by " + res.Signer)
		switch res.Status {
		case update.ToolInstalled:
			fmt.Fprintf(o.W, "installed %s %s at %s\n", t.Binary, res.To, release.Tilde(filepath.Join(p.Dir, res.To)))
		case update.ToolRepaired:
			fmt.Fprintf(o.W, "reinstalled %s %s at %s (its folder was missing, or was not the one jhon verified)\n", t.Binary, res.To, release.Tilde(filepath.Join(p.Dir, res.To)))
		default:
			fmt.Fprintf(o.W, "updated %s %s -> %s\n", t.Binary, res.From, res.To)
		}
		return true
	}
	return false
}

// rollBackTools links each released tool's previous version again, writing
// its line to w and errors to o's stderr.
func rollBackTools(w io.Writer, o *release.Out, tx *release.ActivationTransaction) (int, bool) {
	rolled, err := applyToolRollbacks(w, func(batch toolRecoveryBatch, err error) error {
		return finishToolBatch(o, batch, err, tx)
	})
	return rolled, err == nil
}

func applyToolRollbacks(w io.Writer, settle func(toolRecoveryBatch, error) error) (rolled int, errOut error) {
	home := project.Home()
	var batch toolRecoveryBatch
	var lines []toolLine
	var operationErr error
batchTools:
	for _, t := range updateToolList() {
		p := t.PlaceIn(home)
		receipt, err := batch.capture(t, p)
		// A non-directory parent cannot contain a managed link to roll back.
		// Keep the no-tool result without masking errors from publication.
		var pathErr *os.PathError
		if errors.As(err, &pathErr) && pathErr.Path == p.Link && errors.Is(err, syscall.ENOTDIR) {
			continue
		}
		var from, to string
		if err == nil {
			from, to, err = receipt.RollbackTool()
		}
		var foreign *update.ForeignError
		switch {
		case errors.Is(err, update.ErrDevelopmentTool):
			lines = append(lines, toolLine{text: fmt.Sprintf("%s is a development clone at %s: left alone\n", t.Binary, release.Tilde(p.Dir))})
		case errors.As(err, &foreign):
			lines = append(lines, toolLine{text: fmt.Sprintf("%s: left alone\n", foreign.Note)})
		case errors.Is(err, update.ErrNoOlderTool) && from == "":
		case errors.Is(err, update.ErrNoOlderTool):
			lines = append(lines, toolLine{text: fmt.Sprintf("no %s release older than %s is kept; it stays at %s\n", t.Binary, from, from)})
		case err != nil:
			operationErr = fmt.Errorf("%s: %w", t.Binary, err)
			break batchTools
		default:
			lines = append(lines, toolLine{fmt.Sprintf("rolled back %s %s -> %s\n", t.Binary, from, to), true})
			rolled++
		}
	}
	err := settle(batch, operationErr)
	printToolLines(w, lines, err != nil)
	if err != nil {
		return 0, err
	}
	return rolled, nil
}

// trimUnchanged is a check's error without "; nothing was changed", which
// a check that installs nothing need not say.
func trimUnchanged(err error) string {
	return strings.TrimSuffix(err.Error(), "; nothing was changed")
}

// devToolsNote is what a development build's jhon update adds when tools
// are on: setup installs them there.
func devToolsNote() string {
	var names []string
	for _, t := range releasedTools() {
		names = append(names, t.Binary)
	}
	if len(names) == 0 {
		return ""
	}
	return " On a development build, `jhon setup` installs " + strings.Join(names, " and ") + " from its signed release."
}
