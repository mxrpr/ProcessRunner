package main

import (
	"cmp"
	"encoding/xml"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

const (
	bpmnNS   = "http://www.omg.org/spec/BPMN/20100524/MODEL"
	runnerNS = "http://bpmn-runner/schema/1.0"
)

// Node is one process element. For if/else gateways with a condition, Out[0] is the
// "true" target and Out[1] the else target (sorted so by parseBPMN).
type Node struct {
	ID   string
	Name string
	Type string // start, webhook_start, stop, if, else, switch, send_mail, run_bash_ps, call_process, for_each,
	// receive_mail, ai_prompt, http_request, set_data, transform, wait
	Attrs map[string]string
	Out   []string
	// Branches are the outgoing flows of a switch in evaluation order, the default last; Out has their targets
	// in the same order.
	Branches []Branch
	// Inputs and Outputs are the parameter mapping from runner:io, or converted from the old attributes.
	Inputs  []ioIn
	Outputs []ioOut
}

// Branch is an outgoing flow of a switch: its runner:condition and runner:order, or the gateway's default.
type Branch struct {
	ID, Name, Target, Cond string
	Order                  int
	Default                bool
}

// ioIn is one input of an element: Source "data" (Value is a data key) or "text" (Value is a literal
// in which ${key} is expanded, except for the raw input of the element type).
type ioIn struct {
	Name   string `xml:"name,attr"`
	Source string `xml:"source,attr"`
	Value  string `xml:"value,attr"`
}

// ioOut saves output Name of an element to data key Key; an empty Key is not saved.
// "kv:<name>" is one key=value line of the output, "kv:*" (Key "*") all of them under their own names.
type ioOut struct {
	Name string `xml:"name,attr"`
	Key  string `xml:"key,attr"`
}

// input returns n's input name, or the zero value when it is not mapped.
func (n *Node) input(name string) ioIn {
	for _, in := range n.Inputs {
		if in.Name == name {
			return in
		}
	}
	return ioIn{}
}

type Graph struct {
	Nodes    map[string]*Node
	Start    string
	Settings map[string]string // runner attributes of bpmn:process (SMTP, IMAP, AI, log, timer, webhook)
	Timer    schedule          // the timer start event's schedule; nil without one
}

// secretSettings are the process settings that name a secret.
var secretSettings = []string{"smtpSecret", "imapSecret", "aiSecret", "webhookSecret"}

// Secrets returns the names of the secrets g's settings and http_request steps refer to.
func (g *Graph) Secrets() []string {
	var names []string
	for _, k := range secretSettings {
		if v := g.Settings[k]; v != "" {
			names = append(names, v)
		}
	}
	for _, n := range g.Nodes {
		if v := n.Attrs["authSecret"]; v != "" {
			names = append(names, v)
		}
	}
	return names
}

// Calls returns the ids of the processes g calls, through call_process and for_each.
func (g *Graph) Calls() []string {
	var ids []string
	for _, n := range g.Nodes {
		if n.Type == "call_process" || n.Type == "for_each" {
			ids = append(ids, n.Attrs["process"])
		}
	}
	return ids
}

func (g *Graph) HasScript() bool {
	for _, n := range g.Nodes {
		if n.Type == "run_bash_ps" {
			return true
		}
	}
	return false
}

type xmlElem struct {
	XMLName   xml.Name
	ID        string     `xml:"id,attr"`
	Name      string     `xml:"name,attr"`
	SourceRef string     `xml:"sourceRef,attr"`
	TargetRef string     `xml:"targetRef,attr"`
	Default   string     `xml:"default,attr"` // a gateway's default flow
	Attrs     []xml.Attr `xml:",any,attr"`
	Timers    []struct {
		Cycle string `xml:"http://www.omg.org/spec/BPMN/20100524/MODEL timeCycle"`
	} `xml:"http://www.omg.org/spec/BPMN/20100524/MODEL timerEventDefinition"`
	// A start event with a message definition is a webhook start.
	Messages []struct{} `xml:"http://www.omg.org/spec/BPMN/20100524/MODEL messageEventDefinition"`
	// Only runner:io is read from bpmn:extensionElements; anything else in it is ignored.
	Ext []struct {
		IO []xmlIO `xml:"http://bpmn-runner/schema/1.0 io"`
	} `xml:"http://www.omg.org/spec/BPMN/20100524/MODEL extensionElements"`
}

type xmlIO struct {
	In  []ioIn  `xml:"http://bpmn-runner/schema/1.0 in"`
	Out []ioOut `xml:"http://bpmn-runner/schema/1.0 out"`
}

type xmlDefs struct {
	XMLName   xml.Name
	Processes []struct {
		Attrs []xml.Attr `xml:",any,attr"`
		Elems []xmlElem  `xml:",any"`
	} `xml:"http://www.omg.org/spec/BPMN/20100524/MODEL process"`
}

var bpmnTypes = map[string]string{
	"startEvent":       "start",
	"endEvent":         "stop",
	"exclusiveGateway": "gateway",
	"sendTask":         "send_mail",
	"scriptTask":       "run_bash_ps",
	"callActivity":     "call_process",
	"receiveTask":      "receive_mail",
	"serviceTask":      "service",
}

// serviceKinds maps the runner:kind of a serviceTask to its type.
var serviceKinds = map[string]string{"ai": "ai_prompt", "http": "http_request", "set": "set_data", "transform": "transform",
	"wait": "wait", "foreach": "for_each"}

// ignored are BPMN children of a process that carry no behaviour.
var ignored = map[string]bool{"documentation": true, "extensionElements": true, "textAnnotation": true, "association": true}

// parseBPMN parses and validates a process; every error is meant for the user who drew it.
func parseBPMN(src string) (*Graph, error) {
	var d xmlDefs
	if err := xml.Unmarshal([]byte(src), &d); err != nil {
		return nil, fmt.Errorf("invalid XML: %w", err)
	}
	if d.XMLName.Space != bpmnNS || d.XMLName.Local != "definitions" {
		return nil, errors.New("root element must be bpmn:definitions")
	}
	if len(d.Processes) != 1 {
		return nil, fmt.Errorf("want exactly one bpmn:process, found %d", len(d.Processes))
	}
	g := &Graph{Nodes: map[string]*Node{}, Settings: runnerAttrs(d.Processes[0].Attrs)}
	if err := checkSettings(g.Settings); err != nil {
		return nil, fmt.Errorf("process settings: %w", err)
	}
	var flows []xmlElem
	defaults := map[string]string{} // gateway id -> its default flow id
	for _, e := range d.Processes[0].Elems {
		if e.XMLName.Space != bpmnNS || ignored[e.XMLName.Local] {
			continue
		}
		if e.XMLName.Local == "sequenceFlow" {
			flows = append(flows, e)
			continue
		}
		typ, ok := bpmnTypes[e.XMLName.Local]
		if !ok {
			return nil, fmt.Errorf("element %s (%s) is not supported", e.XMLName.Local, e.ID)
		}
		if e.ID == "" || g.Nodes[e.ID] != nil {
			return nil, fmt.Errorf("element %s has a missing or duplicate id %q", e.XMLName.Local, e.ID)
		}
		n := &Node{ID: e.ID, Name: e.Name, Type: typ, Attrs: runnerAttrs(e.Attrs)}
		if typ == "service" {
			if n.Type = serviceKinds[n.Attrs["kind"]]; n.Type == "" {
				return nil, fmt.Errorf("service task %s needs runner:kind ai, http, set, transform, wait or foreach", e.ID)
			}
		}
		if typ == "gateway" {
			n.Type = n.Attrs["kind"]
			if n.Type != "if" && n.Type != "else" && n.Type != "switch" {
				return nil, fmt.Errorf("exclusive gateway %s needs runner:kind \"if\", \"else\" or \"switch\"", e.ID)
			}
			defaults[n.ID] = e.Default
		}
		if typ == "start" {
			if g.Start != "" {
				return nil, errors.New("process has more than one start event")
			}
			g.Start = n.ID
			if len(e.Timers) > 0 {
				sc, err := parseSchedule(e.Timers[0].Cycle)
				if err != nil {
					return nil, fmt.Errorf("timer start %q: %w", label(n), err)
				}
				g.Timer = sc
			}
			if len(e.Messages) > 0 {
				if g.Timer != nil {
					return nil, fmt.Errorf("start event %q cannot be both a timer start and a webhook start", label(n))
				}
				n.Type = "webhook_start"
			}
		}
		var ios []xmlIO
		for _, x := range e.Ext {
			ios = append(ios, x.IO...)
		}
		if err := setIO(n, ios); err != nil {
			return nil, fmt.Errorf("%s %q: %w", n.Type, label(n), err)
		}
		g.Nodes[n.ID] = n
	}
	if g.Start == "" {
		return nil, errors.New("process has no start event")
	}
	for _, f := range flows {
		src, dst := g.Nodes[f.SourceRef], g.Nodes[f.TargetRef]
		if src == nil || dst == nil {
			return nil, fmt.Errorf("sequence flow %s must connect two supported elements", f.ID)
		}
		src.Out = append(src.Out, dst.ID)
		if src.Type == "switch" {
			a := runnerAttrs(f.Attrs)
			order, err := strconv.Atoi(cmp.Or(a["order"], "0"))
			if err != nil {
				return nil, fmt.Errorf("switch %q: order of flow %s must be a whole number, not %q", label(src), f.ID, a["order"])
			}
			src.Branches = append(src.Branches, Branch{ID: f.ID, Name: f.Name, Target: dst.ID, Cond: a["condition"],
				Order: order, Default: f.ID != "" && f.ID == defaults[src.ID]})
		}
	}
	stops := 0
	for _, n := range g.Nodes {
		if err := checkNode(g, n); err != nil {
			return nil, fmt.Errorf("%s %q: %w", n.Type, label(n), err)
		}
		if n.Type == "stop" {
			stops++
		}
	}
	if stops == 0 {
		return nil, errors.New("process has no end event")
	}
	return g, checkReachable(g)
}

func runnerAttrs(attrs []xml.Attr) map[string]string {
	m := map[string]string{}
	for _, a := range attrs {
		if a.Name.Space == runnerNS {
			m[a.Name.Local] = a.Value
		}
	}
	return m
}

var settingValues = map[string][]string{
	"smtpTLS":        {"starttls", "tls", "none", "auto"},
	"imapTLS":        {"tls", "starttls", "none"},
	"aiProvider":     {"claude", "openai"},
	"aiFallback":     {"true", "false"},
	"logEnabled":     {"true", "false"},
	"logLevel":       {"debug", "info", "warn", "error"},
	"timerEnabled":   {"true", "false"},
	"webhookEnabled": {"true", "false"},
	// A global setting only (see globalSettings), checked here with the rest.
	"serverLogLevel": {"debug", "info", "warn", "error"},
}

// checkSettings checks the format of the process settings; whether named secrets exist is checked
// on save (needs the store), and missing settings fail the step that needs them.
func checkSettings(ps map[string]string) error {
	for k, allowed := range settingValues {
		if v := ps[k]; v != "" && !slices.Contains(allowed, v) {
			return fmt.Errorf("%s must be one of %s, not %q", k, strings.Join(allowed, ", "), v)
		}
	}
	for _, k := range []string{"smtpPort", "imapPort"} {
		if err := checkInt(ps, k, 1, 65535); err != nil {
			return err
		}
	}
	if v := ps["aiBaseURL"]; v != "" {
		if u, err := url.Parse(v); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return fmt.Errorf("aiBaseURL must be an http or https URL, not %q", v)
		}
	}
	return nil
}

