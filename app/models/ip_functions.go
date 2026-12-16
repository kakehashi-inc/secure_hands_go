package models

import (
	"database/sql/driver"
	"net/netip"
	"strings"

	"modernc.org/sqlite"
)

// Prefix lengths of the truncated recording of IP addresses (logs.ip_mode
// truncated): an IPv4 address keeps its /24 network and an IPv6 address
// its /48 network.
const (
	TruncatedIPv4Bits = 24
	TruncatedIPv6Bits = 48
)

// SQL functions that every connection of the process has:
//   - sh_ip_match(ip, prefix) is 1 when the recorded IP ip (an address, or a
//     truncated network "address/length") overlaps the network prefix
//     ("address/length"): the address lies in it, or the network contains
//     it or lies in it. It is 0 for any other value and NULL for NULL.
//   - sh_ip_truncate(ip) is the truncated form of the recorded IP ip: the /24
//     or /48 network of an address, a network unchanged, NULL for NULL or a
//     value that is neither.
func init() {
	sqlite.MustRegisterDeterministicScalarFunction("sh_ip_match", 2, sqlIPMatch)
	sqlite.MustRegisterDeterministicScalarFunction("sh_ip_truncate", 1, sqlIPTruncate)
}

// sqlIPMatch implements sh_ip_match.
func sqlIPMatch(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
	stored, ok1 := args[0].(string)
	cond, ok2 := args[1].(string)
	if !ok1 || !ok2 {
		return nil, nil
	}
	p, err := netip.ParsePrefix(cond)
	if err != nil {
		return int64(0), nil
	}
	if IPMatches(stored, p) {
		return int64(1), nil
	}
	return int64(0), nil
}

// sqlIPTruncate implements sh_ip_truncate.
func sqlIPTruncate(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
	stored, ok := args[0].(string)
	if !ok {
		return nil, nil
	}
	if t, ok := TruncateRecordedIP(stored); ok {
		return t, nil
	}
	return nil, nil
}

// IPMatches reports whether the recorded IP stored (an address or a
// truncated network) overlaps the network p.
func IPMatches(stored string, p netip.Prefix) bool {
	if strings.Contains(stored, "/") {
		n, err := netip.ParsePrefix(stored)
		return err == nil && n.Overlaps(p)
	}
	a, err := netip.ParseAddr(stored)
	return err == nil && p.Contains(a.Unmap())
}

// TruncateRecordedIP returns the truncated form of the recorded IP stored:
// the /24 network of an IPv4 address or the /48 network of an IPv6 address,
// and a network as it is. It reports false for a value that is neither.
func TruncateRecordedIP(stored string) (string, bool) {
	if strings.Contains(stored, "/") {
		if _, err := netip.ParsePrefix(stored); err != nil {
			return "", false
		}
		return stored, true
	}
	a, err := netip.ParseAddr(stored)
	if err != nil {
		return "", false
	}
	return TruncatedPrefix(a).String(), true
}

// TruncatedPrefix returns the network that the truncated recording keeps of
// a: its /24 for IPv4 (an IPv4-mapped IPv6 address included) and its /48 for
// IPv6.
func TruncatedPrefix(a netip.Addr) netip.Prefix {
	a = a.Unmap().WithZone("")
	bits := TruncatedIPv6Bits
	if a.Is4() {
		bits = TruncatedIPv4Bits
	}
	p, _ := a.Prefix(bits)
	return p
}

// addIPCondition adds to w the condition that the recorded IP in col
// overlaps p. A single address is compared with its full and truncated
// forms, which the index on col serves; a wider network goes through
// sh_ip_match.
func (w *sqlWhere) addIPCondition(col string, p netip.Prefix) {
	if p.IsSingleIP() {
		a := p.Addr()
		w.add(col+" IN (?, ?)", a.String(), TruncatedPrefix(a).String())
		return
	}
	w.add("sh_ip_match("+col+", ?) = 1", p.String())
}
