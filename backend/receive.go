package main

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"slices"
	"strconv"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/emersion/go-message"
)

const (
	defaultReceiveTimeoutSec = 300
	defaultPollSec           = 10
	minPollSec               = 2
	maxMailFetch             = 1 << 20 // bytes of a mail fetched; the text part is capped at maxOutput
)

// pollUnit is the unit of timeoutSec and pollSec; tests shrink it.
var pollUnit = time.Second

// intAttr returns attrs[k] as a number (validated by parseBPMN), or def when unset.
func intAttr(attrs map[string]string, k string, def int) int {
	if n, err := strconv.Atoi(attrs[k]); err == nil {
		return n
	}
	return def
}

type imapConfig struct{ host, port, user, pass, tls string }

// imapConfig returns the IMAP settings g runs with, with the password from the secret bound to host:port.
func (r *runner) imapConfig(g *Graph) (imapConfig, error) {
	ps, err := r.settings(g)
	if err != nil {
		return imapConfig{}, err
	}
	c := imapConfig{host: ps["imapHost"], port: ps["imapPort"], user: ps["imapUser"], tls: cmp.Or(ps["imapTLS"], "tls")}
	if c.host == "" || c.user == "" || ps["imapSecret"] == "" {
		return c, errors.New("receive_mail needs the settings imapHost, imapUser and imapSecret")
	}
	// Same rule as SMTP's PlainAuth: no password in clear text over the network.
	if ip := net.ParseIP(c.host); c.tls == "none" && c.host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return c, errors.New("imapTLS none is only allowed for localhost: the password would be sent unencrypted")
	}
	if c.port == "" {
		c.port = map[string]string{"tls": "993", "starttls": "143", "none": "143"}[c.tls]
	}
	c.pass, err = r.secret(ps["imapSecret"], net.JoinHostPort(c.host, c.port))
	return c, err
}

// receiveMailStep waits for a mail matching the from and subject inputs and returns its fields.
func (r *runner) receiveMailStep(g *Graph, n *Node, step *Step, in map[string]string) (map[string]string, error) {
	cfg, err := r.imapConfig(g)
	if err != nil {
		return nil, err
	}
	m, err := receiveMail(r.ctx, r.stepLog(step), cfg, in["from"], in["subject"],
		intAttr(n.Attrs, "timeoutSec", defaultReceiveTimeoutSec), intAttr(n.Attrs, "pollSec", defaultPollSec))
	if err != nil {
		return nil, err
	}
	return map[string]string{"from": m.from, "subject": m.subject, "body": m.body, "date": m.date}, nil
}

type mailMsg struct{ from, subject, body, date string }

// receiveMail polls INBOX every pollSec until an unseen mail matches or timeoutSec has passed.
// Each poll and the timeout go to log, the step's process log.
func receiveMail(ctx context.Context, log *slog.Logger, c imapConfig, from, subject string, timeoutSec, pollSec int) (*mailMsg, error) {
	tctx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*pollUnit)
	defer cancel()
	for poll := 1; ; poll++ {
		if tctx.Err() != nil {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			log.Warn("receive_mail gave up: no matching unseen mail", "timeoutSec", timeoutSec, "polls", poll-1)
			return nil, fmt.Errorf("no matching unseen mail within %ds", timeoutSec)
		}
		m, err := fetchUnseen(tctx, c, from, subject)
		log.Debug("receive_mail poll", "poll", poll, "found", m != nil)
		if m != nil {
			return m, nil // already marked \Seen, so it must not be dropped even if the timeout just passed
		}
		if err != nil && tctx.Err() == nil {
			return nil, err
		}
		select {
		case <-tctx.Done():
		case <-time.After(time.Duration(pollSec) * pollUnit):
		}
	}
}

