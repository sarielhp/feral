package cli

import (
	"context"
	"fmt"
	"net"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const (
	sshConfigTimeout   = 5 * time.Second
	sshConfigWaitDelay = time.Second
	sshConfigStdoutCap = 256 << 10
)

// sshSelf is what the check found for one ssh target.
type sshSelf struct {
	Local   bool   // the target leads to this machine
	Address string // the local address it resolved to, when Local
	Unknown string // why it could not tell; empty when it could
}

var (
	sshConfigFor   = runSSHConfig
	lookupIPAddrs  = net.DefaultResolver.LookupIPAddr
	localAddresses = localInterfaceIPs
)

// checkSSHSelf reports whether target leads back to this machine, without
// connecting to it.
func checkSSHSelf(ctx context.Context, target string) sshSelf {
	out, err := sshConfigFor(ctx, target)
	if err != nil {
		return sshSelf{Unknown: fmt.Sprintf("ssh -G %s failed: %v", target, err)}
	}
	cfg := parseSSHConfig(out)
	if cfg.hostname == "" {
		return sshSelf{Unknown: fmt.Sprintf("ssh -G %s printed no hostname", target)}
	}
	if sshConfigProxied(cfg) {
		return sshSelf{Unknown: "reached through a proxy"}
	}
	port, err := sshConfigPort(cfg.port)
	if err != nil {
		return sshSelf{Unknown: err.Error()}
	}
	ips, err := resolveSSHHost(ctx, cfg.hostname)
	if err != nil {
		return sshSelf{Unknown: fmt.Sprintf("looking up %s: %v", cfg.hostname, err)}
	}
	locals, err := localAddresses()
	if err != nil {
		return sshSelf{Unknown: fmt.Sprintf("listing local addresses: %v", err)}
	}
	if addr, ok := matchingLocalIP(ips, locals, port); ok {
		return sshSelf{Local: true, Address: addr}
	}
	return sshSelf{}
}

// runSSHConfig reads ssh's resolved configuration for target with `ssh -G`.
func runSSHConfig(ctx context.Context, target string) ([]byte, error) {
	runCtx, cancel := context.WithTimeout(ctx, sshConfigTimeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "ssh", "-G", "--", target)
	cmd.WaitDelay = sshConfigWaitDelay
	out := &aliasCapWriter{limit: sshConfigStdoutCap}
	cmd.Stdout = out
	runErr := cmd.Run()
	if out.exceeded {
		return nil, fmt.Errorf("ssh -G output is over %d bytes", sshConfigStdoutCap)
	}
	if runErr != nil {
		return nil, runErr
	}
	return out.buf.Bytes(), nil
}

type sshTargetConfig struct {
	hostname     string
	port         string
	proxyJump    string
	proxyCommand string
}

func parseSSHConfig(out []byte) sshTargetConfig {
	var cfg sshTargetConfig
	for _, line := range strings.Split(string(out), "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		switch strings.ToLower(key) {
		case "hostname":
			cfg.hostname = value
		case "port":
			cfg.port = value
		case "proxyjump":
			cfg.proxyJump = value
		case "proxycommand":
			cfg.proxyCommand = value
		}
	}
	return cfg
}

func sshConfigProxied(cfg sshTargetConfig) bool {
	return proxyIsSet(cfg.proxyJump) || proxyIsSet(cfg.proxyCommand)
}

func proxyIsSet(value string) bool {
	value = strings.TrimSpace(value)
	return value != "" && !strings.EqualFold(value, "none")
}

func sshConfigPort(raw string) (int, error) {
	if raw == "" {
		return 22, nil
	}
	port, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("ssh -G printed an invalid port %q", raw)
	}
	return port, nil
}

func resolveSSHHost(ctx context.Context, host string) ([]net.IP, error) {
	if ip := net.ParseIP(host); ip != nil {
		return []net.IP{ip}, nil
	}
	addrs, err := lookupIPAddrs(ctx, host)
	if err != nil {
		return nil, err
	}
	ips := make([]net.IP, 0, len(addrs))
	for _, addr := range addrs {
		ips = append(ips, addr.IP)
	}
	return ips, nil
}

func localInterfaceIPs() ([]net.IP, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	ips := make([]net.IP, 0, len(addrs))
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if !ok {
			continue
		}
		ips = append(ips, ipNet.IP)
	}
	return ips, nil
}

func matchingLocalIP(ips, locals []net.IP, port int) (string, bool) {
	for _, ip := range ips {
		if ipCountsAsLocal(ip, locals, port) {
			return ip.String(), true
		}
	}
	return "", false
}

func ipCountsAsLocal(ip net.IP, locals []net.IP, port int) bool {
	if ip.IsLoopback() {
		return port == 22
	}
	return containsLocalIP(locals, ip)
}

func containsLocalIP(locals []net.IP, target net.IP) bool {
	for _, local := range locals {
		if local.Equal(target) {
			return true
		}
	}
	return false
}

// warnMachineSSHSelf warns when a machine that is not this_machine has an ssh
// target leading back here; contacts alias sync will skip it.
func warnMachineSSHSelf(session *Session, name, ssh, thisMachine string) {
	if ssh == "" || strings.EqualFold(thisMachine, name) {
		return
	}
	found := checkSSHSelf(context.Background(), ssh)
	if !found.Local {
		return
	}
	fmt.Fprintf(session.errOut(),
		"warning: machine %q (ssh %s) leads to this machine (%s); contacts alias sync will skip it\n",
		name, ssh, found.Address)
}
