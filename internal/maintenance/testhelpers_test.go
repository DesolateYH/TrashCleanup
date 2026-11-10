package maintenance

import "context"

// fakeRunner is a CommandRunner stub for tests. It records the last Command it
// was asked to run, returns a configurable CommandOutput and error, and calls
// the optional onRun hook during each run (before returning) so tests can
// observe state mid-run.
type fakeRunner struct {
	last   Command
	output CommandOutput
	err    error
	onRun  func()
}

func (r *fakeRunner) Run(ctx context.Context, cmd Command) (CommandOutput, error) {
	r.last = cmd
	if r.onRun != nil {
		r.onRun()
	}
	return r.output, r.err
}
