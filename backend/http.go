package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	defaultHTTPTimeoutSec = 30
	maxHTTPTimeoutSec     = 300
	maxHTTPRead           = 1 << 20 // bytes of a response read; json: outputs see these, body keeps maxOutput
	maxRedirects          = 10      // as net/http's default policy
)

var httpMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "HEAD"}

// httpMethod returns the method input in upper case, GET when it is empty.
func httpMethod(s string) (string, error) {
	m := strings.ToUpper(cmp.Or(strings.TrimSpace(s), "GET"))
	if !slices.Contains(httpMethods, m) {
		return "", fmt.Errorf("method must be one of %s, not %q", strings.Join(httpMethods, " "), s)
	}
	return m, nil
}

func parseHTTPURL(s string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("url must be an http or https URL, not %q", s)
	}
	return u, nil
}

// origin is what an http_request auth secret is bound to: scheme://host[:port] of u in lower case, with the
// port only when the URL has one and without a path. A secret bound to an AI base URL without a path
// (https://api.anthropic.com) works for both.
func origin(u *url.URL) string {
	return strings.ToLower(u.Scheme + "://" + u.Host)
}

// expandHeaders expands ${key} in each line of the headers text on its own and refuses a value with a line
// break, so data (say from a webhook request) cannot add a header line of its own. resolveInputs calls it
// for the headers input instead of expanding the whole text, and holds the rule for a headers data value.
func expandHeaders(text string, vars map[string]string) (string, error) {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		v, err := expand(line, vars)
		if err != nil {
			return "", fmt.Errorf("headers: %w", err)
		}
		if strings.ContainsAny(v, "\r\n") {
			return "", fmt.Errorf("headers: a data value in line %d contains a line break", i+1)
		}
		lines[i] = v
	}
	return strings.Join(lines, "\n"), nil
}

// parseHeaders parses the headers input: one "Name: value" per line, empty lines skipped.
func parseHeaders(s string) (http.Header, error) {
	h := http.Header{}
	for _, line := range strings.Split(s, "\n") {
		if line = strings.TrimSpace(line); line == "" {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok || strings.TrimSpace(k) == "" {
			return nil, fmt.Errorf("header line %q must be Name: value", line)
		}
		h.Add(strings.TrimSpace(k), strings.TrimSpace(v))
	}
	return h, nil
}

// authValue is the auth header value: authPrefix as written, else "Bearer " for the Authorization header
// and nothing for another header (an API key header such as X-Api-Key takes the bare key).
func authValue(attrs map[string]string, key string) string {
	if p, ok := attrs["authPrefix"]; ok {
		return p + key
	}
	if h := attrs["authHeader"]; h != "" && !strings.EqualFold(h, "Authorization") {
		return key
	}
	return "Bearer " + key
}

// httpStep sends one request built from the inputs. A non-2xx status is a result; network errors and the
// timeout are errors. json:<path> and header:<Name> outputs that are not in the response are not written.
func (r *runner) httpStep(n *Node, in map[string]string) (map[string]string, error) {
	method, err := httpMethod(in["method"])
	if err != nil {
		return nil, err
	}
	u, err := parseHTTPURL(in["url"])
	if err != nil {
		return nil, err
	}
	hdr, err := parseHeaders(in["headers"]) // resolveInputs has kept data from adding lines (expandHeaders)
	if err != nil {
		return nil, err
	}
	secret := n.Attrs["authSecret"]
	if secret != "" {
		key, err := r.secret(secret, origin(u))
		if err != nil {
			return nil, err
		}
		hdr.Set(cmp.Or(n.Attrs["authHeader"], "Authorization"), authValue(n.Attrs, key))
	}
	timeout := intAttr(n.Attrs, "timeoutSec", defaultHTTPTimeoutSec)
	ctx, cancel := context.WithTimeout(r.ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, u.String(), strings.NewReader(in["body"]))
	if err != nil {
		return nil, fmt.Errorf("http request: %w", err)
	}
	req.Header = hdr
	client := &http.Client{Transport: outboundTransport, CheckRedirect: func(next *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return fmt.Errorf("stopped after %d redirects", maxRedirects)
		}
		// net/http drops Authorization on a cross-host redirect, but not a custom auth header.
		if secret != "" && origin(next.URL) != origin(u) {
			return fmt.Errorf("redirect to %s not followed: the auth secret is only sent to %s", origin(next.URL), origin(u))
		}
		return nil
	}}
	resp, err := client.Do(req)
	if err != nil {
		return nil, requestError(ctx, timeout, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxHTTPRead))
	if err != nil {
		return nil, requestError(ctx, timeout, err)
	}
	res := map[string]string{"status": strconv.Itoa(resp.StatusCode), "body": string(b[:min(len(b), maxOutput)])}
	pickOutputs(n, res, resp.Header, b)
	return res, nil
}

// pickOutputs adds n's mapped header:<Name> and json:<path> outputs to res, from the headers hdr and the JSON
// body b of a response (http_request) or a request (webhook_start). One that is not there is not added; a
// body that is not JSON (or was cut) adds no json: output.
func pickOutputs(n *Node, res map[string]string, hdr http.Header, b []byte) {
	doc, jsonErr := decodeJSON(b)
	for _, o := range n.Outputs {
		if name, ok := strings.CutPrefix(o.Name, "header:"); ok && len(hdr.Values(name)) > 0 {
			res[o.Name] = strings.Join(hdr.Values(name), ", ")
		}
		if path, ok := strings.CutPrefix(o.Name, "json:"); ok && jsonErr == nil {
			if v, err := jsonPath(doc, path); err == nil {
				res[o.Name] = v[:min(len(v), maxOutput)]
			}
		}
	}
}

func requestError(ctx context.Context, timeout int, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("http request timed out after %ds", timeout)
	}
	return fmt.Errorf("http request: %w", err)
}
