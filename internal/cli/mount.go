package cli

import (
	"errors"
	"fmt"
)

// Satisfies: F1.17.
func (o options) mount() error {
	remove := o.action == "unmount"
	if len(o.args) < 1 || len(o.args) > 2 || (remove || o.save) && len(o.args) != 2 || len(o.args) == 2 && o.args[1] == "" {
		return errors.New("use manager mount ACTOR [VOLUME:/target:ro [--save]] or manager unmount ACTOR /target")
	}
	project, err := o.project()
	if err != nil {
		return err
	}
	h, err := open(project)
	if err != nil {
		return err
	}
	var spec string
	if len(o.args) == 2 {
		spec = o.args[1]
	}
	v, err := h.Mount(o.args[0], spec, o.save, remove)
	if err != nil {
		return err
	}
	if o.json {
		return output(v)
	}
	fmt.Printf("ACTOR  %s\n", o.args[0])
	for _, group := range []struct {
		label string
		items []string
	}{{"compose", v.Compose}, {"saved", v.Saved}, {"this run", v.Live}} {
		for _, s := range group.items {
			fmt.Printf("  %-10s %s\n", group.label, s)
		}
	}
	if len(v.Compose)+len(v.Saved)+len(v.Live) == 0 {
		fmt.Println("No volumes mounted.")
	}
	if len(v.Saved) > 0 {
		fmt.Println("Saved in", v.File)
	}
	if len(v.Live) > 0 {
		fmt.Printf("Save with manager mount %s %s --save\n", o.args[0], v.Live[0])
	}
	return nil
}