// checkInt checks that attrs[k], when set, is a whole number from lo to hi.
func checkInt(attrs map[string]string, k string, lo, hi int) error {
	if v := attrs[k]; v != "" {
		if t, err := strconv.Atoi(v); err != nil || t < lo || t > hi {
			return fmt.Errorf("%s must be a whole number from %d to %d", k, lo, hi)
		}
	}
	return nil
}

// checkOutputVar checks that the old attribute outputVar is set and stays a valid data key with suffix, the longest one written.
func checkOutputVar(n *Node, suffix string) error {
	if v := n.Attrs["outputVar"]; v == "" || !keyRe.MatchString(v+suffix) {
		return fmt.Errorf("outputVar %q must be 1-%d characters of A-Z a-z 0-9 _ . -", v, 64-len(suffix))
	}
	return nil
}

func label(n *Node) string {
	if n.Name != "" {
		return n.Name
	}
	return n.ID
}

// literal returns in's value when it is a text without ${key}, so that it can be checked on save.
func literal(in ioIn) (string, bool) {
	return in.Value, in.Source == "text" && !strings.Contains(in.Value, "${")
}

func wantOut(n *Node, want int) error {
	if len(n.Out) != want {
		return fmt.Errorf("needs exactly %d outgoing flow(s), has %d", want, len(n.Out))
	}
	return nil
}

