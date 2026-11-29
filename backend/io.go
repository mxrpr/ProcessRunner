package main

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// ioSpec lists the parameters of an element type (README "Parameters"; the editor has the same list
// in runner-types.ts).
type ioSpec struct {
	in, out []string
	// raw is the input passed on as written, without ${key} expansion and only from text: the script
	// (data reaches it through env vars) and the condition (evalCond expands each operand).
	raw string
	// extraIn: user-named inputs: env vars of a script, callee data keys of a call or for_each, the declared
	// return values of a stop (editor only: a stop resolves no inputs).
	extraIn bool
	// extraOut: user-named outputs: callee data keys of a call or for_each, the declared parameters of a start
	// (editor only: a plain or timer start writes no outputs).
	extraOut bool
	kv       bool // kv:<name> and kv:* outputs from the key=value lines of the output text
	// outPrefixes are user-named outputs <prefix><name> picked from the result (json: and header: of
	// http_request and webhook_start, the latter's query:, for_each's collect:).
	outPrefixes []string
	// lines is the input in which data must not add a line (the headers of http_request): its text is
	// expanded line by line (expandHeaders), and a data value must be exactly one line.
	lines string
	// assign: each input is written to the data key of its name, in order (later inputs see the earlier
	// values), with the extra source calc. No mapped outputs.
	assign bool
}

var ioSpecs = map[string]ioSpec{
	// The parameters a process expects and the values it returns, declared for the editor (README "Parameters").
	"start":        {extraOut: true},
	"stop":         {extraIn: true},
	"if":           {in: []string{"condition"}, raw: "condition"},
	"else":         {in: []string{"condition"}, raw: "condition"},
	"send_mail":    {in: []string{"to", "subject", "body"}, out: []string{"status"}},
	"run_bash_ps":  {in: []string{"script"}, out: []string{"stdout", "stderr", "exitCode"}, raw: "script", extraIn: true, kv: true},
	"receive_mail": {in: []string{"from", "subject"}, out: []string{"from", "subject", "body", "date"}},
	"ai_prompt":    {in: []string{"system", "prompt"}, out: []string{"reply"}, kv: true},
	"call_process": {extraIn: true, extraOut: true},
	"for_each": {in: []string{"items"}, out: []string{"count"}, extraIn: true, extraOut: true,
		outPrefixes: []string{"collect:"}},
	"http_request": {in: []string{"url", "method", "headers", "body"}, out: []string{"status", "body"},
		lines: "headers", outPrefixes: []string{"json:", "header:"}},
	"set_data":  {extraIn: true, assign: true},
	"transform": {in: []string{"value"}, out: []string{"result"}},
	"wait":      {in: []string{"seconds", "until"}, out: []string{"waitedSec"}},
	// The outputs come from the request that started the run (webhook.go); any other run writes none.
	"webhook_start": {out: []string{"body", "method"}, outPrefixes: []string{"json:", "header:", "query:"}},
}

// setIO sets n's parameter mapping from its runner:io elements, or converts the old attributes when it
// has none (the new form wins when both are present), and checks it.
func setIO(n *Node, ios []xmlIO) error {
	if len(ios) == 0 {
		if err := legacyIO(n); err != nil {
			return err
		}
	}
	for _, io := range ios {
		n.Inputs, n.Outputs = append(n.Inputs, io.In...), append(n.Outputs, io.Out...)
	}
	return checkIO(n)
}

// legacyIO converts the attributes of a process saved before runner:io so that it runs as before
// (README "Conversion"). Text attributes become text inputs; the outputs are the data values the
// element used to write. The old attribute checks stay, with their messages.
func legacyIO(n *Node) error {
	for _, f := range ioSpecs[n.Type].in {
		if v, ok := n.Attrs[f]; ok {
			n.Inputs = append(n.Inputs, ioIn{Name: f, Source: "text", Value: v})
		}
	}
	out := func(name, key string) { n.Outputs = append(n.Outputs, ioOut{Name: name, Key: key}) }
	v := n.Attrs["outputVar"]
	switch n.Type {
	case "send_mail":
		out("status", "mail_status")
	case "run_bash_ps":
		if v != "" {
			// v+"_exit" is also written, so it must be a valid key too.
			if !keyRe.MatchString(v + "_exit") {
				return fmt.Errorf("outputVar %q must be 1-59 characters of A-Z a-z 0-9 _ . -", v)
			}
			out("stdout", v)
			out("exitCode", v+"_exit")
		}
		out("kv:*", "*") // scripts always wrote their key=value lines
	case "ai_prompt":
		if err := checkOutputVar(n, ""); err != nil {
			return err
		}
		out("reply", v)
		out("kv:*", "*")
	case "receive_mail":
		if err := checkOutputVar(n, "_subject"); err != nil {
			return err
		}
		for _, f := range []string{"from", "subject", "body", "date"} {
			out(f, v+"_"+f)
		}
	case "call_process":
		ins, err := parseMapping(n.Attrs["inputs"])
		if err != nil {
			return fmt.Errorf("inputs: %w", err)
		}
		outs, err := parseMapping(n.Attrs["outputs"])
		if err != nil {
			return fmt.Errorf("outputs: %w", err)
		}
		for _, p := range ins {
			n.Inputs = append(n.Inputs, ioIn{Name: p[0], Source: "data", Value: p[1]})
		}
		for _, p := range outs {
			out(p[1], p[0])
		}
	}
	return nil
}

