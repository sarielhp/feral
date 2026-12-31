package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
)

// installSSHSelf replaces the three package seams for one test.
func installSSHSelf(t *testing.T,
	sshConfig func(context.Context, string) ([]byte, error),
	lookup func(context.Context, string) ([]net.IPAddr, error),
	local func() ([]net.IP, error),
) {
	t.Helper()
	oldSSH, oldLookup, oldLocal := sshConfigFor, lookupIPAddrs, localAddresses
	sshConfigFor, lookupIPAddrs, localAddresses = sshConfig, lookup, local
	t.Cleanup(func() {
		sshConfigFor, lookupIPAddrs, localAddresses = oldSSH, oldLookup, oldLocal
	})
}

// stubSSHSelf makes every target look remote, so tests that reach the check
// never run ssh or resolve a name.
func stubSSHSelf(t *testing.T) {
	t.Helper()
	installSSHSelf(t,
		func(context.Context, string) ([]byte, error) {
			return []byte("hostname remote.example\nport 22\n"), nil
		},
		func(context.Context, string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP("198.51.100.7")}}, nil
		},
		func() ([]net.IP, error) { return nil, nil },
	)
}

// stubSSHTargets makes the targets in localTargets resolve to their local
// addresses, and every other target to a remote address.
func stubSSHTargets(t *testing.T, localTargets map[string]string) {
	t.Helper()
	locals := []net.IP{net.ParseIP("192.168.1.230")}
	for _, addr := range localTargets {
		if ip := net.ParseIP(addr); ip != nil {
			locals = append(locals, ip)
		}
	}
	installSSHSelf(t,
		func(_ context.Context, target string) ([]byte, error) {
			return []byte("hostname " + target + "\nport 22\n"), nil
		},
		func(_ context.Context, host string) ([]net.IPAddr, error) {
			if addr, ok := localTargets[host]; ok {
				return []net.IPAddr{{IP: net.ParseIP(addr)}}, nil
			}
			return []net.IPAddr{{IP: net.ParseIP("198.51.100.7")}}, nil
		},
		func() ([]net.IP, error) { return locals, nil },
	)
}

type sshSelfCase struct {
	name            string
	target          string
	sshOut          string
	sshErr          error
	lookups         map[string][]net.IPAddr
	lookupErr       error
	locals          []net.IP
	localErr        error
	wantLocal       bool
	wantAddress     string
	wantUnknown     string
	wantLookupCalls int
}

