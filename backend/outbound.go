package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"
	"unicode"
)

// Every connection a process opens (http_request, ai_prompt, send_mail, receive_mail) is dialled by
// outboundDial. It refuses internal addresses, so a process cannot reach services that only trust the
// server's own network (SSRF), unless an admin has listed the target in the global setting outboundAllow.

const (
	outboundDialTimeout = 30 * time.Second // as net/http's default transport
	seedLookupTimeout   = 5 * time.Second
	outboundSeededBy    = "outbound seed" // changed_by of the one-time seed; no user can have this name (space)
)

// allowHostRe is a host name of the allow-list, in lower case. "_" is not valid in DNS but in use on internal networks.
var allowHostRe = regexp.MustCompile(`^[a-z0-9_]([a-z0-9_.-]{0,251}[a-z0-9_])?$`)

// internalNets are the internal ranges that netip.Addr has no method for.
var internalNets = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"), // carrier-grade NAT, also used by cloud-internal services
	netip.MustParsePrefix("0.0.0.0/8"),     // "this network"; Linux connects 0.0.0.0 to the host itself
}

// internalAddr reports whether ip is loopback, private (RFC 1918, fc00::/7), link-local (169.254/16 with
// the cloud metadata address, fe80::/10), unspecified, multicast or one of internalNets, also written as an
// IPv4-mapped IPv6 address. An invalid address counts as internal.
// shortcut: other IPv6 forms that carry an IPv4 address (NAT64 64:ff9b::/96, 6to4 2002::/16) are not
// decoded; add them if the server ever runs behind such a gateway.
func internalAddr(ip netip.Addr) bool {
	ip = ip.Unmap().WithZone("")
	return !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() ||
		ip.IsMulticast() || slices.ContainsFunc(internalNets, func(p netip.Prefix) bool { return p.Contains(ip) })
}

// allowList is the parsed setting outboundAllow.
type allowList struct {
	hosts []string // lower case, without a trailing dot
	nets  []netip.Prefix
}

// parseAllow parses the setting outboundAllow: host names, IP addresses and CIDR ranges, separated by
// commas or white space.
func parseAllow(s string) (allowList, error) {
	var a allowList
	sep := func(r rune) bool { return r == ',' || unicode.IsSpace(r) }
	for _, e := range strings.FieldsFunc(s, sep) {
		p, err := netip.ParsePrefix(e)
		ip, ipErr := netip.ParseAddr(e)
		if ipErr == nil {
			p, err = netip.PrefixFrom(ip, ip.BitLen()), nil
		}
		host := strings.TrimSuffix(strings.ToLower(e), ".")
		switch {
		case err == nil && (p.Addr().Is4In6() || ip.Zone() != ""):
			return a, fmt.Errorf("entry %q must be a plain IPv4 or IPv6 address or range", e)
		case err == nil:
			a.nets = append(a.nets, p.Masked())
		// Digits and dots only: a mistyped address (10.0.0), not a host name.
		case strings.Contains(e, "/") || !allowHostRe.MatchString(host) || strings.Trim(host, "0123456789.") == "":
			return a, fmt.Errorf("entry %q must be a host name, an IP address or a CIDR range", e[:min(len(e), 64)])
		default:
			a.hosts = append(a.hosts, host)
		}
	}
	return a, nil
}

// allows reports whether a connection to ip, dialled for host (as written in the URL or setting), is
// an exception to the filter: the host name is listed, or ip is inside a listed address or range.
func (a allowList) allows(host string, ip netip.Addr) bool {
	ip = ip.Unmap().WithZone("")
	return slices.Contains(a.hosts, strings.TrimSuffix(strings.ToLower(host), ".")) ||
		slices.ContainsFunc(a.nets, func(p netip.Prefix) bool { return p.Contains(ip) })
}

type outboundKey struct{}

// withOutbound returns ctx for the connections of a run: outboundDial reads the allow-list from s.
func withOutbound(ctx context.Context, s *Store) context.Context {
	return context.WithValue(ctx, outboundKey{}, s)
}

