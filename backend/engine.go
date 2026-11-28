package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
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
	Status    string    `json:"status"` // running (stored at the start, see executeStart) | ok | failed
	Error     string    `json:"error"`
	StartedAt time.Time `json:"startedAt"`
	StartedBy string    `json:"startedBy"`
	// Version is the process version that ran; runs recorded before versions existed have none.
	Version int    `json:"version,omitempty"`
	Steps   []Step `json:"steps"`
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
// context, step budget (len(run.Steps)), the secret values used so far,
// and the data of each process the run has touched. pid, vars and log are the process being walked.
type runner struct {
	ctx  context.Context
	s    *Store
	run  *Run
	pid  string
	vars map[string]string
	log  *slog.Logger                 // the process log of pid (its own settings), every line tagged with the run id
	data map[string]map[string]string // process id -> its data; one map per process, also when it calls itself
	// admin: the process being walked may run scripts. It starts as the right of the user the run runs as
	// and is lowered, never raised, on the way into called processes (callee).
	admin bool
	// adminAt reports whether the user who saved a process version at a time is an admin now (Auth.adminAt).
	adminAt func(user, at string) bool
	used    []string // secret values sent somewhere in this run; scrub removes them from the log and data
	// start are the results of the webhook start that started the run; the first webhook_start step (the
	// run's own start, never one of a called process) takes them.
	start map[string]string
}

// execute walks the graph from the start node, one node at a time, until a stop node,
// an error, or maxSteps (nested call_process steps included). Each process reads and writes its own
// data; writes go to the store right after each step. admin is the role of the user the run runs as
// (canRun); without it run_bash_ps steps fail and the run does not enter a called process that reaches one,
// which costs a non-admin run one read of each process below the callee per call step. A called process
// keeps the admin right only if adminAt says that the user who last saved it is an admin now. The run is
// listed in s.active while it executes, and stored with status running from its start. Start and finish
// go to the system log and to the process log.
func execute(ctx context.Context, s *Store, g *Graph, p Process, startedBy string, admin bool, adminAt func(user, at string) bool) *Run {
	return executeStart(ctx, s, g, p, NewRunID(), startedBy, admin, adminAt, nil)
}

// executeStart is execute for a run whose id the caller needs before it ends, with the results of the
// webhook start (nil for any other run): its mapped outputs are written like those of any step.
func executeStart(ctx context.Context, s *Store, g *Graph, p Process, id, startedBy string, admin bool,
	adminAt func(user, at string) bool, start map[string]string) *Run {
	run := &Run{ID: id, ProcessID: p.ID, Status: "running", StartedAt: time.Now().UTC(), StartedBy: startedBy,
		Version: p.CurrentVersion, Steps: []Step{}}
	s.active.add(ActiveRun{ID: run.ID, ProcessID: p.ID, ProcessName: p.Name, StartedBy: startedBy, StartedAt: run.StartedAt})
	defer s.active.remove(run.ID)
	// Stored now, so a restart does not lose the run (NewStore marks a leftover one failed); the caller's
	// SaveRun of the result replaces the row. A failed insert does not stop the run: only its row is late.
	if err := s.SaveRun(run); err != nil {
		slog.Error("save started run", "run", run.ID, "process", p.ID, "err", err)
	}
	run.Status = "ok"
	r := &runner{ctx: withOutbound(ctx, s), s: s, run: run, pid: p.ID, data: map[string]map[string]string{}, admin: admin, adminAt: adminAt, start: start}
	ps, err := r.settings(g)
	r.log = processLogger(s, p.ID, run.ID, ps) // without settings (err): the default log, and the run fails
	slog.Info("run started", "run", run.ID, "process", p.ID, "startedBy", startedBy)
	r.log.Info("run started", "startedBy", startedBy)
	if err == nil {
		r.vars, err = r.load(p.ID)
	}
	if err == nil {
		err = r.walk(g, "", 0)
	}
	level := slog.LevelInfo
	if err != nil {
		run.Status, run.Error = "failed", r.clean(err.Error())
		level = slog.LevelError
	}
	d := time.Since(run.StartedAt)
	slog.Info("run finished", "run", run.ID, "process", p.ID, "startedBy", startedBy, "status", run.Status, "duration", d)
	r.log.Log(context.Background(), level, "run finished", "status", run.Status, "duration", d, "steps", len(run.Steps), "error", run.Error)
	return run
}

