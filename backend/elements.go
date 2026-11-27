package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"maps"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	defaultTimeoutSec = 30
	maxTimeoutSec     = 3600
	maxOutput         = 64 << 10 // per stream; output beyond this is dropped
	smtpTimeout       = 30 * time.Second
)

// capWriter keeps the first max bytes and silently drops the rest, so a chatty script
// neither fills memory nor gets EPIPE.
type capWriter struct {
	buf bytes.Buffer
	max int
}

func (c *capWriter) Write(p []byte) (int, error) {
	if room := c.max - c.buf.Len(); room > 0 {
		c.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

// envName turns a data key into RUNNER_<KEY>: upper case, every non-alphanumeric becomes "_".
func envName(k string) string {
	b := []byte(strings.ToUpper(k))
	for i, c := range b {
		if (c < 'A' || c > 'Z') && (c < '0' || c > '9') {
			b[i] = '_'
		}
	}
	return "RUNNER_" + string(b)
}

// scriptEnv is the server env (minus the SMTP password) plus every data value and every mapped
// input as RUNNER_<NAME>; an input wins over a data value with the same name. Values go in through
// env vars, never into the script text, so they cannot inject shell code. Keys that map to the same
// name (a-b, a_b): the one sorting last wins.
func scriptEnv(vars, inputs map[string]string) []string {
	var env []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "SMTP_PASS=") && !strings.HasPrefix(e, "RUNNER_") {
			env = append(env, e)
		}
	}
	byName := map[string]string{}
	for _, m := range []map[string]string{vars, inputs} {
		for _, k := range slices.Sorted(maps.Keys(m)) {
			byName[envName(k)] = m[k]
		}
	}
	for _, name := range slices.Sorted(maps.Keys(byName)) {
		env = append(env, name+"="+byName[name])
	}
	return env
}

// parseKV returns every "key=value" line of out whose key is a valid data key.
func parseKV(out string) map[string]string {
	kv := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(strings.TrimRight(line, "\r"), "=")
		if ok && keyRe.MatchString(k) {
			kv[k] = v
		}
	}
	return kv
}

type scriptResult struct {
	stdout, stderr string
	exit           int
}

// runScript runs the script with a timeout. A non-zero exit code is a result, not an error;
// only failing to start or timing out is an error.
func runScript(ctx context.Context, n *Node, script string, env []string) (scriptResult, error) {
	timeout := defaultTimeoutSec
	if v := n.Attrs["timeoutSec"]; v != "" {
		timeout, _ = strconv.Atoi(v) // validated by parseBPMN
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if n.Attrs["shell"] == "pwsh" {
		cmd = exec.CommandContext(ctx, "pwsh", "-NoProfile", "-NonInteractive", "-Command", script)
	} else {
		cmd = exec.CommandContext(ctx, "bash", "-c", script)
	}
	cmd.Env = env
	// Own process group, killed as a whole: background children must not outlive the timeout.
	// Unix only; the plan skips a Windows-specific path.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	stdout, stderr := &capWriter{max: maxOutput}, &capWriter{max: maxOutput}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err := cmd.Run()
	res := scriptResult{stdout: stdout.buf.String(), stderr: stderr.buf.String()}
	if ctx.Err() == context.DeadlineExceeded {
		return res, fmt.Errorf("script timed out after %ds", timeout)
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && ctx.Err() == nil {
		res.exit = exitErr.ExitCode()
		return res, nil
	}
	if err != nil {
		return res, fmt.Errorf("script: %w", err)
	}
	return res, nil
}

// smtpConfig is a mail server for send_mail. tls is starttls (required), tls (implicit TLS), none,
// or "" for the SMTP_* env config: STARTTLS when the server offers it.
type smtpConfig struct{ host, port, user, pass, from, tls string }

// smtpConfig returns the process's SMTP settings when smtpHost is set, else the SMTP_* env vars,
// so processes without settings keep working.
func (r *runner) smtpConfig(ps map[string]string) (smtpConfig, error) {
	if ps["smtpHost"] == "" {
		return smtpConfig{host: os.Getenv("SMTP_HOST"), port: cmp.Or(os.Getenv("SMTP_PORT"), "25"),
			user: os.Getenv("SMTP_USER"), pass: os.Getenv("SMTP_PASS"), from: os.Getenv("SMTP_FROM")}, nil
	}
	c := smtpConfig{host: ps["smtpHost"], port: ps["smtpPort"], user: ps["smtpUser"], from: ps["smtpFrom"],
		tls: cmp.Or(ps["smtpTLS"], "starttls")}
	if c.port == "" {
		c.port = map[string]string{"starttls": "587", "tls": "465", "none": "25"}[c.tls]
	}
	if name := ps["smtpSecret"]; name != "" {
		var err error
		if c.pass, err = r.secret(name, net.JoinHostPort(c.host, c.port)); err != nil {
			return c, err
		}
	}
	return c, nil
}

// sendMail sends a plain-text mail through c, logging in when c.user is set.
func sendMail(ctx context.Context, c smtpConfig, to, subject, body string) error {
	addrs, err := mail.ParseAddressList(to)
	if err != nil {
		return fmt.Errorf("invalid recipient list %q: %w", to, err)
	}
	if strings.ContainsAny(subject, "\r\n") {
		return errors.New("subject must be a single line")
	}
	if c.host == "" || c.from == "" {
		return errors.New("no mail server: set smtpHost and smtpFrom in the process settings, or SMTP_HOST and SMTP_FROM on the server")
	}
	ctx, cancel := context.WithTimeout(ctx, smtpTimeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(c.host, c.port))
	if err != nil {
		return fmt.Errorf("smtp connect: %w", err)
	}
	deadline, _ := ctx.Deadline()
	conn.SetDeadline(deadline) // covers every SMTP command below
	if c.tls == "tls" {
		conn = tls.Client(conn, &tls.Config{ServerName: c.host})
	}
	sc, err := smtp.NewClient(conn, c.host)
	if err != nil {
		conn.Close()
		return fmt.Errorf("smtp: %w", err)
	}
	defer sc.Close()
	offered, _ := sc.Extension("STARTTLS")
	if c.tls == "starttls" && !offered {
		return errors.New("smtp server does not offer STARTTLS (set smtpTLS to tls or none)")
	}
	if offered && (c.tls == "starttls" || c.tls == "") {
		if err := sc.StartTLS(&tls.Config{ServerName: c.host}); err != nil {
			return fmt.Errorf("smtp starttls: %w", err)
		}
	}
	if c.user != "" {
		// PlainAuth refuses to send the password without TLS unless the host is localhost.
		if err := sc.Auth(smtp.PlainAuth("", c.user, c.pass, c.host)); err != nil {
			return fmt.Errorf("smtp auth: %w", err)
		}
	}
	if err := sc.Mail(c.from); err != nil {
		return fmt.Errorf("smtp from: %w", err)
	}
	var toHdr []string
	for _, a := range addrs {
		if err := sc.Rcpt(a.Address); err != nil {
			return fmt.Errorf("smtp rcpt %s: %w", a.Address, err)
		}
		toHdr = append(toHdr, a.String())
	}
	w, err := sc.Data()
	if err != nil {
		return fmt.Errorf("smtp data: %w", err)
	}
	msg := "From: " + c.from + "\r\nTo: " + strings.Join(toHdr, ", ") +
		"\r\nSubject: " + mime.QEncoding.Encode("utf-8", subject) +
		"\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" + body
	if _, err := w.Write([]byte(msg)); err != nil {
		return fmt.Errorf("smtp write: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("smtp send: %w", err)
	}
	return sc.Quit()
}
