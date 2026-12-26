package intake

import (
	"net/netip"
	"slices"
	"strings"
)

const maxNetworks = 100

// parseNetworks reads the networks a source accepts deliveries from, in the
// order given and in canonical form, so the check for a repeat and the
// catalog compare networks and not spellings. It reports false when an entry
// can't be read, names every address there is, or repeats another, and when
// there are none or too many.
func parseNetworks(entries []string) ([]netip.Prefix, bool) {
	if len(entries) < 1 || len(entries) > maxNetworks {
		return nil, false
	}
	networks := make([]netip.Prefix, 0, len(entries))
	for _, entry := range entries {
		network, ok := parseNetwork(trimField(entry))
		if !ok || slices.Contains(networks, network) {
			return nil, false
		}
		networks = append(networks, network)
	}
	return networks, true
}

func parseNetwork(entry string) (netip.Prefix, bool) {
	var network netip.Prefix
	if strings.Contains(entry, "/") {
		// ParsePrefix refuses a zone.
		prefix, err := netip.ParsePrefix(entry)
		if err != nil {
			return netip.Prefix{}, false
		}
		network = prefix
	} else {
		address, err := netip.ParseAddr(entry)
		if err != nil || address.Zone() != "" {
			return netip.Prefix{}, false
		}
		network = netip.PrefixFrom(address, address.BitLen())
	}
	// A range of IPv4 addresses in IPv6 form never matches, because the server
	// compares a connecting address as IPv4. A shorter prefix than /96 is a
	// range of IPv6.
	if network.Addr().Is4In6() && network.Bits() >= 96 {
		network = netip.PrefixFrom(network.Addr().Unmap(), network.Bits()-96)
	}
	return network.Masked(), network.Bits() > 0
}