// stepLog returns the process log for one step: node (with the call prefix, as in the run log) and type.
func (r *runner) stepLog(step *Step) *slog.Logger {
	return r.log.With("node", step.NodeID, "type", step.Type)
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
		log := r.stepLog(&r.run.Steps[i])
		log.Debug("step started")
		var next string
		var err error
		switch {
		case cur.Type == "call_process":
			next, err = cur.Out[0], r.call(cur, prefix+cur.ID+"/", depth+1, i)
		case cur.Type == "for_each":
			next, err = cur.Out[0], r.forEach(cur, prefix+cur.ID+"/", depth+1, i)
		case cur.Type == "run_bash_ps" && !r.admin:
			// Backstop for a process that got a script after canRun or callee checked it.
			err = errors.New("only admins may run run_bash_ps steps")
		default:
			var writes map[string]string
			next, writes, err = r.execNode(g, cur, &r.run.Steps[i])
			err = r.scrub(&r.run.Steps[i], writes, err)
			if err == nil {
				err = r.save(r.pid, writes)
			}
		}
		st := &r.run.Steps[i] // nested calls append steps, so take the pointer only now
		st.DurationMs = time.Since(t0).Milliseconds()
		// Inputs and outputs are scrubbed above; they are only known once the step has run.
		if err != nil {
			st.Error = r.clean(err.Error())
			log.Error("step failed", "error", st.Error, "inputs", st.Inputs, "outputs", st.Outputs, "durationMs", st.DurationMs)
			return fmt.Errorf("%s %q: %w", cur.Type, label(cur), err)
		}
		log.Debug("step finished", "inputs", st.Inputs, "outputs", st.Outputs, "durationMs", st.DurationMs)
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

// call runs the current version of the process n calls inline, on that process's own data.
// Its inputs are copied into the callee's data (input name = callee key) before, its mapped outputs
// (output name = callee key) back into the caller's data after it finished OK; nothing of a list is
// copied when one of its values is missing. The call step (index i) is logged before the nested steps, so it
// is filled in through its index.
func (r *runner) call(n *Node, prefix string, depth, i int) error {
	id := n.Attrs["process"]
	g, calleeVars, in, admin, err := r.callee(n, depth, i)
	if err != nil {
		return err
	}
	if err := r.nested(g, id, admin, calleeVars, in, prefix, depth, i); err != nil {
		return err
	}
	results, err := calleeOutputs(n, calleeVars)
	if err != nil {
		return err
	}
	return r.copyBack(n, results, i)
}

// callee loads the current version of the process n calls (call_process or for_each) at depth and its data,
// and resolves n's inputs from the caller's data, logged on step i. admin is the right the callee is walked
// with: the caller's, and only if the callee's last saver is an admin now. So the admin right never passes
// through a process a non-admin saved last, who could have pointed its calls at an admin's script process.
// Without the right, a callee that reaches a run_bash_ps step is not entered at all: its inputs must not
// get into data that a script reads later.
func (r *runner) callee(n *Node, depth, i int) (g *Graph, calleeVars, in map[string]string, admin bool, err error) {
	id := n.Attrs["process"]
	if depth > maxCallDepth {
		return nil, nil, nil, false, fmt.Errorf("process calls are nested deeper than %d", maxCallDepth)
	}
	p, err := r.s.GetProcess(id)
	if errors.Is(err, ErrNotFound) {
		return nil, nil, nil, false, fmt.Errorf("process %s does not exist", id)
	}
	if err != nil {
		return nil, nil, nil, false, fmt.Errorf("load process %s: %w", id, err)
	}
	if g, err = parseBPMN(p.XML); err != nil {
		return nil, nil, nil, false, fmt.Errorf("process %s: %w", id, err)
	}
	if admin = r.admin && r.adminAt(p.SavedBy, p.SavedAt); !admin {
		script, err := reachesScript(r.s, g)
		if err != nil {
			return nil, nil, nil, false, fmt.Errorf("check process %s for scripts: %w", id, err)
		}
		if script {
			why := "the run has no admin rights"
			if r.admin {
				why = fmt.Sprintf("it was last saved by %q, who is not an admin", p.SavedBy)
			}
			return nil, nil, nil, false, fmt.Errorf("only admins may run run_bash_ps steps: process %s reaches one and %s", id, why)
		}
	}
	if calleeVars, err = r.load(id); err != nil {
		return nil, nil, nil, false, err
	}
	if in, err = resolveInputs(n, r.vars, "calling process"); err != nil {
		return nil, nil, nil, false, err
	}
	maps.Copy(r.run.Steps[i].Inputs, in)
	r.scrub(&r.run.Steps[i], in, nil)
	return g, calleeVars, in, admin, nil
}

// nested writes in into the data of process id, then walks its graph g on that data (calleeVars) with
// prefix in front of the node ids and with the right admin (see callee), and switches back to the caller.
// Enter and leave go to the caller's process log, on step i.
func (r *runner) nested(g *Graph, id string, admin bool, calleeVars, in map[string]string, prefix string, depth, i int) error {
	if err := r.save(id, in); err != nil {
		return err
	}
	ps, err := r.settings(g)
	if err != nil {
		return err
	}
	log := r.stepLog(&r.run.Steps[i])
	log.Info(r.run.Steps[i].Type+" entered", "process", id)
	callerPID, callerVars, callerLog, callerAdmin := r.pid, r.vars, r.log, r.admin
	r.pid, r.vars, r.log, r.admin = id, calleeVars, processLogger(r.s, id, r.run.ID, ps), admin
	err = r.walk(g, prefix, depth)
	r.pid, r.vars, r.log, r.admin = callerPID, callerVars, callerLog, callerAdmin
	status := "ok"
	if err != nil {
		status = "failed"
	}
	log.Info(r.run.Steps[i].Type+" left", "process", id, "status", status)
	return err
}

// calleeOutputs returns the callee's data value of each mapped user-named output of n (by output name); a
// missing value fails the step, so nothing is copied.
func calleeOutputs(n *Node, calleeVars map[string]string) (map[string]string, error) {
	res := map[string]string{}
	for _, o := range n.Outputs {
		// Fixed outputs (count) and prefixed ones (collect:) are not callee keys; a data key has no ":".
		if o.Key == "" || slices.Contains(ioSpecs[n.Type].out, o.Name) || strings.Contains(o.Name, ":") {
			continue
		}
		v, ok := calleeVars[o.Name]
		if !ok {
			return nil, fmt.Errorf("output %s: the called process has no data value %s", o.Key, o.Name)
		}
		res[o.Name] = v
	}
	return res, nil
}

// copyBack writes n's mapped outputs of results into the caller's data and logs them on step i.
func (r *runner) copyBack(n *Node, results map[string]string, i int) error {
	out := mapOutputs(n, results, nil)
	maps.Copy(r.run.Steps[i].Outputs, out)
	r.scrub(&r.run.Steps[i], out, nil)
	return r.save(r.pid, out)
}

// settings returns the settings g runs with: its own and the global ones, read now, so a change on the
// Settings page reaches the next step. The mail, AI and log code reads settings only through here.
func (r *runner) settings(g *Graph) (map[string]string, error) {
	global, err := r.s.LoadSettings()
	if err != nil {
		return nil, fmt.Errorf("load settings: %w", err)
	}
	return resolveSettings(g.Settings, global), nil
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

// clean replaces every secret value used so far in the run in s, for text that goes into a log.
func (r *runner) clean(s string) string {
	for _, sv := range r.used {
		s = strings.ReplaceAll(s, sv, "[secret]")
	}
	return s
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
// and the data values to write: the mapped outputs only.
func (r *runner) execNode(g *Graph, n *Node, step *Step) (string, map[string]string, error) {
	if n.Type == "stop" {
		return "", nil, nil
	}
	in, err := resolveInputs(n, r.vars, "process")
	if err != nil {
		return "", nil, err
	}
	maps.Copy(step.Inputs, in)
	var results, kv map[string]string
	switch n.Type {
	case "if", "else":
		c := in["condition"]
		if n.Type == "else" && c == "" {
			return n.Out[0], nil, nil
		}
		ok, err := evalCond(c, r.vars)
		if err != nil {
			return "", nil, err
		}
		step.Outputs["result"] = strconv.FormatBool(ok) // log only
		if ok {
			return n.Out[0], nil, nil
		}
		return n.Out[1], nil, nil
	case "switch":
		next, err := switchStep(n, step, r.vars)
		return next, nil, err
	case "send_mail":
		cfg, err := r.smtpConfig(g)
		if err != nil {
			return "", nil, err
		}
		if err := sendMail(r.ctx, cfg, in["to"], in["subject"], in["body"]); err != nil {
			return "", nil, err
		}
		results = map[string]string{"status": "sent"}
	case "run_bash_ps":
		results, kv, err = r.scriptStep(n, step, in)
	case "receive_mail":
		results, err = r.receiveMailStep(g, n, step, in)
	case "ai_prompt":
		results, kv, err = r.aiStep(g, n, step, in)
	case "http_request":
		results, err = r.httpStep(n, in)
	case "set_data":
		// Implicit outputs: each input is written to the data key of its name.
		maps.Copy(step.Outputs, in)
		return n.Out[0], in, nil
	case "transform":
		var v string
		v, err = transform(n.Attrs, in["value"])
		results = map[string]string{"result": v}
	case "wait":
		results, err = waitStep(r.ctx, in)
	case "webhook_start":
		results, r.start = r.start, nil
	default: // start
		return n.Out[0], nil, nil
	}
	if err != nil {
		return "", nil, err
	}
	writes := mapOutputs(n, results, kv)
	maps.Copy(step.Outputs, writes)
	return n.Out[0], writes, nil
}

// scriptStep runs a run_bash_ps step. Its extra inputs go into the env as RUNNER_<NAME>, over a data
// value with the same env name.
func (r *runner) scriptStep(n *Node, step *Step, in map[string]string) (map[string]string, map[string]string, error) {
	if _, ok := step.Inputs["shell"]; !ok {
		step.Inputs["shell"] = n.Attrs["shell"]
	}
	extra := map[string]string{}
	for k, v := range in {
		if k != "script" {
			extra[k] = r.clean(v) // secret values never go into script env vars
		}
	}
	res, err := runScript(r.ctx, n, in["script"], scriptEnv(r.vars, extra))
	if res.stderr != "" {
		step.Outputs["stderr"] = res.stderr // always in the step log; written to data only when mapped
		stderr := r.clean(res.stderr)       // before the cut, so a cut cannot leave half a secret
		r.stepLog(step).Warn("script wrote to stderr", "stderr", stderr[:min(len(stderr), maxLogStderr)])
	}
	if err == nil && res.exit != 0 {
		r.stepLog(step).Warn("script exit code is not 0", "exit", res.exit)
	}
	if err != nil {
		return nil, nil, err
	}
	results := map[string]string{"stdout": strings.TrimRight(res.stdout, "\r\n"), "stderr": res.stderr,
		"exitCode": strconv.Itoa(res.exit)}
	return results, parseKV(res.stdout), nil
}
