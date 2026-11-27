package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const maxSteps = 1000

type Step struct {
	NodeID     string            `json:"nodeId"`
	NodeName   string            `json:"nodeName"`
	Type       string            `json:"type"`
	Inputs     map[string]string `json:"inputs"`
	Outputs    map[string]string `json:"outputs"`
	Error      string            `json:"error"`
	DurationMs int64             `json:"durationMs"`
}

type Run struct {
	ID        string    `json:"id"`
	ProcessID string    `json:"processId"`
	Status    string    `json:"status"` // ok | failed
	Error     string    `json:"error"`
	StartedAt time.Time `json:"startedAt"`
	StartedBy string    `json:"startedBy"`
	Steps     []Step    `json:"steps"`
}

// ActiveRun is a run in progress, as listed by GET /api/runs/active.
type ActiveRun struct {
	ID              string    `json:"id"`
	ProcessID       string    `json:"processId"`
	ProcessName     string    `json:"processName"`
	StartedBy       string    `json:"startedBy"`
	StartedAt       time.Time `json:"startedAt"`
	CurrentNodeID   string    `json:"currentNodeId"`
	CurrentNodeName string    `json:"currentNodeName"`
	StepCount       int       `json:"stepCount"`
}

// activeRuns holds the runs in progress; it holds at most one entry per running request.
type activeRuns struct {
	mu sync.Mutex
	m  map[string]*ActiveRun
}

func (a *activeRuns) add(r ActiveRun) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.m == nil {
		a.m = map[string]*ActiveRun{}
	}
	a.m[r.ID] = &r
}

func (a *activeRuns) step(id, nodeID, nodeName string, count int) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if r := a.m[id]; r != nil {
		r.CurrentNodeID, r.CurrentNodeName, r.StepCount = nodeID, nodeName, count
	}
}

func (a *activeRuns) remove(id string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.m, id)
}

// list returns copies, oldest first.
func (a *activeRuns) list() []ActiveRun {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := []ActiveRun{}
	for _, r := range a.m {
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID }) // run ids sort by start time
	return out
}

const maxCallDepth = 10

// runner is the state one run shares with every process it reaches through call_process:
// context, step budget (len(run.Steps)), the caller's admin flag, the secret values used so far,
// and the data of each process the run has touched. pid and vars are the process being walked.
type runner struct {
	ctx   context.Context
	s     *Store
	run   *Run
	pid   string
	vars  map[string]string
	data  map[string]map[string]string // process id -> its data; one map per process, also when it calls itself
	admin bool
	used  []string // secret values sent somewhere in this run; scrub removes them from the log and data
}

// execute walks the graph from the start node, one node at a time, until a stop node,
// an error, or maxSteps (nested call_process steps included). Each process reads and writes its own
// data; writes go to the store right after each step. admin is the role of startedBy, who started the
// run; without it run_bash_ps steps fail, also inside called processes. The run is listed in
// s.active while it executes.
func execute(ctx context.Context, s *Store, g *Graph, p Process, startedBy string, admin bool) *Run {
	run := &Run{ID: NewRunID(), ProcessID: p.ID, Status: "ok", StartedAt: time.Now().UTC(), StartedBy: startedBy, Steps: []Step{}}
	s.active.add(ActiveRun{ID: run.ID, ProcessID: p.ID, ProcessName: p.Name, StartedBy: startedBy, StartedAt: run.StartedAt})
	defer s.active.remove(run.ID)
	r := &runner{ctx: ctx, s: s, run: run, pid: p.ID, data: map[string]map[string]string{}, admin: admin}
	vars, err := r.load(p.ID)
	if err == nil {
		r.vars = vars
		err = r.walk(g, "", 0)
	}
	if err != nil {
		run.Status, run.Error = "failed", err.Error()
	}
	return run
}