// fetchUnseen logs in, takes the oldest unseen INBOX mail whose From and Subject contain from and
// subject (when set), marks it \Seen and returns it; nil when none matches.
func fetchUnseen(ctx context.Context, c imapConfig, from, subject string) (*mailMsg, error) {
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(c.host, c.port))
	if err != nil {
		return nil, fmt.Errorf("imap connect: %w", err)
	}
	// imapclient has no context: closing the connection when ctx ends unblocks any pending command.
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	var ic *imapclient.Client
	switch c.tls {
	case "tls":
		ic = imapclient.New(tls.Client(conn, &tls.Config{ServerName: c.host}), nil)
	case "starttls":
		if ic, err = imapclient.NewStartTLS(conn, &imapclient.Options{TLSConfig: &tls.Config{ServerName: c.host}}); err != nil {
			return nil, fmt.Errorf("imap starttls: %w", err)
		}
	default:
		ic = imapclient.New(conn, nil)
	}
	defer ic.Close()
	if err := ic.Login(c.user, c.pass).Wait(); err != nil {
		return nil, fmt.Errorf("imap login: %w", err)
	}
	if _, err := ic.Select("INBOX", nil).Wait(); err != nil {
		return nil, fmt.Errorf("imap select INBOX: %w", err)
	}
	crit := &imap.SearchCriteria{NotFlag: []imap.Flag{imap.FlagSeen}}
	if from != "" {
		crit.Header = append(crit.Header, imap.SearchCriteriaHeaderField{Key: "From", Value: from})
	}
	if subject != "" {
		crit.Header = append(crit.Header, imap.SearchCriteriaHeaderField{Key: "Subject", Value: subject})
	}
	res, err := ic.UIDSearch(crit, nil).Wait()
	if err != nil {
		return nil, fmt.Errorf("imap search: %w", err)
	}
	uids := res.AllUIDs()
	if len(uids) == 0 {
		logout(ic)
		return nil, nil
	}
	uid := slices.Min(uids) // UIDs grow with arrival: the smallest is the oldest
	section := &imap.FetchItemBodySection{Peek: true, Partial: &imap.SectionPartial{Size: maxMailFetch}}
	msgs, err := ic.Fetch(imap.UIDSetNum(uid), &imap.FetchOptions{Envelope: true, BodySection: []*imap.FetchItemBodySection{section}}).Collect()
	if err != nil {
		return nil, fmt.Errorf("imap fetch: %w", err)
	}
	if len(msgs) == 0 || msgs[0].Envelope == nil {
		return nil, nil // expunged since the search: try again on the next poll
	}
	env := msgs[0].Envelope
	m := &mailMsg{subject: env.Subject, body: textBody(msgs[0].FindBodySection(section))}
	if len(env.From) > 0 {
		m.from = env.From[0].Addr()
	}
	if !env.Date.IsZero() {
		m.date = env.Date.UTC().Format(time.RFC3339)
	}
	seen := &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagSeen}}
	if err := ic.Store(imap.UIDSetNum(uid), seen, nil).Close(); err != nil {
		return nil, fmt.Errorf("imap mark seen: %w", err)
	}
	logout(ic)
	return m, nil
}

// logout ends the session politely; its error is ignored because the poll's work is already done
// and the deferred Close releases the connection either way.
func logout(ic *imapclient.Client) {
	_ = ic.Logout().Wait()
}

// textBody returns the first text/plain part of a raw mail that is not an attachment, capped at
// maxOutput bytes, or the raw mail when there is none (an HTML-only mail) or it cannot be parsed.
// shortcut: only UTF-8 and US-ASCII are decoded; import go-message/charset if other charsets are needed.
func textBody(raw []byte) string {
	fallback := string(raw[:min(len(raw), maxOutput)])
	e, err := message.Read(bytes.NewReader(raw))
	if err != nil && !message.IsUnknownCharset(err) {
		return fallback
	}
	var body string
	errFound := errors.New("found")
	err = e.Walk(func(_ []int, part *message.Entity, err error) error {
		if err != nil && !message.IsUnknownCharset(err) {
			return err
		}
		t, _, _ := part.Header.ContentType()
		disp, _, _ := part.Header.ContentDisposition()
		if (t == "text/plain" || t == "") && disp != "attachment" { // no Content-Type means text/plain
			b, err := io.ReadAll(io.LimitReader(part.Body, maxOutput))
			if err != nil {
				return err
			}
			body = string(b)
			return errFound
		}
		return nil
	})
	if errors.Is(err, errFound) {
		return body
	}
	return fallback
}