func TestCheckSSHSelf(t *testing.T) {
	ip := net.ParseIP
	cases := []sshSelfCase{
		{
			name:            "local address port 22",
			target:          "red",
			sshOut:          "hostname red\nport 22\n",
			lookups:         map[string][]net.IPAddr{"red": {{IP: ip("192.168.1.230")}}},
			locals:          []net.IP{ip("192.168.1.230")},
			wantLocal:       true,
			wantAddress:     "192.168.1.230",
			wantLookupCalls: 1,
		},
		{
			name:            "local address port 2222",
			target:          "red",
			sshOut:          "hostname red\nport 2222\n",
			lookups:         map[string][]net.IPAddr{"red": {{IP: ip("192.168.1.230")}}},
			locals:          []net.IP{ip("192.168.1.230")},
			wantLocal:       true,
			wantAddress:     "192.168.1.230",
			wantLookupCalls: 1,
		},
		{
			name:            "localhost port 22",
			target:          "localhost",
			sshOut:          "hostname localhost\nport 22\n",
			lookups:         map[string][]net.IPAddr{"localhost": {{IP: ip("127.0.0.1")}}},
			wantLocal:       true,
			wantAddress:     "127.0.0.1",
			wantLookupCalls: 1,
		},
		{
			name:            "localhost port 2222",
			target:          "localhost",
			sshOut:          "hostname localhost\nport 2222\n",
			lookups:         map[string][]net.IPAddr{"localhost": {{IP: ip("127.0.0.1")}}},
			wantLookupCalls: 1,
		},
		{
			name:        "literal 127.0.0.1 port 22",
			target:      "127.0.0.1",
			sshOut:      "hostname 127.0.0.1\nport 22\n",
			wantLocal:   true,
			wantAddress: "127.0.0.1",
		},
		{
			name:   "literal 127.0.0.1 port 2222",
			target: "127.0.0.1",
			sshOut: "hostname 127.0.0.1\nport 2222\n",
		},
		{
			name:            "remote address",
			target:          "remote",
			sshOut:          "hostname remote\nport 22\n",
			lookups:         map[string][]net.IPAddr{"remote": {{IP: ip("203.0.113.9")}}},
			locals:          []net.IP{ip("192.168.1.230")},
			wantLookupCalls: 1,
		},
		{
			name:        "proxyjump bastion",
			target:      "red",
			sshOut:      "hostname red\nport 22\nproxyjump bastion\n",
			wantUnknown: "reached through a proxy",
		},
		{
			name:            "proxyjump none",
			target:          "red",
			sshOut:          "hostname red\nport 22\nproxyjump none\n",
			lookups:         map[string][]net.IPAddr{"red": {{IP: ip("192.168.1.230")}}},
			locals:          []net.IP{ip("192.168.1.230")},
			wantLocal:       true,
			wantAddress:     "192.168.1.230",
			wantLookupCalls: 1,
		},
		{
			name:        "proxycommand",
			target:      "red",
			sshOut:      "hostname red\nport 22\nproxycommand ssh -W %h:%p bastion\n",
			wantUnknown: "reached through a proxy",
		},
		{
			name:        "ssh fails",
			target:      "red",
			sshErr:      errors.New("exit status 255"),
			wantUnknown: "ssh -G red failed",
		},
		{
			name:        "no hostname",
			target:      "red",
			sshOut:      "port 22\nproxyjump none\n",
			wantUnknown: "no hostname",
		},
		{
			name:            "lookup fails",
			target:          "nowhere",
			sshOut:          "hostname nowhere\nport 22\n",
			lookupErr:       errors.New("no such host"),
			wantUnknown:     "no such host",
			wantLookupCalls: 1,
		},
		{
			name:        "literal IPv6 loopback",
			target:      "::1",
			sshOut:      "hostname ::1\nport 22\n",
			wantLocal:   true,
			wantAddress: "::1",
		},
		{
			name:            "local IPv6 address",
			target:          "red6",
			sshOut:          "hostname red6\nport 22\n",
			lookups:         map[string][]net.IPAddr{"red6": {{IP: ip("fd01::5")}}},
			locals:          []net.IP{ip("fd01::5")},
			wantLocal:       true,
			wantAddress:     "fd01::5",
			wantLookupCalls: 1,
		},
		{
			name:            "local addresses fail",
			target:          "red",
			sshOut:          "hostname red\nport 22\n",
			lookups:         map[string][]net.IPAddr{"red": {{IP: ip("192.168.1.230")}}},
			localErr:        errors.New("interface list failed"),
			wantUnknown:     "interface list failed",
			wantLookupCalls: 1,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			installSSHSelf(t,
				func(context.Context, string) ([]byte, error) {
					if tc.sshErr != nil {
						return nil, tc.sshErr
					}
					return []byte(tc.sshOut), nil
				},
				func(_ context.Context, host string) ([]net.IPAddr, error) {
					calls++
					if tc.lookupErr != nil {
						return nil, tc.lookupErr
					}
					addrs, ok := tc.lookups[host]
					if !ok {
						return nil, fmt.Errorf("unexpected lookup %q", host)
					}
					return addrs, nil
				},
				func() ([]net.IP, error) { return tc.locals, tc.localErr },
			)
			got := checkSSHSelf(context.Background(), tc.target)
			if got.Local != tc.wantLocal {
				t.Errorf("Local = %v, want %v (result %+v)", got.Local, tc.wantLocal, got)
			}
			if got.Address != tc.wantAddress {
				t.Errorf("Address = %q, want %q", got.Address, tc.wantAddress)
			}
			if tc.wantUnknown == "" && got.Unknown != "" {
				t.Errorf("Unknown = %q, want empty", got.Unknown)
			}
			if tc.wantUnknown != "" && !strings.Contains(got.Unknown, tc.wantUnknown) {
				t.Errorf("Unknown = %q, want it to contain %q", got.Unknown, tc.wantUnknown)
			}
			if calls != tc.wantLookupCalls {
				t.Errorf("lookup calls = %d, want %d", calls, tc.wantLookupCalls)
			}
		})
	}
}