// walk runs g to its stop node. prefix ("call1/" for nested runs) goes in front of every logged nodeId.
func (r *runner) walk(g *Graph, prefix string, depth int) error {
	cur := g.Nodes[g.Start]
	for {
		if len(r.run.Steps) >= maxSteps {
			return fmt.Errorf("stopped after %d steps (endless loop?)", maxSteps)
		}
		if err := r.ctx.Err(); err != nil {
			return err
		}
		t0 := time.Now()
		i := len(r.run.Steps)
		r.run.Steps = append(r.run.Steps, Step{NodeID: prefix + cur.ID, NodeName: cur.Name, Type: cur.Type, Inputs: map[string]string{}, Outputs: map[string]string{}})
		r.s.active.step(r.run.ID, prefix+cur.ID, cur.Name, len(r.run.Steps))
		var next string
		var err error
		switch {
		case cur.Type == "call_process":
			next, err = cur.Out[0], r.call(cur, prefix+cur.ID+"/", depth+1, i)
		case cur.Type == "run_bash_ps" && !r.admin:
			// Backstop for a called process that got a script after the run's permission check.
			err = errors.New("only admins may run run_bash_ps steps")
		default:
			var writes map[string]string
			next, writes, err = r.execNode(g, cur, &r.run.Steps[i])
			err = r.scrub(&r.run.Steps[i], writes, err)
			if err == nil {
				err = r.save(r.pid, writes)
			}
		}
		r.run.Steps[i].DurationMs = time.Since(t0).Milliseconds()
		if err != nil {
			r.run.Steps[i].Error = err.Error()
			return fmt.Errorf("%s %q: %w", cur.Type, label(cur), err)
		}
		if next == "" {
			return nil // stop node
		}
		cur = g.Nodes[next]
	}
}

// load returns the data of process id, read from the store on first use in this run.
func (r *runner) load(id string) (map[string]string, error) {
	if m, ok := r.data[id]; ok {
		return m, nil
	}
	m, err := r.s.LoadData(id)
	if err != nil {
		return nil, fmt.Errorf("load data of process %s: %w", id, err)
	}
	r.data[id] = m
	return m, nil
}

// save writes kv to the data of process id, in the store and in this run's copy.
func (r *runner) save(id string, kv map[string]string) error {
	if len(kv) == 0 {
		return nil
	}
	if err := r.s.MergeData(id, kv); err != nil {
		return fmt.Errorf("save data: %w", err)
	}
	maps.Copy(r.data[id], kv)
	return nil
}

// mapped resolves a validated runner:inputs or runner:outputs list against from, the data of the
// process named owner: each item dst=src (or a bare key) yields dst = from[src].
func mapped(kind, list string, from map[string]string, owner string) (map[string]string, error) {
	pairs, _ := parseMapping(list) // validated by parseBPMN
	out := map[string]string{}
	for _, p := range pairs {
		v, ok := from[p[1]]
		if !ok {
			return nil, fmt.Errorf("%s %s: the %s has no data value %s", kind, p[0], owner, p[1])
		}
		out[p[0]] = v
	}
	return out, nil
}

// call loads the current version of the process n calls and runs it inline on that process's own data.
// runner:inputs are copied into the callee's data before, runner:outputs back into the caller's data
// after it finished OK. The call step (index i) is logged before the nested steps, so it is filled in
// through its index.
func (r *runner) call(n *Node, prefix string, depth, i int) error {
	id := n.Attrs["process"]
	if depth > maxCallDepth {
		return fmt.Errorf("process calls are nested deeper than %d", maxCallDepth)
	}
	p, err := r.s.GetProcess(id)
	if errors.Is(err, ErrNotFound) {
		return fmt.Errorf("process %s does not exist", id)
	}
	if err != nil {
		return fmt.Errorf("load process %s: %w", id, err)
	}
	g, err := parseBPMN(p.XML)
	if err != nil {
		return fmt.Errorf("process %s: %w", id, err)
	}
	calleeVars, err := r.load(id)
	if err != nil {
		return err
	}
	in, err := mapped("input", n.Attrs["inputs"], r.vars, "calling process")
	if err != nil {
		return err
	}
	maps.Copy(r.run.Steps[i].Inputs, in)
	r.scrub(&r.run.Steps[i], in, nil)
	if err := r.save(id, in); err != nil {
		return err
	}
	callerPID, callerVars := r.pid, r.vars
	r.pid, r.vars = id, calleeVars
	err = r.walk(g, prefix, depth)
	r.pid, r.vars = callerPID, callerVars
	if err != nil {
		return err
	}
	out, err := mapped("output", n.Attrs["outputs"], calleeVars, "called process")
	if err != nil {
		return err
	}
	maps.Copy(r.run.Steps[i].Outputs, out)
	r.scrub(&r.run.Steps[i], out, nil)
	return r.save(r.pid, out)
}

