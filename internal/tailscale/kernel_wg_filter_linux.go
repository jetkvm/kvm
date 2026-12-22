//go:build linux

package tailscale

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"

	"github.com/google/nftables"
	"github.com/google/nftables/binaryutil"
	"github.com/google/nftables/expr"
	"github.com/mdlayher/netlink"
	"golang.org/x/sys/unix"
	"tailscale.com/tailcfg"
	"tailscale.com/types/ipproto"
	"tailscale.com/wgengine/filter"
)

const tsFilterTable = "jetkvm-ts-filter"

type tsFilterRuleKey struct {
	src       netip.Prefix
	dst       netip.Prefix
	proto     ipproto.Proto
	anyProto  bool
	portFirst uint16
	portLast  uint16
}

// installTSFilterRules installs an nftables table enforcing Tailscale's
// control-plane packet filter on inbound traffic arriving on tun (both local
// input and forwarded exit-node flows). Traffic arriving on all other
// interfaces is accepted untouched; unmatched traffic on tun is dropped.
func installTSFilterRules(tun string, shieldsUp bool, matches []filter.Match, selfAddrs []netip.Prefix, peers []tailcfg.NodeView) error {
	var inputGroups, forwardGroups []tsFilterGroup
	if !shieldsUp {
		rules := compileTSFilterRules(matches, peers)
		inputGroups = groupTSFilterRules(inputTSFilterRules(rules, selfAddrs))
		forwardGroups = groupTSFilterRules(rules)
	}
	size := tsFilterBatchBase
	for _, g := range slices.Concat(inputGroups, forwardGroups) {
		size += tsFilterRuleBytes + len(g.hosts)*tsFilterElementBytes
	}

	conn, err := nftables.New(nftables.WithSockOptions(sendBuffer(size)))
	if err != nil {
		return err
	}

	table := &nftables.Table{Family: nftables.TableFamilyINet, Name: tsFilterTable}
	conn.AddTable(table)
	conn.DelTable(table)
	conn.AddTable(table)

	accept := nftables.ChainPolicyAccept
	input := conn.AddChain(&nftables.Chain{
		Name:     "input",
		Table:    table,
		Type:     nftables.ChainTypeFilter,
		Hooknum:  nftables.ChainHookInput,
		Priority: nftables.ChainPriorityFilter,
		Policy:   &accept,
	})
	forward := conn.AddChain(&nftables.Chain{
		Name:     "forward",
		Table:    table,
		Type:     nftables.ChainTypeFilter,
		Hooknum:  nftables.ChainHookForward,
		Priority: nftables.ChainPriorityFilter,
		Policy:   &accept,
	})

	chains := []*nftables.Chain{input, forward}
	for _, ch := range chains {
		// Leave traffic from non-Tailscale interfaces untouched.
		conn.AddRule(&nftables.Rule{
			Table: table,
			Chain: ch,
			Exprs: []expr.Any{
				&expr.Meta{Key: expr.MetaKeyIIFNAME, Register: 1},
				&expr.Cmp{Op: expr.CmpOpNeq, Register: 1, Data: ifname(tun)},
				&expr.Verdict{Kind: expr.VerdictAccept},
			},
		})
		// Allow return packets for outbound connections and related ICMP errors.
		conn.AddRule(&nftables.Rule{
			Table: table,
			Chain: ch,
			Exprs: []expr.Any{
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
	}

	// TSMP (Tailscale Message Protocol, IP proto 99) is always allowed inbound.
	conn.AddRule(&nftables.Rule{
		Table: table,
		Chain: input,
		Exprs: []expr.Any{
			&expr.Meta{Key: expr.MetaKeyL4PROTO, Register: 1},
			&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: []byte{uint8(ipproto.TSMP)}},
			&expr.Verdict{Kind: expr.VerdictAccept},
		},
	})

	sets := tsFilterSets{conn: conn, table: table, byHosts: make(map[string]*nftables.Set)}
	for chain, groups := range map[*nftables.Chain][]tsFilterGroup{input: inputGroups, forward: forwardGroups} {
		for _, g := range groups {
			src := prefixMatchExprs(false, g.rule.src)
			if len(g.hosts) > 0 {
				set, err := sets.get(g.hosts)
				if err != nil {
					return err
				}
				src = setMatchExprs(set, g.hosts[0].Is4())
			}
			conn.AddRule(&nftables.Rule{
				Table: table,
				Chain: chain,
				Exprs: buildTSFilterRuleExprs(src, g.rule),
			})
		}
	}

	// Fail closed for any unmatched packet arriving on tun.
	for _, ch := range chains {
		conn.AddRule(&nftables.Rule{
			Table: table,
			Chain: ch,
			Exprs: []expr.Any{
				&expr.Verdict{Kind: expr.VerdictDrop},
			},
		})
	}

	return conn.Flush()
}

func removeTSFilterRules() error {
	conn, err := nftables.New()
	if err != nil {
		return err
	}
	conn.DelTable(&nftables.Table{Family: nftables.TableFamilyINet, Name: tsFilterTable})
	if err := conn.Flush(); err != nil && !errors.Is(err, unix.ENOENT) {
		return err
	}
	return nil
}

func compileTSFilterRules(matches []filter.Match, peers []tailcfg.NodeView) []tsFilterRuleKey {
	capSrcs := make(map[tailcfg.NodeCapability][]netip.Prefix)
	for _, p := range peers {
		if !p.Valid() {
			continue
		}
		caps := p.CapMap()
		if caps.Len() == 0 {
			continue
		}
		addrs := p.Addresses()
		if addrs.Len() == 0 {
			continue
		}
		for capName := range caps.All() {
			for i := range addrs.Len() {
				capSrcs[capName] = append(capSrcs[capName], addrs.At(i).Masked())
			}
		}
	}

	seen := make(map[tsFilterRuleKey]bool)
	var out []tsFilterRuleKey
	add := func(k tsFilterRuleKey) {
		if !k.src.IsValid() || !k.dst.IsValid() {
			return
		}
		if seen[k] {
			return
		}
		seen[k] = true
		out = append(out, k)
	}

	for _, m := range matches {
		if m.IPProto.Len() == 0 || len(m.Dsts) == 0 {
			continue
		}
		srcs := make([]netip.Prefix, 0, len(m.Srcs))
		for _, s := range m.Srcs {
			srcs = append(srcs, s.Masked())
		}
		for _, c := range m.SrcCaps {
			srcs = append(srcs, capSrcs[c]...)
		}

		for _, src := range srcs {
			src4 := src.Addr().Unmap().Is4()
			for _, dst := range m.Dsts {
				dstPfx := dst.Net.Masked()
				if !dstPfx.IsValid() || dstPfx.Addr().Unmap().Is4() != src4 {
					continue
				}

				// Tailscale allows ICMP to any destination with at least one open rule.
				icmpProto := ipproto.ICMPv6
				if src4 {
					icmpProto = ipproto.ICMPv4
				}
				add(tsFilterRuleKey{
					src:       src,
					dst:       dstPfx,
					proto:     icmpProto,
					portFirst: 0,
					portLast:  65535,
				})

				allPorts := dst.Ports.First == 0 && dst.Ports.Last == 65535
				for i := range m.IPProto.Len() {
					proto := m.IPProto.At(i)
					if proto == ipproto.Unknown {
						if allPorts {
							add(tsFilterRuleKey{
								src:       src,
								dst:       dstPfx,
								anyProto:  true,
								portFirst: 0,
								portLast:  65535,
							})
						} else {
							for _, p := range []ipproto.Proto{ipproto.TCP, ipproto.UDP, ipproto.SCTP} {
								add(tsFilterRuleKey{
									src:       src,
									dst:       dstPfx,
									proto:     p,
									portFirst: dst.Ports.First,
									portLast:  dst.Ports.Last,
								})
							}
						}
						continue
					}
					pf, pl := uint16(0), uint16(65535)
					if protoHasPorts(proto) {
						pf, pl = dst.Ports.First, dst.Ports.Last
					} else if !allPorts {
						continue
					}
					add(tsFilterRuleKey{
						src:       src,
						dst:       dstPfx,
						proto:     proto,
						portFirst: pf,
						portLast:  pl,
					})
				}
			}
		}
	}
	return out
}

func protoHasPorts(p ipproto.Proto) bool {
	return p == ipproto.TCP || p == ipproto.UDP || p == ipproto.SCTP
}

func inputTSFilterRules(rules []tsFilterRuleKey, selfAddrs []netip.Prefix) []tsFilterRuleKey {
	seen := make(map[tsFilterRuleKey]bool)
	var out []tsFilterRuleKey
	for _, r := range rules {
		for _, self := range selfAddrs {
			addr := self.Addr().Unmap()
			if !addr.IsValid() || !r.dst.Contains(addr) {
				continue
			}
			local := r
			local.dst = netip.PrefixFrom(addr, addr.BitLen())
			if seen[local] {
				continue
			}
			seen[local] = true
			out = append(out, local)
		}
	}
	return out
}

const (
	tsFilterBatchBase    = 64 << 10
	tsFilterRuleBytes    = 512
	tsFilterElementBytes = 64
	tsFilterSetChunk     = 500
)

type tsFilterGroup struct {
	rule  tsFilterRuleKey
	hosts []netip.Addr
}

func groupTSFilterRules(rules []tsFilterRuleKey) []tsFilterGroup {
	index := make(map[tsFilterRuleKey]int)
	var out []tsFilterGroup
	for _, r := range rules {
		if !r.src.IsSingleIP() {
			out = append(out, tsFilterGroup{rule: r})
			continue
		}
		host := r.src.Addr().Unmap()
		key := r
		key.src = netip.PrefixFrom(netip.AddrFrom16([16]byte{}), host.BitLen())
		i, ok := index[key]
		if !ok {
			i = len(out)
			index[key] = i
			out = append(out, tsFilterGroup{rule: r})
		}
		out[i].hosts = append(out[i].hosts, host)
	}
	return out
}

type tsFilterSets struct {
	conn    *nftables.Conn
	table   *nftables.Table
	byHosts map[string]*nftables.Set
}

func (s *tsFilterSets) get(hosts []netip.Addr) (*nftables.Set, error) {
	sorted := slices.SortedFunc(slices.Values(hosts), netip.Addr.Compare)
	sorted = slices.Compact(sorted)
	key := make([]byte, 1, 1+len(sorted)*sorted[0].BitLen()/8)
	key[0] = byte(sorted[0].BitLen())
	for _, h := range sorted {
		key = append(key, h.AsSlice()...)
	}
	if set, ok := s.byHosts[string(key)]; ok {
		return set, nil
	}

	set := &nftables.Set{
		Table:   s.table,
		Name:    fmt.Sprintf("sources%d", len(s.byHosts)),
		KeyType: nftables.TypeIPAddr,
	}
	if sorted[0].Is6() {
		set.KeyType = nftables.TypeIP6Addr
	}
	if err := s.conn.AddSet(set, nil); err != nil {
		return nil, err
	}
	for chunk := range slices.Chunk(sorted, tsFilterSetChunk) {
		elements := make([]nftables.SetElement, len(chunk))
		for i, h := range chunk {
			elements[i] = nftables.SetElement{Key: h.AsSlice()}
		}
		if err := s.conn.SetAddElements(set, elements); err != nil {
			return nil, err
		}
	}
	s.byHosts[string(key)] = set
	return set, nil
}

func setMatchExprs(set *nftables.Set, ipv4 bool) []expr.Any {
	nfProto, offset, length := uint8(unix.NFPROTO_IPV6), uint32(8), uint32(16)
	if ipv4 {
		nfProto, offset, length = unix.NFPROTO_IPV4, 12, 4
	}
	return []expr.Any{
		&expr.Meta{Key: expr.MetaKeyNFPROTO, Register: 1},
		&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: []byte{nfProto}},
		&expr.Payload{DestRegister: 1, Base: expr.PayloadBaseNetworkHeader, Offset: offset, Len: length},
		&expr.Lookup{SourceRegister: 1, SetName: set.Name, SetID: set.ID},
	}
}

func sendBuffer(bytes int) nftables.SockOption {
	return func(conn *netlink.Conn) (err error) {
		defer func() {
			if err != nil {
				_ = conn.Close()
			}
		}()
		raw, err := conn.SyscallConn()
		if err != nil {
			return err
		}
		var sockErr error
		if err := raw.Control(func(fd uintptr) {
			sockErr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_SNDBUFFORCE, bytes)
		}); err != nil {
			return err
		}
		return sockErr
	}
}

