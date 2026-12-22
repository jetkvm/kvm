package tailscale

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"

	"github.com/google/nftables"
	"github.com/google/nftables/binaryutil"
	"github.com/google/nftables/expr"
	"github.com/vishvananda/netlink"
	"golang.org/x/sys/unix"
)

const forwardTable = "jetkvm-exit-node"

var (
	forwardModules = []string{"nf_tables", "nft_ct", "nft_masq", "nft_chain_nat"}
	forwardSysctls = []string{
		"/proc/sys/net/ipv4/ip_forward",
		"/proc/sys/net/ipv6/conf/all/forwarding",
	}

	// Non-internet ranges that an exit node must never forward to, matching
	// Tailscale's default-route exclusion set plus loopback and IPv6 ULA.
	exitNodeBlockedPrefixes = []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("172.16.0.0/12"),
		netip.MustParsePrefix("192.168.0.0/16"),
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("169.254.0.0/16"),
		netip.MustParsePrefix("127.0.0.0/8"),
		netip.MustParsePrefix("224.0.0.0/4"),
		netip.MustParsePrefix("fc00::/7"),
		netip.MustParsePrefix("fe80::/10"),
		netip.MustParsePrefix("::1/128"),
		netip.MustParsePrefix("ff00::/8"),
	}
)

func setForwarding(tun string, on bool) error {
	if !on {
		return errors.Join(writeForwardSysctls("0"), removeForwardRules())
	}
	for _, module := range forwardModules {
		if out, err := exec.Command("modprobe", module).CombinedOutput(); err != nil {
			return fmt.Errorf("failed to load the kernel module %s: %w: %s", module, err, out)
		}
	}
	if err := addForwardRules(tun); err != nil {
		return fmt.Errorf("failed to add the firewall rules: %w", err)
	}
	return writeForwardSysctls("1")
}

func writeForwardSysctls(value string) error {
	var errs []error
	for _, path := range forwardSysctls {
		errs = append(errs, os.WriteFile(path, []byte(value), 0o644))
	}
	return errors.Join(errs...)
}

func addForwardRules(tun string) error {
	conn, err := nftables.New()
	if err != nil {
		return err
	}

	table := &nftables.Table{Family: nftables.TableFamilyINet, Name: forwardTable}
	conn.AddTable(table)
	conn.DelTable(table)
	conn.AddTable(table)

	drop := nftables.ChainPolicyDrop
	forward := conn.AddChain(&nftables.Chain{
		Name:     "forward",
		Table:    table,
		Type:     nftables.ChainTypeFilter,
		Hooknum:  nftables.ChainHookForward,
		Priority: nftables.ChainPriorityFilter,
		Policy:   &drop,
	})
	for _, pfx := range blockedExitDestinations(tun) {
		exprs := []expr.Any{
			&expr.Meta{Key: expr.MetaKeyIIFNAME, Register: 1},
			&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: ifname(tun)},
		}
		exprs = append(exprs, prefixMatchExprs(true, pfx)...)
		exprs = append(exprs, &expr.Verdict{Kind: expr.VerdictDrop})
		conn.AddRule(&nftables.Rule{
			Table: table,
			Chain: forward,
			Exprs: exprs,
		})
	}
	conn.AddRule(&nftables.Rule{
		Table: table,
		Chain: forward,
		Exprs: []expr.Any{
			&expr.Meta{Key: expr.MetaKeyIIFNAME, Register: 1},
			&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: ifname(tun)},
			&expr.Verdict{Kind: expr.VerdictAccept},
		},
	})
	conn.AddRule(&nftables.Rule{
		Table: table,
		Chain: forward,
		Exprs: []expr.Any{
			&expr.Meta{Key: expr.MetaKeyOIFNAME, Register: 1},
			&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: ifname(tun)},
			&expr.Ct{Key: expr.CtKeySTATE, Register: 1},
			&expr.Bitwise{
				SourceRegister: 1,
				DestRegister:   1,
				Len:            4,
				Mask:           binaryutil.NativeEndian.PutUint32(expr.CtStateBitESTABLISHED | expr.CtStateBitRELATED),
				Xor:            binaryutil.NativeEndian.PutUint32(0),
			},
			&expr.Cmp{Op: expr.CmpOpNeq, Register: 1, Data: binaryutil.NativeEndian.PutUint32(0)},
			&expr.Verdict{Kind: expr.VerdictAccept},
		},
	})

	postrouting := conn.AddChain(&nftables.Chain{
		Name:     "postrouting",
		Table:    table,
		Type:     nftables.ChainTypeNAT,
		Hooknum:  nftables.ChainHookPostrouting,
		Priority: nftables.ChainPriorityNATSource,
	})
	conn.AddRule(&nftables.Rule{
		Table: table,
		Chain: postrouting,
		Exprs: []expr.Any{
			&expr.Meta{Key: expr.MetaKeyIIFNAME, Register: 1},
			&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: ifname(tun)},
			&expr.Meta{Key: expr.MetaKeyOIFNAME, Register: 1},
			&expr.Cmp{Op: expr.CmpOpNeq, Register: 1, Data: ifname(tun)},
			&expr.Masq{},
		},
	})

	return conn.Flush()
}

