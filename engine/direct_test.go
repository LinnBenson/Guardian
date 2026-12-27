package main

import (
	"golang.org/x/sys/windows"
	"testing"
)

func TestPhysicalKinds(t *testing.T) {
	for _, c := range []struct {
		kind  uint32
		flags uint8
		want  bool
	}{
		{6, 21, true}, {71, 5, true}, {53, 0, false}, {6, 0, false}, {71, 16, false}, {24, 1, false}, {131, 1, false},
	} {
		row := windows.MibIfRow2{InterfaceIndex: 17, Type: c.kind, InterfaceAndOperStatusFlags: c.flags}
		if isPhysical(row) != c.want {
			t.Fatal(c)
		}
		row.InterfaceIndex = 0
		if isPhysical(row) {
			t.Fatal("不能使用默认出口")
		}
	}
}
func TestNoDefaultRouteFallback(t *testing.T) {
	if internetVia(nil) != "" || internetOn(0) || internetVia([]physicalLink{{0, "virtual"}}) != "" {
		t.Fatal("无物理网卡时不得使用默认出口")
	}
	if ok, _ := remoteProbe(nil, "192.0.2.1", 443, false); ok {
		t.Fatal("无物理出口时不应探测远端")
	}
}
func TestMainlandProbes(t *testing.T) {
	want := map[string]string{"223.5.5.5:443": "dns.alidns.com", "223.6.6.6:443": "dns.alidns.com", "1.12.12.12:443": "doh.pub", "120.53.53.53:443": "doh.pub"}
	for _, ep := range mainlandTargets {
		if ep.serverName == "" || want[ep.address] != ep.serverName {
			t.Fatal(ep)
		}
		delete(want, ep.address)
	}
	if len(want) != 0 {
		t.Fatal(want)
	}
}
