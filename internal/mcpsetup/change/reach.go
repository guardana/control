package change

import (
	"encoding/json"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"github.com/guardana/control/internal/mcpsetup"
)

// reach is whether a client that connects to an address reaches the plane's
// listener, whatever the path: the listener answers on any.
type reach int

const (
	reachesNot reach = iota
	// mayReach is an address of which programs read more than one thing, or one
	// that holds what the client's environment says.
	mayReach
	reaches
)

// reachedBy reads address twice: by its text, and as a client's URL parser
// does, which corrects what the text has wrong. Only an address both read as
// the listener's is certain to be.
func (f Facts) reachedBy(address string) reach {
	listener, err := addressOf(f.Address)
	switch {
	case err != nil || namesListener(address, listener):
		return reaches
	case mayName(address, listener):
		return mayReach
	}
	return reachesNot
}

// mostReached is the most any entry of the file reaches the plane, and the name
// of the first that does so.
func mostReached(servers []mcpsetup.Server, plane Facts) (most reach, by string) {
	for _, s := range servers {
		var members map[string]json.RawMessage
		var address string
		// An entry that is not one, or that has no URL, reaches nothing.
		if json.Unmarshal(s.Value, &members) == nil && json.Unmarshal(members["url"], &address) == nil {
			if r := plane.reachedBy(address); r > most {
				most, by = r, s.Name
			}
		}
	}
	return most, by
}

func namesListener(address string, listener netip.AddrPort) bool {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "http" {
		return false
	}
	port := uint64(80)
	if u.Port() != "" {
		if port, err = strconv.ParseUint(u.Port(), 10, 16); err != nil {
			return false
		}
	}
	if port != uint64(listener.Port()) {
		return false
	}
	ip, err := netip.ParseAddr(u.Hostname())
	return isLocalhost(u.Hostname()) || err == nil && ip.Unmap() == listener.Addr()
}

// isLocalhost reports whether host is localhost or a name under it, which are
// reserved for the machine that asks.
func isLocalhost(host string) bool {
	host = strings.TrimSuffix(host, ".")
	return strings.EqualFold(host[strings.LastIndex(host, ".")+1:], "localhost")
}

// reference stands in the place of each ${...} an address holds. A control
// character that was there itself is as little to be read.
const reference = "\x00"

// mayName reports whether a URL parser of a client's may read address as the
// listener's, or could for some value of what it refers to. The parser drops
// the space around the address and the line breaks in it, takes a backslash
// for a slash and any number of them after the scheme.
func mayName(address string, listener netip.AddrPort) bool {
	address = strings.TrimFunc(address, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || r == '\ufeff' })
	address = withoutReferences(strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(address))
	scheme, rest, found := strings.Cut(address, ":")
	if strings.Contains(scheme, reference) {
		return true
	}
	if !found || !strings.EqualFold(scheme, "http") {
		return false
	}
	authority := strings.TrimLeft(rest, `/\`)
	if end := strings.IndexAny(authority, `/\?#`); end >= 0 {
		authority = authority[:end]
	}
	host := authority[strings.LastIndex(authority, "@")+1:]
	if strings.Contains(host, reference) {
		return true
	}
	port := "80"
	if at := strings.LastIndex(host, ":"); at > strings.LastIndex(host, "]") {
		if host[at+1:] != "" {
			port = host[at+1:]
		}
		host = host[:at]
	}
	// A port no program should take is one some program may cut to size.
	if n, err := strconv.ParseUint(port, 10, 16); err == nil && n != uint64(listener.Port()) {
		return false
	}
	return mayBeHost(host, listener.Addr())
}

// withoutReferences is s with each ${...} as one character. One that is not
// closed takes the rest.
func withoutReferences(s string) string {
	var out strings.Builder
	for {
		before, after, found := strings.Cut(s, "${")
		out.WriteString(before)
		if !found {
			return out.String()
		}
		out.WriteString(reference)
		_, s, _ = strings.Cut(after, "}")
	}
}

// mayBeHost reports whether host may be the listener's address, or this
// machine's in another spelling. A name with a letter in it is none, but for
// localhost and those under it: what a name resolves to is not asked.
func mayBeHost(host string, listener netip.Addr) bool {
	host, err := url.PathUnescape(host)
	if err != nil {
		return true
	}
	host = strings.ToLower(strings.TrimSuffix(strings.Map(narrow, host), "."))
	// Another alphabet's letter may stand for one of ours, by a table a client
	// has and this package has not.
	if host == "" || isLocalhost(host) || strings.ContainsFunc(host, func(r rune) bool { return r > unicode.MaxASCII }) {
		return true
	}
	if ip, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
		ip = ip.WithZone("").Unmap()
		return ip == listener || ip.IsUnspecified()
	}
	here, isAddress := hereByNumbers(host)
	return here || !isAddress && !strings.ContainsAny(host, "abcdefghijklmnopqrstuvwxyz")
}

// hereByNumbers reports whether host is an address by the old reading, and
// whether it is this machine's. Parsers differ in what a zero before a number
// says of it, so either reading will do.
func hereByNumbers(host string) (here, isAddress bool) {
	for _, afterZero := range []int{8, 10} {
		if ip, ok := oldIPv4(host, afterZero); ok {
			here, isAddress = here || ip.IsLoopback() || ip.IsUnspecified(), true
		}
	}
	return here, isAddress
}

// narrow is a full-width character as the plain one a host is read with.
func narrow(r rune) rune {
	switch {
	case r >= '\uff01' && r <= '\uff5e':
		return r - 0xfee0
	case r == '\u3002' || r == '\uff61':
		return '.'
	}
	return r
}

// oldIPv4 reads an address as inet_aton does: one to four numbers, hexadecimal
// after 0x and in the base given after another zero, the last of which fills
// the bytes the others leave.
func oldIPv4(host string, afterZero int) (netip.Addr, bool) {
	parts := strings.Split(host, ".")
	if len(parts) > 4 {
		return netip.Addr{}, false
	}
	var all uint64
	for i, part := range parts {
		base := 10
		if hex, found := strings.CutPrefix(part, "0x"); found {
			part, base = "0"+hex, 16
		} else if len(part) > 1 && part[0] == '0' {
			base = afterZero
		}
		width := 8
		if i == len(parts)-1 {
			width = 8 * (4 - i)
		}
		n, err := strconv.ParseUint(part, base, width)
		if err != nil {
			return netip.Addr{}, false
		}
		all = all<<width | n
	}
	return netip.AddrFrom4([4]byte{byte(all >> 24), byte(all >> 16), byte(all >> 8), byte(all)}), true
}
