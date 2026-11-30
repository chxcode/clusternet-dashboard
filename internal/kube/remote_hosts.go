package kube

import (
	"errors"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/validation"
)

// RemoteHost is an operator-configured SSH destination or portal asset link.
// It contains no login credentials. The browser or local SSH client connects.
type RemoteHost struct {
	Name    string `json:"name"`
	SSHHost string `json:"sshHost,omitempty"`
	SSHPort *int   `json:"sshPort,omitempty"`
	SSHUser string `json:"sshUser,omitempty"`
	WebURL  string `json:"webUrl,omitempty"`
}

type remoteHostAccess struct {
	RemoteHost
	Readers []string `json:"readers"`
}

var remoteSSHUser = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,63}$`)

func validRemoteReader(name string) bool {
	return name != "" && name != "*" && len(name) <= 256 && strings.TrimSpace(name) == name && strings.IndexFunc(name, unicode.IsControl) < 0
}

func validRemoteHost(host string) bool {
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.Zone() == ""
	}
	return len(validation.IsDNS1123Subdomain(strings.ToLower(strings.TrimSuffix(host, ".")))) == 0
}

func validRemotePortal(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || !validRemoteHost(u.Hostname()) || u.User != nil || strings.ContainsAny(raw, "\\?#") ||
		strings.Contains(u.Path, "\\") || strings.IndexFunc(u.Path, unicode.IsControl) >= 0 {
		return false
	}
	// Require valid URL authority syntax as understood by both Go and browsers.
	expected := u.Hostname()
	if strings.Contains(expected, ":") {
		expected = "[" + expected + "]"
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 {
			return false
		}
		expected += ":" + port
	}
	return u.Host == expected
}

func validateRemoteHosts(hosts []remoteHostAccess) error {
	seen := make(map[string]bool, len(hosts))
	for _, h := range hosts {
		if h.Name == "" || strings.TrimSpace(h.Name) != h.Name || len(h.Name) > 256 || strings.IndexFunc(h.Name, unicode.IsControl) >= 0 || seen[h.Name] {
			return errors.New("invalid or duplicate host display name")
		}
		seen[h.Name] = true
		if len(h.Readers) == 0 {
			return errors.New("host connection requires a reader")
		}
		for _, reader := range h.Readers {
			if !validRemoteReader(reader) {
				return errors.New("invalid host connection reader")
			}
		}

		if h.SSHHost == "" {
			if h.WebURL == "" || h.SSHUser != "" || h.SSHPort != nil {
				return errors.New("host connection requires an SSH host or web URL")
			}
		} else if !validRemoteHost(h.SSHHost) || (h.SSHUser != "" && !remoteSSHUser.MatchString(h.SSHUser)) ||
			(h.SSHPort != nil && (*h.SSHPort < 1 || *h.SSHPort > 65535)) {
			return errors.New("invalid SSH host, user, or port")
		}
		if h.WebURL != "" && !validRemotePortal(h.WebURL) {
			return errors.New("host web URL must be an HTTPS asset link without credentials, queries or fragments")
		}
	}
	return nil
}

func (t *RemoteTransport) HasRemoteDiagnostics() bool {
	return t != nil && t.client != nil
}

func (t *RemoteTransport) HasHostConnections() bool {
	if t != nil {
		for _, cluster := range t.clusters {
			if len(cluster.Hosts) > 0 {
				return true
			}
		}
	}
	return false
}

// HostConnections reads only the local directory. In particular a child with
// an offline Agent can still be reached through a separately managed bastion.
func (t *RemoteTransport) HostConnections(clusterID, user string) ([]RemoteHost, error) {
	if !clusterUUID.MatchString(clusterID) {
		return nil, apierrors.NewBadRequest("请选择有效的子集群 ID")
	}
	var out []RemoteHost
	if t != nil {
		for _, host := range t.clusters[clusterID].Hosts {
			if slices.Contains(host.Readers, user) {
				out = append(out, host.RemoteHost)
			}
		}
	}
	if len(out) == 0 {
		return nil, apierrors.NewForbidden(schema.GroupResource{Resource: "host-connections"}, "", errors.New("当前账户没有可用的主机连接"))
	}
	return out, nil
}
