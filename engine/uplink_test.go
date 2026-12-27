package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEthernetPriority(t *testing.T) {
	wired := adapter{ID: "ethernet", Index: 1, Metric: 50, Route: 10, Up: true, DefaultRoute: true}
	wifi := adapter{ID: "wifi", Index: 2, Wireless: true, Up: true, Metric: 30, DefaultRoute: true}
	both := []adapter{wired, wifi}
	plan, _ := metricPlan(both, nil, func(i int) bool { return i == 1 })
	if len(plan) != 1 || plan["wifi"] <= 60 {
		t.Fatal(plan)
	}
	wifi.Metric = plan["wifi"]
	old := map[string]metricLease{"wifi": {Original: 30, Applied: wifi.Metric, Auto: true}}
	plan, _ = metricPlan([]adapter{wifi}, old, func(int) bool { t.Fatal("unexpected probe"); return false })
	if plan == nil || len(plan) != 0 {
		t.Fatal("restore", plan)
	}
	wired.Metric = 5
	plan, _ = metricPlan([]adapter{wired, wifi}, old, func(i int) bool { return i == 2 })
	if plan["ethernet"]+wired.Route <= 30 || len(plan) != 1 {
		t.Fatal("fallback", plan)
	}
	plan, _ = metricPlan(both, nil, func(int) bool { return false })
	if plan != nil {
		t.Fatal("no verified winner", plan)
	}
}
func TestNoLinkNoChange(t *testing.T) {
	plan, _ := metricPlan([]adapter{{Index: 1, DefaultRoute: true, Metric: 5}}, nil, func(int) bool { t.Fatal("disconnected"); return false })
	if len(plan) != 0 {
		t.Fatal(plan)
	}
	c := defaults()
	if !c.Heal.Radio || !c.Heal.Wired {
		t.Fatal("defaults")
	}
	c.Heal.Wired = false
	c.Heal.Radio = false
	t.Chdir(t.TempDir())
	if err := os.Mkdir("data", 0700); err != nil {
		t.Fatal(err)
	}
	if c.save() != nil || load() != nil || cfg.Heal.Wired || cfg.Heal.Radio {
		t.Fatal("disabled settings lost")
	}
}
func TestNodeWithoutTunnels(t *testing.T) {
	old := binaryPath
	t.Cleanup(func() { binaryPath = old })
	binaryPath, _ = filepath.Abs("../dist/frpc.exe")
	t.Chdir(t.TempDir())
	os.Mkdir("data", 0700)
	c := defaults()
	n := Node{Name: "example", IP: "192.0.2.10", Port: 7000, Token: "example", Rules: []Rule{}}
	c.Nodes = []Node{n}
	if err := c.validate(); err != nil {
		t.Fatal(err)
	}
	if err := verify(n); err != nil {
		t.Fatal(err)
	}
	if c.save() != nil || load() != nil || len(cfg.Nodes[0].Rules) != 0 {
		t.Fatal("empty tunnel list")
	}
}
