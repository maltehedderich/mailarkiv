package intake

import (
	"fmt"
	"net/netip"
	"slices"
	"testing"
)

func prefixes(networks ...string) []netip.Prefix {
	parsed := make([]netip.Prefix, len(networks))
	for i, network := range networks {
		parsed[i] = netip.MustParsePrefix(network)
	}
	return parsed
}

func TestParseNetworks(t *testing.T) {
	for _, tt := range []struct {
		name  string
		input []string
		want  []netip.Prefix
	}{
		{"an IPv4 address", []string{"192.0.2.10"}, prefixes("192.0.2.10/32")},
		{"an IPv6 address", []string{"2001:db8::1"}, prefixes("2001:db8::1/128")},
		{"ranges", []string{"192.0.2.0/24", "2001:db8::/64"}, prefixes("192.0.2.0/24", "2001:db8::/64")},
		{"the order given", []string{"203.0.113.5", "192.0.2.1", "198.51.100.0/25"},
			prefixes("203.0.113.5/32", "192.0.2.1/32", "198.51.100.0/25")},
		{"host bits", []string{"192.0.2.7/24", "2001:db8::7/64"}, prefixes("192.0.2.0/24", "2001:db8::/64")},
		{"an IPv4 address written as IPv6", []string{"::ffff:192.0.2.1"}, prefixes("192.0.2.1/32")},
		{"an IPv4 range written as IPv6", []string{"::ffff:192.0.2.0/120"}, prefixes("192.0.2.0/24")},
		{"an IPv4 range written as IPv6 with host bits", []string{"::ffff:192.0.2.7/120"}, prefixes("192.0.2.0/24")},
		{"another spelling of an IPv6 address", []string{"2001:0DB8:0:0::0001"}, prefixes("2001:db8::1/128")},
		{"the widest ranges", []string{"128.0.0.0/1", "8000::/1"}, prefixes("128.0.0.0/1", "8000::/1")},
		{"overlapping ranges", []string{"192.0.2.0/24", "192.0.2.0/25", "192.0.2.1"},
			prefixes("192.0.2.0/24", "192.0.2.0/25", "192.0.2.1/32")},
		{"pasted padding", []string{" 192.0.2.1\t", "\u200b192.0.2.2\ufeff"}, prefixes("192.0.2.1/32", "192.0.2.2/32")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := parseNetworks(tt.input)
			if !ok || !slices.Equal(got, tt.want) {
				t.Errorf("parseNetworks(%q) = %v, %t; want %v", tt.input, got, ok, tt.want)
			}
		})
	}
}

func TestParseNetworksRefuses(t *testing.T) {
	for _, tt := range []struct {
		name  string
		input []string
	}{
		{"nothing", nil},
		{"an empty entry", []string{""}},
		{"an empty entry beside a good one", []string{"192.0.2.1", " "}},
		{"a host name", []string{"mail.example.test"}},
		{"a port", []string{"192.0.2.1:25"}},
		{"brackets", []string{"[2001:db8::1]"}},
		{"a range between two addresses", []string{"192.0.2.1-192.0.2.9"}},
		{"two addresses in one entry", []string{"192.0.2.1, 192.0.2.2"}},
		{"a prefix length over 32", []string{"192.0.2.0/33"}},
		{"a prefix length over 128", []string{"2001:db8::/129"}},
		{"a network mask", []string{"192.0.2.0/255.255.255.0"}},
		{"every IPv4 address", []string{"0.0.0.0/0"}},
		{"every IPv4 address, with host bits", []string{"192.0.2.1/0"}},
		{"every IPv6 address", []string{"::/0"}},
		{"every IPv4 address written as IPv6", []string{"::ffff:0:0/96"}},
		{"a zone", []string{"fe80::1%eth0"}},
		{"a zone in a range", []string{"fe80::%eth0/64"}},
		{"a repeat", []string{"192.0.2.1", "192.0.2.1"}},
		{"a repeat as a range", []string{"192.0.2.1", "192.0.2.1/32"}},
		{"a repeat after host bits are cleared", []string{"192.0.2.0/24", "192.0.2.7/24"}},
		{"a repeat written as IPv6", []string{"192.0.2.1", "::ffff:192.0.2.1"}},
		{"a repeated range written as IPv6", []string{"192.0.2.0/24", "::ffff:192.0.2.0/120"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got, ok := parseNetworks(tt.input); ok {
				t.Errorf("parseNetworks(%q) = %v, want it refused", tt.input, got)
			}
		})
	}
}

func TestParseNetworksCount(t *testing.T) {
	var networks []string
	for i := range 101 {
		networks = append(networks, fmt.Sprintf("192.0.2.%d", i))
	}
	if got, ok := parseNetworks(networks[:100]); !ok || len(got) != 100 {
		t.Errorf("100 networks gave %d, %t; want all of them", len(got), ok)
	}
	if _, ok := parseNetworks(networks); ok {
		t.Error("101 networks were accepted")
	}
}
