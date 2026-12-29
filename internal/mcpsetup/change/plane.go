package change

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"path/filepath"
	"slices"
	"unicode/utf8"

	"github.com/guardana/control/internal/brand"
	"github.com/guardana/control/internal/files"
	"github.com/guardana/control/internal/gatewayconfig"
	"github.com/guardana/control/internal/keytext"
	"github.com/guardana/control/internal/listenerauth"
	"github.com/guardana/control/internal/loopback"
	"github.com/guardana/control/internal/mcpsetup"
	"github.com/guardana/control/internal/mcpsetup/inventory"
	"github.com/guardana/control/pkg/contract"
)

// maxConfigBytes is the size the configuration's loader takes.
const maxConfigBytes = 1 << 20

// Plane is one plane's configuration as a plan is made from it. The zero
// value is no plane and is refused. It holds the upstream's arguments, so it
// is never printed: Facts is what may be.
type Plane struct {
	facts    Facts
	upstream gatewayconfig.UpstreamConfig
}

// Facts is what a plan relies on of a plane's configuration file. The plane's
// own environment may set other values over the file's, which no reader of the
// file can see.
type Facts struct {
	// Config is the file's absolute path, and SHA256 the digest of its bytes.
	Config string `json:"config"`
	SHA256 string `json:"config_sha256"`
	// Listener is the listener's kind, and Address its loopback IP address and
	// port.
	Listener string `json:"listener"`
	Address  string `json:"address"`
	// Authenticator is how the listener tells who calls.
	Authenticator string `json:"authenticator"`
	Mode          string `json:"mode"`
	// Principal and Agent are who a call is recorded as. Where callers bring a
	// token, the principal is the token's instead.
	Principal string `json:"principal"`
	Agent     string `json:"agent"`
	// Upstream is the plane's one upstream in the words of a server entry.
	Upstream inventory.Entry `json:"upstream"`
	// Overrides counts the tools the operator has classified.
	Overrides int `json:"overrides"`
}

// Facts is the plane as a plan holds it.
func (p Plane) Facts() Facts { return p.facts }

// afterDigest runs between the digest of a configuration and its loading,
// where a test changes the file.
var afterDigest = func() {}

// ReadPlane reads the plane's configuration file at path as its loader does,
// with no environment: the one this runs in is not the plane's. It refuses a
// plane no entry can send a client to.
func ReadPlane(path string) (Plane, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return Plane{}, fmt.Errorf("%w: %w", ErrPlane, err)
	}
	before, err := digestOf(path)
	if err != nil {
		return Plane{}, err
	}
	afterDigest()
	cfg, err := LoadPlane(path)
	if err != nil {
		return Plane{}, err
	}
	after, err := digestOf(path)
	if err != nil {
		return Plane{}, err
	}
	if before != after {
		return Plane{}, ErrPlaneChanged
	}
	return planeOf(cfg, after)
}

// LoadPlane is the configuration as its loader reads it with no environment.
// What the loader refuses is not repeated, since its text may hold an endpoint.
func LoadPlane(path string) (*gatewayconfig.Config, error) {
	cfg, err := gatewayconfig.Load(path, nil)
	if err != nil {
		return nil, ErrPlane.of("the configuration does not load; " + brand.Gateway + " doctor --config says why")
	}
	return cfg, nil
}

func digestOf(path string) (string, error) {
	raw, err := files.ReadRegular(path, maxConfigBytes, 0)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrPlane, err)
	}
	return digest(raw), nil
}

