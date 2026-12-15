package cli

import (
	"errors"

	"manager/internal/driver"
	"manager/internal/shell"
	"manager/runtime"
)

// Open a private terminal without starting Docker Agent or a model turn.
// Satisfies: S1.19.2.
func (o options) shell() error {
	if len(o.args) != 2 || o.json {
		return errors.New("use manager shell ACTOR PROJECT")
	}
	p, err := o.project()
	if err != nil {
		return err
	}
	name, project := o.args[0], o.args[1]
	resolve := func() (shell.Config, bool) {
		r, err := runtime.Read(p.Dir)
		if err != nil {
			return shell.Config{}, false
		}
		return driver.OperatorTerminal(p.Dir, name, project, r.Actors[name], r.AccessFor(name))
	}
	config, ok := resolve()
	if !ok {
		return errors.New("terminal unavailable for this Actor and project")
	}
	ctx, cancel := interrupt()
	defer cancel()
	return config.Open(ctx, func() bool {
		current, ok := resolve()
		return ok && current.Equal(config)
	})
}