func removeForwardRules() error {
	conn, err := nftables.New()
	if err != nil {
		return err
	}
	conn.DelTable(&nftables.Table{Family: nftables.TableFamilyINet, Name: forwardTable})
	if err := conn.Flush(); err != nil && !errors.Is(err, unix.ENOENT) {
		return err
	}
	return nil
}

func ifname(name string) []byte {
	padded := make([]byte, unix.IFNAMSIZ)
	copy(padded, name)
	return padded
}

func blockedExitDestinations(tun string) []netip.Prefix {
	seen := make(map[netip.Prefix]bool, len(exitNodeBlockedPrefixes))
	out := make([]netip.Prefix, 0, len(exitNodeBlockedPrefixes)+4)
	add := func(pfx netip.Prefix) {
		pfx = pfx.Masked()
		if !pfx.IsValid() || seen[pfx] {
			return
		}
		seen[pfx] = true
		out = append(out, pfx)
	}
	for _, pfx := range exitNodeBlockedPrefixes {
		add(pfx)
	}
	for _, pfx := range localInterfaceSubnets(tun) {
		add(pfx)
	}
	return out
}

func localInterfaceSubnets(excludeLink string) []netip.Prefix {
	links, err := netlink.LinkList()
	if err != nil {
		return nil
	}
	var out []netip.Prefix
	for _, l := range links {
		attrs := l.Attrs()
		if attrs.Name == excludeLink || attrs.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := netlink.AddrList(l, netlink.FAMILY_ALL)
		if err != nil {
			continue
		}
		for _, a := range addrs {
			if a.IPNet == nil {
				continue
			}
			ip, ok := netip.AddrFromSlice(a.IP)
			if !ok {
				continue
			}
			ip = ip.Unmap()
			ones, bits := a.Mask.Size()
			if ones <= 0 || ones >= bits {
				continue
			}
			out = append(out, netip.PrefixFrom(ip, ones).Masked())
		}
	}
	return out
}

// prefixMatchExprs returns nftables expressions matching the source (isDst=false)
// or destination (isDst=true) IP address against pfx inside an inet table.
func prefixMatchExprs(isDst bool, pfx netip.Prefix) []expr.Any {
	pfx = pfx.Masked()
	addr := pfx.Addr().Unmap()
	var (
		nfProto uint8
		offset  uint32
		addrLen uint32
		fullBit int
		addrRaw []byte
	)
	if addr.Is4() {
		nfProto = unix.NFPROTO_IPV4
		offset = 12
		if isDst {
			offset = 16
		}
		addrLen = 4
		fullBit = 32
		b := addr.As4()
		addrRaw = b[:]
	} else {
		nfProto = unix.NFPROTO_IPV6
		offset = 8
		if isDst {
			offset = 24
		}
		addrLen = 16
		fullBit = 128
		b := addr.As16()
		addrRaw = b[:]
	}

	exprs := []expr.Any{
		&expr.Meta{Key: expr.MetaKeyNFPROTO, Register: 1},
		&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: []byte{nfProto}},
	}
	if pfx.Bits() == 0 {
		return exprs
	}
	exprs = append(exprs, &expr.Payload{
		DestRegister: 1,
		Base:         expr.PayloadBaseNetworkHeader,
		Offset:       offset,
		Len:          addrLen,
	})
	if pfx.Bits() < fullBit {
		mask := net.CIDRMask(pfx.Bits(), fullBit)
		exprs = append(exprs, &expr.Bitwise{
			SourceRegister: 1,
			DestRegister:   1,
			Len:            addrLen,
			Mask:           mask,
			Xor:            make([]byte, addrLen),
		})
	}
	exprs = append(exprs, &expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: addrRaw})
	return exprs
}