func planeOf(cfg *gatewayconfig.Config, sum string) (Plane, error) {
	l := cfg.Listener
	if !slices.Contains(listeners, l.Kind) {
		return Plane{}, ErrListener
	}
	if cfg.Runs.Dir != "" {
		return Plane{}, ErrRunToken
	}
	address, err := addressOf(l.Address)
	if err != nil {
		return Plane{}, err
	}
	if !slices.Contains(modes, cfg.ModeName) {
		return Plane{}, ErrMode
	}
	if len(cfg.Upstreams) != 1 {
		return Plane{}, fmt.Errorf("%w: it has %d", ErrUpstreams, len(cfg.Upstreams))
	}
	up := cfg.Upstreams[0]
	shown, err := entryOf(up)
	if err != nil {
		return Plane{}, fmt.Errorf("%w: %w", ErrPlane, err)
	}
	p := Plane{upstream: up, facts: Facts{
		Config: cfg.File(), SHA256: sum,
		Listener: l.Kind, Address: address.String(), Authenticator: l.AuthenticatorKind,
		Mode: cfg.ModeName, Principal: l.PrincipalID, Agent: l.AgentID,
		Upstream: shown, Overrides: len(cfg.Overrides),
	}}
	if err := p.facts.check(); err != nil {
		return Plane{}, fmt.Errorf("%w: %w", ErrPlane, err)
	}
	return p, nil
}

var (
	listeners = []string{gatewayconfig.ListenerStatelessHTTP, gatewayconfig.ListenerStatefulHTTP}
	// modes are the ones a plane starts in.
	modes = []string{gatewayconfig.ModeObserve, gatewayconfig.ModeApprove, gatewayconfig.ModeEnforce, gatewayconfig.ModeLockdown}
)

// addressOf reads a listener's address, an IPv4 address mapped into IPv6 as
// the IPv4 one it binds.
func addressOf(address string) (netip.AddrPort, error) {
	if loopback.Check(address) != nil {
		return netip.AddrPort{}, ErrNotLoopback
	}
	a, err := netip.ParseAddrPort(address)
	if err != nil {
		return netip.AddrPort{}, ErrNotLoopback
	}
	if a.Port() == 0 {
		return netip.AddrPort{}, ErrNoPort
	}
	return netip.AddrPortFrom(a.Addr().Unmap(), a.Port()), nil
}

// entryOf is the upstream redacted as the server entry that says the same.
func entryOf(up gatewayconfig.UpstreamConfig) (inventory.Entry, error) {
	members := map[string]any{"type": mcpsetup.TransportHTTP, "url": up.Endpoint}
	if up.Command != "" {
		members = map[string]any{"type": mcpsetup.TransportStdio, "command": up.Command, "args": append([]string{}, up.Args...)}
		variables := map[string]string{}
		for _, name := range up.Env {
			variables[name] = ""
		}
		members["env"] = variables
	}
	raw, err := json.Marshal(members)
	if err != nil {
		return inventory.Entry{}, err
	}
	r, err := mcpsetup.Redact(mcpsetup.Server{Name: up.Name, Value: raw})
	return inventory.Entry(r), err
}

// check refuses facts ReadPlane does not make. The upstream's words are held
// to the redaction's rule by the plan that holds them.
func (f Facts) check() error {
	address, err := addressOf(f.Address)
	pathWrong := !filepath.IsAbs(f.Config) || filepath.Clean(f.Config) != f.Config ||
		len(f.Config) > inventory.MaxPathBytes || !utf8.ValidString(f.Config)
	up := f.Upstream
	known := up.Transport == mcpsetup.TransportStdio || up.Transport == mcpsetup.TransportHTTP
	return firstWrong([]part{
		{"the path of the plane's configuration", pathWrong},
		{"the digest of the plane's configuration", !isDigest(f.SHA256)},
		{"the plane's listener", !slices.Contains(listeners, f.Listener)},
		{"the plane's address", err != nil || address.String() != f.Address},
		{"the plane's authenticator", !slices.Contains(listenerauth.Kinds(), f.Authenticator)},
		{"the plane's mode", !slices.Contains(modes, f.Mode)},
		{"the plane's principal or agent", !isID(f.Principal) || !isID(f.Agent)},
		{"the plane's overrides", f.Overrides < 0},
		{"the plane's upstream", !known || up.OtherMembers != 0 || up.Headers != nil},
	})
}

func isID(s string) bool { return contract.CheckID(s) == nil && !keytext.Holds(s) }

// asksForToken reports whether the listener refuses a call without a token.
func (f Facts) asksForToken() bool { return f.Authenticator == string(listenerauth.KindTokenFile) }
