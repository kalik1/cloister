package core

import (
	"fmt"
	"net/netip"
	"slices"
)

// parseCIDR reads a network, also written as one of its addresses (10.100.0.1/18) or as a bare address.
func parseCIDR(s string) (netip.Prefix, error) {
	if a, err := netip.ParseAddr(s); err == nil {
		return netip.PrefixFrom(a, a.BitLen()), nil
	}
	p, err := netip.ParsePrefix(s)
	if err != nil {
		return netip.Prefix{}, fmt.Errorf("%q is not a network: write it as 192.0.2.0/24", s)
	}
	return p.Masked(), nil
}

// normalizeCIDRs cleans a list: one spelling each, sorted, without networks that another one holds. What cannot be
// read is reported by the second result.
func normalizeCIDRs(in []string) (out []string, bad []string) {
	var ps []netip.Prefix
	for _, s := range in {
		p, err := parseCIDR(s)
		if err != nil {
			bad = append(bad, s)
			continue
		}
		ps = append(ps, p)
	}
	slices.SortFunc(ps, func(a, b netip.Prefix) int {
		if c := a.Addr().Compare(b.Addr()); c != 0 {
			return c
		}
		return a.Bits() - b.Bits()
	})
	var kept []netip.Prefix
	for _, p := range ps {
		if !slices.ContainsFunc(kept, func(k netip.Prefix) bool { return contains(k, p) }) {
			kept = append(kept, p)
			out = append(out, p.String())
		}
	}
	return out, bad
}

// contains says whether inner lies in outer.
func contains(outer, inner netip.Prefix) bool {
	return outer.Addr().Is4() == inner.Addr().Is4() && outer.Bits() <= inner.Bits() && outer.Contains(inner.Addr())
}

// overlapping finds the first network of the list that shares an address with cidr.
func overlapping(cidr string, list []string) (string, bool) {
	p, err := parseCIDR(cidr)
	if err != nil {
		return "", false
	}
	for _, s := range list {
		if q, err := parseCIDR(s); err == nil && p.Overlaps(q) {
			return s, true
		}
	}
	return "", false
}

// within finds the first network of the list that holds cidr whole, or is the same.
func within(cidr string, list []string) (string, bool) {
	p, err := parseCIDR(cidr)
	if err != nil {
		return "", false
	}
	for _, s := range list {
		if q, err := parseCIDR(s); err == nil && contains(q, p) {
			return s, true
		}
	}
	return "", false
}

// holesIn are the networks of the list inside cidr, for the "except" of a network policy, which refuses others.
func holesIn(cidr string, list []string) []string {
	p, err := parseCIDR(cidr)
	if err != nil {
		return nil
	}
	var out []string
	for _, s := range list {
		if q, err := parseCIDR(s); err == nil && contains(p, q) && p != q {
			out = append(out, q.String())
		}
	}
	return out
}

// nthAddress is the network's address number n: the API Service is 1, DNS is 10.
func nthAddress(cidr string, n int) (string, error) {
	p, err := parseCIDR(cidr)
	if err != nil {
		return "", err
	}
	a := p.Addr()
	for range n {
		a = a.Next()
	}
	if !p.Contains(a) {
		return "", fmt.Errorf("the network %s is too small", cidr)
	}
	return a.String(), nil
}
