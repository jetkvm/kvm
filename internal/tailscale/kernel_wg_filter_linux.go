//go:build linux

package tailscale

import (
	"errors"
	"net/netip"

	"github.com/google/nftables"
	"github.com/google/nftables/binaryutil"
	"github.com/google/nftables/expr"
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
//
// Default-route (/0) exit-node rules are installed only on the forward chain so
// exit-node permission never opens local services on the input chain.
func installTSFilterRules(tun string, shieldsUp bool, matches []filter.Match, selfAddrs []netip.Prefix, peers []tailcfg.NodeView) error {
	conn, err := nftables.New()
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

	if !shieldsUp {
		rules := compileTSFilterRules(matches, peers)
		for _, r := range rules {
			exprs := buildTSFilterRuleExprs(r)
			// Only install non-default rules that overlap a local address on input;
			// exit-node default routes (0.0.0.0/0, ::/0) apply to forward only.
			if ruleAppliesToInput(r.dst, selfAddrs) {
				conn.AddRule(&nftables.Rule{
					Table: table,
					Chain: input,
					Exprs: exprs,
				})
			}
			conn.AddRule(&nftables.Rule{
				Table: table,
				Chain: forward,
				Exprs: exprs,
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

// ruleAppliesToInput reports whether a filter rule targeting dst should be
// installed on the host's input chain. Default routes (0.0.0.0/0, ::/0) are
// exit-node forwarding rules and must never open local input ports. When
// selfAddrs is provided, dst must also overlap at least one local address.
func ruleAppliesToInput(dst netip.Prefix, selfAddrs []netip.Prefix) bool {
	if !dst.IsValid() || dst.Bits() == 0 {
		return false
	}
	if len(selfAddrs) == 0 {
		return true
	}
	for _, self := range selfAddrs {
		if self.IsValid() && dst.Overlaps(self) {
			return true
		}
	}
	return false
}

func buildTSFilterRuleExprs(r tsFilterRuleKey) []expr.Any {
	exprs := prefixMatchExprs(false, r.src)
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