func buildTSFilterRuleExprs(src []expr.Any, r tsFilterRuleKey) []expr.Any {
	exprs := slices.Clone(src)
	// dst has the same address family as src; skip the duplicate nfproto check.
	dstExprs := prefixMatchExprs(true, r.dst)
	if len(dstExprs) > 2 {
		exprs = append(exprs, dstExprs[2:]...)
	}

	if !r.anyProto {
		exprs = append(exprs,
			&expr.Meta{Key: expr.MetaKeyL4PROTO, Register: 1},
			&expr.Cmp{Op: expr.CmpOpEq, Register: 1, Data: []byte{uint8(r.proto)}},
		)
		if protoHasPorts(r.proto) && (r.portFirst > 0 || r.portLast < 65535) {
			exprs = append(exprs, &expr.Payload{
				DestRegister: 1,
				Base:         expr.PayloadBaseTransportHeader,
				Offset:       2,
				Len:          2,
			})
			if r.portFirst == r.portLast {
				exprs = append(exprs, &expr.Cmp{
					Op:       expr.CmpOpEq,
					Register: 1,
					Data:     binaryutil.BigEndian.PutUint16(r.portFirst),
				})
			} else {
				if r.portFirst > 0 {
					exprs = append(exprs, &expr.Cmp{
						Op:       expr.CmpOpGte,
						Register: 1,
						Data:     binaryutil.BigEndian.PutUint16(r.portFirst),
					})
				}
				if r.portLast < 65535 {
					exprs = append(exprs, &expr.Cmp{
						Op:       expr.CmpOpLte,
						Register: 1,
						Data:     binaryutil.BigEndian.PutUint16(r.portLast),
					})
				}
			}
		}
	}

	exprs = append(exprs, &expr.Verdict{Kind: expr.VerdictAccept})
	return exprs
}
