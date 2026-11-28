package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"strconv"
	"strings"
)

const (
	defaultForEachItems = 100
	maxForEachItems     = 1000
)

// forEach runs the process n calls once per item of its items input, each time like call_process: the extra
// inputs, the item (callee key itemKey) and its index (indexKey) are written into the callee's data first,
// and its steps are logged under prefix<i>/. After each iteration collect:<key> appends the callee's value of
// key (null when it has none); after the last one the user-named outputs are copied back (last value wins).
// A failing iteration fails the step. With no items nothing runs: count is 0, every collect: is [] and the
// user-named outputs are not copied.
func (r *runner) forEach(n *Node, prefix string, depth, i int) error {
	id := n.Attrs["process"]
	g, calleeVars, in, admin, err := r.callee(n, depth, i)
	if err != nil {
		return err
	}
	items, err := splitItems(in["items"], n.Attrs["separator"], intAttr(n.Attrs, "maxItems", defaultForEachItems))
	if err != nil {
		return err
	}
	delete(in, "items")
	itemKey, indexKey := cmp.Or(n.Attrs["itemKey"], "item"), cmp.Or(n.Attrs["indexKey"], "index")
	collect := map[string][]any{}
	for _, o := range n.Outputs {
		if k, ok := strings.CutPrefix(o.Name, "collect:"); ok {
			collect[k] = []any{}
		}
	}
	results := map[string]string{}
	for k, item := range items {
		kv := maps.Clone(in)
		kv[itemKey], kv[indexKey] = item, strconv.Itoa(k)
		if err := r.nested(g, id, admin, calleeVars, kv, prefix+strconv.Itoa(k)+"/", depth, i); err != nil {
			return fmt.Errorf("item %d: %w", k, err)
		}
		for key := range collect {
			v, ok := calleeVars[key]
			if ok {
				collect[key] = append(collect[key], v)
			} else {
				collect[key] = append(collect[key], nil)
			}
		}
	}
	if len(items) > 0 {
		if results, err = calleeOutputs(n, calleeVars); err != nil {
			return err
		}
	}
	results["count"] = strconv.Itoa(len(items))
	for key, vs := range collect {
		b, err := json.Marshal(vs)
		if err != nil {
			return err
		}
		results["collect:"+key] = string(b)
	}
	return r.copyBack(n, results, i)
}

// splitItems splits the items input. With separator "" or "auto": a JSON array gives its elements (a string as
// it is, anything else as compact JSON); other text is split on newlines when it has one, else on commas.
// Another separator splits on exactly that text. Split items are trimmed and empty ones dropped. More than max
// items is an error.
func splitItems(s, separator string, max int) ([]string, error) {
	var items []string
	auto := separator == "" || separator == "auto"
	if t := strings.TrimSpace(s); auto && strings.HasPrefix(t, "[") {
		if v, err := decodeJSON([]byte(t)); err == nil {
			if arr, ok := v.([]any); ok {
				for _, e := range arr {
					str, err := jsonString(e)
					if err != nil {
						return nil, err
					}
					items = append(items, str)
				}
				return checkItems(items, max)
			}
		}
	}
	if auto {
		separator = ","
		if strings.Contains(s, "\n") {
			separator = "\n"
		}
	}
	for _, part := range strings.Split(s, separator) {
		if part = strings.TrimSpace(part); part != "" {
			items = append(items, part)
		}
	}
	return checkItems(items, max)
}

func checkItems(items []string, max int) ([]string, error) {
	if len(items) > max {
		return nil, fmt.Errorf("items has %d items, more than maxItems %d", len(items), max)
	}
	return items, nil
}