// checkIO checks n's mapping on save: known or valid parameter names, each set once, valid data keys.
func checkIO(n *Node) error {
	sp := ioSpecs[n.Type]
	seen := map[string]bool{}
	for _, in := range n.Inputs {
		switch {
		case seen[in.Name]:
			return fmt.Errorf("input %s is set twice", in.Name)
		case !slices.Contains(sp.in, in.Name) && !(sp.extraIn && keyRe.MatchString(in.Name)):
			if sp.extraIn {
				return fmt.Errorf("input name %q must be 1-64 characters of A-Z a-z 0-9 _ . -", in.Name)
			}
			return fmt.Errorf("has no input %q", in.Name)
		case in.Source == "text":
		case in.Source == "data" && in.Name == sp.raw:
			return fmt.Errorf("input %s must be text, not a data key", in.Name)
		case in.Source == "data" && !keyRe.MatchString(in.Value):
			return fmt.Errorf("input %s: data key %q must be 1-64 characters of A-Z a-z 0-9 _ . -", in.Name, in.Value)
		case in.Source == "calc" && sp.assign:
			if _, err := parseCalc(in.Value); err != nil {
				return fmt.Errorf("input %s: %w", in.Name, err)
			}
		case in.Source != "data" && sp.assign:
			return fmt.Errorf("input %s: source must be data, text or calc, not %q", in.Name, in.Source)
		case in.Source != "data":
			return fmt.Errorf("input %s: source must be data or text, not %q", in.Name, in.Source)
		}
		seen[in.Name] = true
	}
	seen, keys := map[string]bool{}, map[string]bool{}
	for _, o := range n.Outputs {
		kvName, isKV := strings.CutPrefix(o.Name, "kv:")
		prefixed := slices.ContainsFunc(sp.outPrefixes, func(p string) bool {
			rest, ok := strings.CutPrefix(o.Name, p)
			return ok && keyRe.MatchString(rest)
		})
		switch {
		// A call may copy one callee key to several caller keys (old runner:outputs allowed it).
		case seen[o.Name] && n.Type != "call_process":
			return fmt.Errorf("output %s is set twice", o.Name)
		case isKV && sp.kv && kvName == "*":
			if o.Key != "*" && o.Key != "" {
				return fmt.Errorf("output kv:* can only be saved to *, not to %q", o.Key)
			}
		case slices.Contains(sp.out, o.Name), isKV && sp.kv && keyRe.MatchString(kvName),
			!isKV && sp.extraOut && keyRe.MatchString(o.Name), prefixed:
			if o.Key != "" && !keyRe.MatchString(o.Key) {
				return fmt.Errorf("output %s: data key %q must be 1-64 characters of A-Z a-z 0-9 _ . -", o.Name, o.Key)
			}
			if keys[o.Key] {
				return fmt.Errorf("data key %s is the target of two outputs", o.Key)
			}
			keys[o.Key] = o.Key != ""
		default:
			return fmt.Errorf("has no output %q", o.Name)
		}
		seen[o.Name] = true
	}
	return nil
}

// resolveInputs returns the value of each input of n: a data value of vars (owner names the process
// that holds them, for the error), the text with ${key} expanded (the raw input as written), or a calc
// result. For an assign type (set_data) each input sees the values of the inputs before it.
func resolveInputs(n *Node, vars map[string]string, owner string) (map[string]string, error) {
	sp := ioSpecs[n.Type]
	raw := sp.raw
	if sp.assign {
		vars = maps.Clone(vars)
	}
	m := map[string]string{}
	for _, in := range n.Inputs {
		switch {
		case in.Source == "data":
			v, ok := vars[in.Value]
			if !ok {
				return nil, fmt.Errorf("input %s: the %s has no data value %s", in.Name, owner, in.Value)
			}
			if in.Name == sp.lines && (strings.ContainsAny(v, "\r\n") || strings.TrimSpace(v) == "") {
				return nil, fmt.Errorf("input %s: the data value %s must be exactly one Name: value line", in.Name, in.Value)
			}
			m[in.Name] = v
		case in.Name == sp.lines:
			v, err := expandHeaders(in.Value, vars)
			if err != nil {
				return nil, err
			}
			m[in.Name] = v
		case in.Name == raw:
			m[in.Name] = in.Value
		case in.Source == "calc":
			v, err := calc(in.Value, vars)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", in.Name, err)
			}
			m[in.Name] = v
		default:
			v, err := expand(in.Value, vars)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", in.Name, err)
			}
			m[in.Name] = v
		}
		if sp.assign {
			vars[in.Name] = m[in.Name]
		}
	}
	return m, nil
}

// mapOutputs returns the data writes of n's mapped outputs from its named results and its key=value
// lines kv. kv:* goes first, so an explicitly mapped output wins over a line with the same key.
// An output the step did not produce (a kv:<name> line that was not printed) is not written.
func mapOutputs(n *Node, results, kv map[string]string) map[string]string {
	w := map[string]string{}
	for _, o := range n.Outputs {
		if o.Name == "kv:*" && o.Key == "*" {
			maps.Copy(w, kv)
		}
	}
	for _, o := range n.Outputs {
		name, isKV := strings.CutPrefix(o.Name, "kv:")
		src := results
		if isKV {
			src = kv
		}
		if v, ok := src[name]; ok && o.Key != "" && o.Name != "kv:*" {
			w[o.Key] = v
		}
	}
	return w
}
