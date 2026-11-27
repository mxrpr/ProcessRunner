package main

import (
	"cmp"
	"errors"
	"fmt"
	"strconv"
)

// switchStep evaluates n's branch conditions in order and returns the target of the first true one, or of
// the default branch when none is true. It stops at the first true condition, so later ones are not
// evaluated (an unknown ${key} in them does not fail the step). The step log has each evaluated condition
// as input condition:<flowId>, its result as output result:<flowId>, and the taken flow as taken (id) and
// takenName.
func switchStep(n *Node, step *Step, vars map[string]string) (string, error) {
	for _, b := range n.Branches {
		ok := b.Default
		if !b.Default {
			step.Inputs["condition:"+b.ID] = b.Cond
			var err error
			if ok, err = evalCond(b.Cond, vars); err != nil {
				return "", fmt.Errorf("flow %s: %w", cmp.Or(b.Name, b.ID), err)
			}
			step.Outputs["result:"+b.ID] = strconv.FormatBool(ok)
		}
		if ok {
			step.Outputs["taken"] = b.ID
			if b.Name != "" {
				step.Outputs["takenName"] = b.Name
			}
			return b.Target, nil
		}
	}
	return "", errors.New("no branch was taken") // checkSwitch requires a default branch, so this does not happen
}
