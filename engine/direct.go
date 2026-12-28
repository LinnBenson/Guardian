package main

import (
	"context"
	"crypto/tls"
	"math/bits"
	"net"
	atom "sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

type physicalLink struct {
	index int
	name  string
}

// IF_ROW2 的 HardwareInterface 位排除 TUN、虚拟交换机等软件网卡。
// 不按名称判断，以支持改名、本地化和多张同类型网卡。
func isPhysical(row windows.MibIfRow2) bool {
	return row.InterfaceIndex > 0 && row.InterfaceAndOperStatusFlags&1 != 0 && (row.Type == windows.IF_TYPE_ETHERNET_CSMACD || row.Type == windows.IF_TYPE_IEEE80211)
}
func physicalRow(index int) (windows.MibIfRow2, bool) {
	row := windows.MibIfRow2{InterfaceIndex: uint32(index)}
	err := windows.GetIfEntry2Ex(windows.MibIfEntryNormal, &row)
	return row, err == nil && isPhysical(row)
}
func physicalLinks() ([]physicalLink, bool) {
	cards, err := net.Interfaces()
	if err != nil {
		return nil, false
	}
	var links []physicalLink
	known := false
	for _, card := range cards {
		row, ok := physicalRow(card.Index)
		if !ok {
			continue
		}
		known = true
		if row.OperStatus == windows.IfOperStatusUp {
			links = append(links, physicalLink{card.Index, card.Name})
		}
	}
	return links, known
}

// IP_UNICAST_IF 接受网络字节序的 IPv4 接口索引。绑定失败不得回落到系统默认出口。
func linkDialer(index int) *net.Dialer {
	dial := &net.Dialer{}
	if index > 0 {
		dial.Control = func(_, _ string, c syscall.RawConn) error {
			var sockErr error
			err := c.Control(func(h uintptr) {
				sockErr = windows.SetsockoptInt(windows.Handle(h), windows.IPPROTO_IP, 31, int(bits.ReverseBytes32(uint32(index))))
			})
			if err != nil {
				return err
			}
			return sockErr
		}
	}
	return dial
}

type tlsTarget struct{ address, serverName string }

// 拨号只用固定 IPv4，域名只校验证书和发送 SNI，不通过本机 DNS 解析。
var mainlandTargets = []tlsTarget{
	{"223.5.5.5:443", "dns.alidns.com"},
	{"1.12.12.12:443", "doh.pub"},
	{"223.6.6.6:443", "dns.alidns.com"},
	{"120.53.53.53:443", "doh.pub"},
}

func tlsProbe(ctx context.Context, target tlsTarget, index int) bool {
	return probeTLS(ctx, target, index, nil)
}
func probeTLS(ctx context.Context, target tlsTarget, index int, bad *atom.Bool) bool {
	dial := tls.Dialer{NetDialer: linkDialer(index), Config: &tls.Config{MinVersion: tls.VersionTLS12, ServerName: target.serverName}}
	c, err := dial.DialContext(ctx, "tcp4", target.address)
	if err != nil {
		if bad != nil && dateError(err) {
			bad.Store(true)
		}
		return false
	}
	c.Close()
	return true
}
func internetVia(links []physicalLink) string { return probeLinks(links, nil) }
func probeLinks(links []physicalLink, bad *atom.Bool) string {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	result := make(chan string, len(links)*len(mainlandTargets))
	count := 0
	for _, link := range links {
		if link.index <= 0 {
			continue
		}
		for i, target := range mainlandTargets {
			count++
			go func() {
				if i > 0 {
					select {
					case <-ctx.Done():
						return
					case <-time.After(time.Duration(i) * 350 * time.Millisecond):
					}
				}
				if probeTLS(ctx, target, link.index, bad) {
					result <- link.name
				} else {
					result <- ""
				}
			}()
		}
	}
	for range count {
		select {
		case name := <-result:
			if name != "" {
				return name
			}
		case <-ctx.Done():
			return ""
		}
	}
	return ""
}
func internetOn(index int) bool {
	if index <= 0 {
		return false
	}
	row, ok := physicalRow(index)
	return ok && row.OperStatus == windows.IfOperStatusUp && internetVia([]physicalLink{{index, windows.UTF16ToString(row.Alias[:])}}) != ""
}
func internetOK() bool {
	links, _ := physicalLinks()
	return internetVia(links) != ""
}

// 远端 FRP 及 RDP 回测只使用物理出口。回环、WSL 和本地转发仍由本机路由处理。
func remoteProbe(links []physicalLink, host string, port int, rdp bool) (bool, int) {
	if net.ParseIP(host).IsLoopback() {
		return probe(host, port, rdp)
	}
	if len(links) == 1 && links[0].index > 0 {
		return probeOn(host, port, rdp, links[0].index)
	}
	results := make(chan int, len(links))
	for _, link := range links {
		go func() {
			if link.index > 0 {
				if ok, ms := probeOn(host, port, rdp, link.index); ok {
					results <- ms
					return
				}
			}
			results <- 0
		}()
	}
	for range links {
		if ms := <-results; ms > 0 {
			return true, ms
		}
	}
	return false, 0
}
