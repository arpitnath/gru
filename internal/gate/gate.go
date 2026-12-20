// Package gate is the single exit to the network. It decides whether each request may be sent and each
// connection made, and it is the only place a secret becomes its real value.
package gate

import (
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"sync"
	"syscall"

	"github.com/arpitnath/gru/internal/model"
)

type Gate struct {
	policy Policy
	path   string
	broken error
	vault  *Vault
	// counting guards sent: redirects of requests sent together are checked at the same time.
	counting sync.Mutex
	sent     int
}

// Request is what the Gate needs to know about a request before it leaves.
type Request struct {
	Method      string
	URL         string
	Environment string
	// Secrets are the names of the secrets the request carries.
	Secrets []string
	// Home is the host, with its port, of the request's own URL as written in the collection. Empty for a
	// request that is not in a collection, or whose host was only known while running.
	Home string
}

// Decision is the Gate's answer for one request.
type Decision = model.Decision

// Blocked is the error of a connection or a redirect the Gate refused.
type Blocked struct{ Decision Decision }

func (b *Blocked) Error() string { return "blocked: " + b.Decision.Rule }

func New(policyPath string, vault *Vault) *Gate {
	policy, err := loadPolicy(policyPath)
	return &Gate{policy: policy, path: policyPath, broken: err, vault: vault}
}

func block(fix, rule string, args ...any) Decision {
	return Decision{Rule: fmt.Sprintf(rule, args...), Fix: fix}
}

func matches(pattern, host string) bool {
	if suffix, ok := strings.CutPrefix(pattern, "*."); ok {
		return strings.HasSuffix(host, "."+suffix)
	}
	return pattern == host
}

func anyMatch(patterns []string, host string) bool {
	return slices.ContainsFunc(patterns, func(p string) bool { return matches(p, host) })
}

// Check decides whether a request may be sent. An allowed request counts toward the run's ceiling.
func (g *Gate) Check(r Request) Decision {
	if g.broken != nil {
		return block("Fix the file, or remove it to use the defaults", "the policy file %s cannot be read: %v", g.path, g.broken)
	}
	target, err := url.Parse(r.URL)
	if err != nil || target.Hostname() == "" {
		return block("Check the request's url and the variables it uses", "the url %q has no host", r.URL)
	}
	host := target.Hostname()
	edit := "A human can change this in " + g.path

	if anyMatch(g.policy.Hosts.Deny, host) {
		return block(edit, "host %s is on the policy's deny list", host)
	}
	if len(g.policy.Hosts.Allow) > 0 && !anyMatch(g.policy.Hosts.Allow, host) {
		return block(edit, "host %s is not on the policy's allow list", host)
	}
	if rule, protected := g.policy.Environments[r.Environment]; protected {
		if !slices.ContainsFunc(rule.Methods, func(m string) bool { return strings.EqualFold(m, r.Method) }) {
			return block(edit, "environment %s allows only %s, and this is a %s", r.Environment, strings.Join(rule.Methods, ", "), r.Method)
		}
	}
	for _, name := range r.Secrets {
		if target.Host == r.Home && r.Home != "" {
			continue
		}
		if anyMatch(g.policy.Secrets[name].Hosts, host) {
			continue
		}
		return block("To allow it, a human adds "+host+" under secrets."+name+".hosts in "+g.path,
			"the secret %s may not be sent to %s: it belongs to the host of the request it was written for", name, target.Host)
	}
	g.counting.Lock()
	defer g.counting.Unlock()
	if g.sent >= g.policy.Ceiling {
		return block(edit, "this run has reached its ceiling of %d requests", g.policy.Ceiling)
	}
	g.sent++
	return Decision{Allowed: true}
}

// Readable reports whether a human has allowed scripts to read a secret's real value.
func (g *Gate) Readable(name string) bool {
	return g.policy.Secrets[name].Scripts == "readable"
}

func checkAddress(address string) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return nil
	}
	if ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.Equal(net.ParseIP("fd00:ec2::254")) {
		return &Blocked{block("", "address %s is a cloud metadata or link-local address", host)}
	}
	return nil
}

// Control runs as each connection is about to be made, after the name has been looked up, so a name that
// resolves to a blocked address is caught too.
func (g *Gate) Control(network, address string, _ syscall.RawConn) error {
	return checkAddress(address)
}
