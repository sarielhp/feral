package email

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/sarielhp/feral/cache/dirlock"
	"github.com/sarielhp/feral/fileformat"
)

// UnsubscriptionEntry stores metadata about an unsubscribe attempt.
type UnsubscriptionEntry struct {
	Timestamp   string `json:"timestamp"`
	Sender      string `json:"sender"`
	Method      string `json:"method"`
	Destination string `json:"destination"`
	Success     bool   `json:"success"`
	Error       string `json:"error,omitempty"`
}

// ParseListUnsubscribe parses a List-Unsubscribe header and extracts mailto and HTTP links.
func ParseListUnsubscribe(headerVal string) (string, string) {
	var mailtoLink, httpLink string
	for _, link := range ListUnsubscribeURIs(headerVal) {
		lower := strings.ToLower(link)
		switch {
		case strings.HasPrefix(lower, "mailto:"):
			mailtoLink = link
		case strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://"):
			httpLink = link
		}
	}
	return mailtoLink, httpLink
}

var blockedCIDRs = mustParseCIDRs(
	"0.0.0.0/8",          // "this" network
	"100.64.0.0/10",      // CGNAT / shared address space (RFC 6598)
	"192.0.0.0/24",       // IETF protocol assignments
	"198.18.0.0/15",      // benchmarking
	"255.255.255.255/32", // limited broadcast
	"64:ff9b::/96",       // NAT64 well-known prefix
)

func mustParseCIDRs(cidrs ...string) []*net.IPNet {
	out := make([]*net.IPNet, 0, len(cidrs))
	for _, s := range cidrs {
		_, ipNet, err := net.ParseCIDR(s)
		if err != nil {
			panic(err)
		}
		out = append(out, ipNet)
	}
	return out
}

// isBlockedIP reports whether ip is a loopback, private, link-local, multicast,
// CGNAT, NAT64, or unspecified address.
func isBlockedIP(ip net.IP, allowLoopback bool) bool {
	if ip == nil {
		return true
	}
	if ip4 := ip.To4(); ip4 != nil {
		ip = ip4
	}
	if !allowLoopback && ip.IsLoopback() {
		return true
	}
	if ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() {
		return true
	}
	for _, cidr := range blockedCIDRs {
		if cidr.Contains(ip) {
			return true
		}
	}
	return false
}

// validateUnsubscribeURL validates that u uses http/https and does not target prohibited hosts or IPs.
func validateUnsubscribeURL(u *url.URL, allowLoopback bool) error {
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("unsupported scheme %q; only http and https are allowed", u.Scheme)
	}
	host := u.Hostname()
	if host == "" {
		return errors.New("empty host in unsubscribe URL")
	}
	if !allowLoopback && (strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost")) {
		return errors.New("blocked host: localhost is prohibited")
	}
	ip := net.ParseIP(host)
	if ip != nil && isBlockedIP(ip, allowLoopback) {
		return fmt.Errorf("blocked address %s: loopback, private, or link-local targets are prohibited", host)
	}
	return nil
}

// safeDialControl returns a socket control callback enforcing destination IP constraints.
func safeDialControl(allowLoopback bool) func(string, string, syscall.RawConn) error {
	return func(_, address string, _ syscall.RawConn) error {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			host = address
		}
		ip := net.ParseIP(host)
		if ip == nil || isBlockedIP(ip, allowLoopback) {
			return fmt.Errorf("blocked address %s: loopback, private, or link-local targets are prohibited", address)
		}
		return nil
	}
}

// newSafeHTTPClient constructs an HTTP client protected against SSRF and redirect loops.
func newSafeHTTPClient(allowLoopback bool) *http.Client {
	dialer := &net.Dialer{
		Timeout:   10 * time.Second,
		KeepAlive: 10 * time.Second,
		Control:   safeDialControl(allowLoopback),
	}
	transport := &http.Transport{
		DialContext:           dialer.DialContext,
		ResponseHeaderTimeout: 10 * time.Second,
	}
	return &http.Client{
		Timeout:   10 * time.Second,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("stopped after 5 redirects")
			}
			return validateUnsubscribeURL(req.URL, allowLoopback)
		},
	}
}

var defaultUnsubClient = newSafeHTTPClient(false)

// ExecuteHTTPUnsubscribe executes a GET request against an unsubscription URL with SSRF protection.
func ExecuteHTTPUnsubscribe(urlStr string) error {
	return executeHTTPUnsubscribeWithClient(defaultUnsubClient, urlStr, false)
}

func executeHTTPUnsubscribeWithClient(client *http.Client, urlStr string, allowLoopback bool) error {
	return sendUnsubscribeRequest(client, http.MethodGet, urlStr, "", allowLoopback, 400)
}

// sendUnsubscribeRequest sends one request to a sender-chosen URL through
// client, which must be one newSafeHTTPClient built. The URL is checked here
// as written and again, by the dialer, at the address it resolves to. Any
// status from 200 up to below okBelow is success.
func sendUnsubscribeRequest(client *http.Client, method, urlStr, form string, allowLoopback bool, okBelow int) error {
	parsed, err := url.Parse(urlStr)
	if err != nil {
		return fmt.Errorf("invalid unsubscribe URL: %w", err)
	}
	if validErr := validateUnsubscribeURL(parsed, allowLoopback); validErr != nil {
		return validErr
	}
	var body io.Reader
	if form != "" {
		body = strings.NewReader(form)
	}
	req, err := http.NewRequest(method, urlStr, body)
	if err != nil {
		return err
	}
	if form != "" {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))

	if resp.StatusCode < 200 || resp.StatusCode >= okBelow {
		return fmt.Errorf("HTTP unsubscribe returned status %d: %s", resp.StatusCode, resp.Status)
	}
	return nil
}

// LogUnsubscription appends an unsubscription attempt to the unsubscriptions.json log.
func LogUnsubscription(configDir, sender, method, destination string, unsubErr error) {
	if configDir == "" {
		return
	}
	logPath := filepath.Join(configDir, "unsubscriptions.json")
	release, lockErr := dirlock.GuardFile(logPath)
	defer release()
	if lockErr != nil {
		return
	}

	// A log that cannot be read, or that a newer build wrote, is left alone:
	// it used to be read as empty and the one new entry written over it.
	var entries []UnsubscriptionEntry
	data, err := os.ReadFile(logPath)
	switch {
	case err == nil:
		if fileformat.RefuseWrapped(logPath, data) != nil || json.Unmarshal(data, &entries) != nil {
			return
		}
	case !errors.Is(err, os.ErrNotExist):
		return
	}

	errStr := ""
	if unsubErr != nil {
		errStr = unsubErr.Error()
	}

	entry := UnsubscriptionEntry{
		Timestamp:   time.Now().Format(time.RFC3339),
		Sender:      sender,
		Method:      method,
		Destination: destination,
		Success:     unsubErr == nil,
		Error:       errStr,
	}

	entries = append(entries, entry)

	if bytes, err := json.MarshalIndent(entries, "", "  "); err == nil {
		_ = dirlock.AtomicWrite(logPath, bytes, 0600)
	}
}