func checkNode(g *Graph, n *Node) error {
	switch n.Type {
	case "stop":
		return wantOut(n, 0)
	case "start", "webhook_start", "send_mail":
		return wantOut(n, 1)
	case "run_bash_ps":
		if s := n.Attrs["shell"]; s != "" && s != "bash" && s != "pwsh" {
			return fmt.Errorf("shell must be bash or pwsh, not %q", s)
		}
		if strings.TrimSpace(n.input("script").Value) == "" {
			return errors.New("script is empty")
		}
		if err := checkInt(n.Attrs, "timeoutSec", 1, maxTimeoutSec); err != nil {
			return err
		}
		return wantOut(n, 1)
	case "receive_mail":
		if err := checkInt(n.Attrs, "timeoutSec", 1, maxTimeoutSec); err != nil {
			return err
		}
		if err := checkInt(n.Attrs, "pollSec", minPollSec, maxTimeoutSec); err != nil {
			return err
		}
		return wantOut(n, 1)
	case "ai_prompt":
		if strings.TrimSpace(n.input("prompt").Value) == "" {
			return errors.New("prompt is empty")
		}
		if err := checkInt(n.Attrs, "timeoutSec", 1, maxTimeoutSec); err != nil {
			return err
		}
		return wantOut(n, 1)
	case "http_request":
		if strings.TrimSpace(n.input("url").Value) == "" {
			return errors.New("url is empty")
		}
		if v, ok := literal(n.input("url")); ok {
			if _, err := parseHTTPURL(v); err != nil {
				return err
			}
		}
		if v, ok := literal(n.input("method")); ok {
			if _, err := httpMethod(v); err != nil {
				return err
			}
		}
		if err := checkInt(n.Attrs, "timeoutSec", 1, maxHTTPTimeoutSec); err != nil {
			return err
		}
		return wantOut(n, 1)
	case "set_data":
		return wantOut(n, 1)
	case "transform":
		if n.input("value").Name == "" {
			return errors.New("input value is not set")
		}
		if err := checkTransform(n.Attrs); err != nil {
			return err
		}
		return wantOut(n, 1)
	case "wait":
		sec, until := n.input("seconds"), n.input("until")
		if (sec.Name == "") == (until.Name == "") {
			return errors.New("set exactly one of the inputs seconds and until")
		}
		if v, ok := literal(sec); ok {
			if _, err := parseWaitSeconds(v); err != nil {
				return err
			}
		}
		if v, ok := literal(until); ok {
			if _, err := parseClock(v); err != nil {
				return err
			}
		}
		return wantOut(n, 1)
	case "call_process":
		// Whether the process exists is checked on save (needs the store) and again when the step runs.
		if !idRe.MatchString(n.Attrs["process"]) {
			return fmt.Errorf("process must be a process id (1-64 characters of a-z 0-9 -), not %q", n.Attrs["process"])
		}
		return wantOut(n, 1)
	case "switch":
		return checkSwitch(n)
	case "for_each":
		if !idRe.MatchString(n.Attrs["process"]) {
			return fmt.Errorf("process must be a process id (1-64 characters of a-z 0-9 -), not %q", n.Attrs["process"])
		}
		if n.input("items").Name == "" {
			return errors.New("input items is not set")
		}
		for _, k := range []string{"itemKey", "indexKey"} {
			if v, ok := n.Attrs[k]; ok && !keyRe.MatchString(v) {
				return fmt.Errorf("%s %q must be 1-64 characters of A-Z a-z 0-9 _ . -", k, v)
			}
		}
		if cmp.Or(n.Attrs["itemKey"], "item") == cmp.Or(n.Attrs["indexKey"], "index") {
			return errors.New("itemKey and indexKey must differ")
		}
		if err := checkInt(n.Attrs, "maxItems", 1, maxForEachItems); err != nil {
			return err
		}
		return wantOut(n, 1)
	case "if", "else":
		if n.Type == "else" && n.input("condition").Value == "" {
			return wantOut(n, 1)
		}
		if _, err := parseCond(n.input("condition").Value); err != nil {
			return err
		}
		if err := wantOut(n, 2); err != nil {
			return err
		}
		a, b := g.Nodes[n.Out[0]].Type == "else", g.Nodes[n.Out[1]].Type == "else"
		if a == b {
			return errors.New("exactly one of the two outgoing flows must go to an else element")
		}
		if a {
			n.Out[0], n.Out[1] = n.Out[1], n.Out[0]
		}
	}
	return nil
}