// secret returns the value of secret name if it is bound to exactly host, the server or base URL
// the caller is about to send it to. Editors can change process settings but not the binding.
func (r *runner) secret(name, host string) (string, error) {
	m, err := r.s.LoadSecrets()
	if err != nil {
		return "", fmt.Errorf("load secrets: %w", err)
	}
	sec, ok := m[name]
	if !ok {
		return "", fmt.Errorf("secret %s does not exist", name)
	}
	if sec.Host != host {
		return "", fmt.Errorf("secret %s may only be sent to %s, not to %s", name, sec.Host, host)
	}
	r.used = append(r.used, sec.Value)
	return sec.Value, nil
}

// scrub replaces every secret value used so far in the run in the step log, the data writes and
// the error, so a server that echoes a key back cannot get it into the run log or the data.
func (r *runner) scrub(step *Step, writes map[string]string, err error) error {
	for _, sv := range r.used {
		for _, m := range []map[string]string{step.Inputs, step.Outputs, writes} {
			for k, v := range m {
				if strings.Contains(k, sv) { // a key=value line can turn an echoed key into a data key
					delete(m, k)
					continue
				}
				m[k] = strings.ReplaceAll(v, sv, "[secret]")
			}
		}
		if err != nil && strings.Contains(err.Error(), sv) {
			err = errors.New(strings.ReplaceAll(err.Error(), sv, "[secret]"))
		}
	}
	return err
}

// execNode runs one node of g, fills the step log and returns the next node id ("" at a stop)
// and the data values to write.
func (r *runner) execNode(g *Graph, n *Node, step *Step) (string, map[string]string, error) {
	ctx, vars := r.ctx, r.vars
	switch n.Type {
	case "stop":
		return "", nil, nil
	case "if", "else":
		c := n.Attrs["condition"]
		if n.Type == "else" && c == "" {
			return n.Out[0], nil, nil
		}
		step.Inputs["condition"] = c
		ok, err := evalCond(c, vars)
		if err != nil {
			return "", nil, err
		}
		step.Outputs["result"] = strconv.FormatBool(ok)
		if ok {
			return n.Out[0], nil, nil
		}
		return n.Out[1], nil, nil
	case "send_mail":
		for _, f := range []string{"to", "subject", "body"} {
			v, err := expand(n.Attrs[f], vars)
			if err != nil {
				return "", nil, fmt.Errorf("%s: %w", f, err)
			}
			step.Inputs[f] = v
		}
		cfg, err := r.smtpConfig(g.Settings)
		if err != nil {
			return "", nil, err
		}
		if err := sendMail(ctx, cfg, step.Inputs["to"], step.Inputs["subject"], step.Inputs["body"]); err != nil {
			return "", nil, err
		}
		step.Outputs["mail_status"] = "sent"
		return n.Out[0], map[string]string{"mail_status": "sent"}, nil
	case "run_bash_ps":
		step.Inputs["shell"] = n.Attrs["shell"]
		step.Inputs["script"] = n.Attrs["script"]
		res, err := runScript(ctx, n, vars)
		if res.stderr != "" {
			step.Outputs["stderr"] = res.stderr // log only, not written to data
		}
		if err != nil {
			return "", nil, err
		}
		writes := parseKV(res.stdout)
		if v := n.Attrs["outputVar"]; v != "" {
			writes[v] = strings.TrimRight(res.stdout, "\r\n")
			writes[v+"_exit"] = strconv.Itoa(res.exit)
		}
		for k, v := range writes {
			step.Outputs[k] = v
		}
		return n.Out[0], writes, nil
	case "receive_mail":
		writes, err := r.receiveMailStep(g, n, step)
		return n.Out[0], writes, err
	case "ai_prompt":
		writes, err := r.aiStep(g, n, step)
		return n.Out[0], writes, err
	default: // start
		return n.Out[0], nil, nil
	}
}