// outboundDial connects to addr (host:port) like net.Dialer.DialContext, but refuses an internal address
// that the allow-list does not except. The check runs on each IP address right before it is dialled, so a
// redirect or a DNS name that resolves to an internal address (also only the second time: DNS rebinding)
// is refused too, and nothing is ever sent to a refused address. The allow-list is read from the store of
// the run in ctx on every dial, so a change on the Settings page reaches the next connection; a ctx
// without one allows no exception.
func outboundDial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	var allow allowList
	if s, ok := ctx.Value(outboundKey{}).(*Store); ok {
		global, err := s.LoadSettings()
		if err != nil {
			return nil, fmt.Errorf("load settings: %w", err)
		}
		if allow, err = parseAllow(global["outboundAllow"]); err != nil {
			return nil, fmt.Errorf("setting outboundAllow: %w", err)
		}
	}
	d := net.Dialer{Timeout: outboundDialTimeout, KeepAlive: 30 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil {
				return fmt.Errorf("outbound address %q: %w", address, err)
			}
			if internalAddr(ap.Addr()) && !allow.allows(host, ap.Addr()) {
				return fmt.Errorf("%s is an internal address: an admin can add %s to Settings → Outbound allow-list",
					ap.Addr(), host)
			}
			return nil
		}}
	return d.DialContext(ctx, network, addr)
}

// outboundTransport is the HTTP transport of http_request and ai_prompt: net/http's default one (with its
// timeouts and the proxy from the environment) dialling through outboundDial. With HTTP(S)_PROXY set, the
// address dialled and checked is the proxy's, and filtering the targets is the proxy's job.
// shortcut: an idle connection (kept up to 90 s) is reused without a new check, so an entry removed from
// the allow-list can still be reached that long; close idle connections on a settings change if it matters.
var outboundTransport = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.DialContext = outboundDial
	return t
}()

// internalHost reports whether host is an internal IP address or a name that resolves to one now.
func internalHost(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return internalAddr(ip)
	}
	ctx, cancel := context.WithTimeout(context.Background(), seedLookupTimeout)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		slog.Warn("outbound allow-list: a host of the settings could not be resolved and was not added; "+
			"add it on the Settings page if it is on an internal network", "host", host, "err", err)
		return false
	}
	return slices.ContainsFunc(ips, internalAddr)
}

// seedOutboundAllow runs once, on the first start of a version with the outbound filter (the outbound_seed
// flag is written in the same transaction): the mail and AI servers of the global settings that are on an
// internal network go on the allow-list, so that an installation that used them keeps working. Hosts in
// process settings and http_request URLs are not added: their runs fail with a message that names the host.
func (s *Store) seedOutboundAllow() error {
	var done string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key = 'outbound_seed'`).Scan(&done)
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	m, err := s.LoadSettings()
	if err != nil {
		return err
	}
	hosts := []string{m["smtpHost"], m["imapHost"]}
	if u, err := url.Parse(m["aiBaseURL"]); err == nil {
		hosts = append(hosts, u.Hostname())
	}
	var seed []string
	for _, h := range hosts {
		if h != "" && !slices.Contains(seed, h) && internalHost(h) {
			seed = append(seed, h)
		}
	}
	if len(seed) > 0 {
		m["outboundAllow"] = strings.Join(seed, ", ")
		if err := checkGlobalSettings(m); err != nil {
			slog.Warn("outbound allow-list: the internal hosts of the settings were not added; add them on the Settings page",
				"hosts", m["outboundAllow"], "err", err)
			seed = nil
		}
	}
	err = inTx(s.db, func(tx *sql.Tx) error {
		if len(seed) > 0 {
			if err := saveSettings(tx, m, outboundSeededBy); err != nil {
				return err
			}
		}
		_, err := tx.Exec(`INSERT INTO meta(key, value) VALUES('outbound_seed', ?)`, nowUTC())
		return err
	})
	if err != nil {
		return fmt.Errorf("seed of the outbound allow-list: %w", err)
	}
	if len(seed) > 0 {
		slog.Info("outbound connections to internal addresses are now refused; the internal mail and AI servers "+
			"of the settings were added to the setting outboundAllow", "hosts", m["outboundAllow"])
	}
	return nil
}