// checkSwitch checks a switch on save and puts its branches (and Out) in evaluation order: by order, ties
// in document order, the default last.
func checkSwitch(n *Node) error {
	if len(n.Out) < 2 {
		return fmt.Errorf("needs at least 2 outgoing flows, has %d", len(n.Out))
	}
	defaults := 0
	for _, b := range n.Branches {
		name := cmp.Or(b.Name, b.ID)
		switch {
		case b.Default && b.Cond != "":
			return fmt.Errorf("the default flow %s must not have a condition", name)
		case b.Default:
			defaults++
		case b.Cond == "":
			return fmt.Errorf("flow %s needs a condition, or must be the default flow", name)
		default:
			if _, err := parseCond(b.Cond); err != nil {
				return fmt.Errorf("flow %s: %w", name, err)
			}
		}
	}
	if defaults != 1 {
		return errors.New("exactly one outgoing flow must be the default flow (the gateway's default attribute)")
	}
	slices.SortStableFunc(n.Branches, func(a, b Branch) int {
		if a.Default != b.Default {
			if a.Default {
				return 1
			}
			return -1
		}
		return cmp.Compare(a.Order, b.Order)
	})
	for i, b := range n.Branches {
		n.Out[i] = b.Target
	}
	return nil
}

// parseMapping parses an old call_process runner:inputs or runner:outputs list: comma-separated items
// "dst=src", or a bare "key" for key=key. Each target may appear once. "" is no mapping.
func parseMapping(list string) ([][2]string, error) {
	var pairs [][2]string
	if strings.TrimSpace(list) == "" {
		return pairs, nil
	}
	seen := map[string]bool{}
	for _, item := range strings.Split(list, ",") {
		dst, src, ok := strings.Cut(item, "=")
		dst, src = strings.TrimSpace(dst), strings.TrimSpace(src)
		if !ok {
			src = dst
		}
		if !keyRe.MatchString(dst) || !keyRe.MatchString(src) {
			return nil, fmt.Errorf("item %q must be key=key or key, with keys of 1-64 characters of A-Z a-z 0-9 _ . -", strings.TrimSpace(item))
		}
		if seen[dst] {
			return nil, fmt.Errorf("%s is set twice", dst)
		}
		seen[dst] = true
		pairs = append(pairs, [2]string{dst, src})
	}
	return pairs, nil
}

func checkReachable(g *Graph) error {
	seen := map[string]bool{g.Start: true}
	queue := []string{g.Start}
	for len(queue) > 0 {
		n := g.Nodes[queue[0]]
		queue = queue[1:]
		for _, id := range n.Out {
			if !seen[id] {
				seen[id] = true
				queue = append(queue, id)
			}
		}
	}
	for id, n := range g.Nodes {
		if !seen[id] {
			return fmt.Errorf("%s %q cannot be reached from the start event", n.Type, label(n))
		}
	}
	return nil
}
