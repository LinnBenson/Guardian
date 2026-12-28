package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"golang.org/x/sys/windows"
	"net"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unsafe"
)

type Rule struct {
	Name   string `json:"name"`
	Local  int    `json:"local"`
	Remote int    `json:"remote"`
	Host   string `json:"host"`
}
type Node struct {
	Name   string `json:"name"`
	IP     string `json:"ip"`
	Port   int    `json:"port"`
	Token  string `json:"token,omitempty"`
	Paused bool   `json:"paused"`
	Rules  []Rule `json:"rules"`
}
type Forward struct {
	Name string `json:"name"`
	Bind string `json:"bind"`
	Port int    `json:"port"`
	Dest string `json:"dest"`
	To   int    `json:"to"`
	On   bool   `json:"on"`
}
type Healing struct {
	Wired     bool   `json:"wired"`
	Radio     bool   `json:"radio"`
	Windows   bool   `json:"windows"`
	WSL       bool   `json:"wsl"`
	Wifi      bool   `json:"wifi"`
	Forward   bool   `json:"forward"`
	Watch     bool   `json:"watch"`
	Rdp       bool   `json:"rdp"`
	Threshold string `json:"threshold"`
	Cool      string `json:"cool"`
	Protect   bool   `json:"protect"`
}
type Config struct {
	Notice   Notice           `json:"notice"`
	WiFi     []string         `json:"wifi"`
	Nodes    []Node           `json:"nodes"`
	Forwards []Forward        `json:"forwards"`
	Opts     []any            `json:"opts"`
	Heal     Healing          `json:"heal"`
	Bot      string           `json:"bot,omitempty"`
	Chat     string           `json:"chat,omitempty"`
	Pulse    string           `json:"pulse,omitempty"`
	Stopped  bool             `json:"stopped"`
	Lease    MaintenanceLease `json:"lease,omitempty"`
	Until    int64            `json:"until"`
	Rev      int64            `json:"rev"`
}

func defaults() Config {
	return Config{Nodes: []Node{}, Forwards: []Forward{}, Opts: []any{true, true, false, true, true, "7 天", true, true, true, "30 秒", "关闭", "关闭", false, true, true, true}, Heal: Healing{Wired: true, Radio: true, Wifi: true, Forward: true, Watch: true, Rdp: true, Threshold: "连续 3 次", Cool: "5 分钟", Protect: true}, Rev: 1}
}

var cfg Config

func (r Rule) target() string {
	if r.Host == "" {
		return "127.0.0.1"
	}
	return r.Host
}

var dnsLabel = regexp.MustCompile("^[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$")

func hostValid(s string) bool {
	if len(s) == 0 || len(s) > 253 {
		return false
	}
	if ip := net.ParseIP(s); ip != nil {
		return ip.IsLoopback() || ip.IsGlobalUnicast() && !ip.IsLinkLocalUnicast()
	}
	if strings.Trim(s, "0123456789.") == "" {
		return false
	}
	for _, label := range strings.Split(s, ".") {
		if !dnsLabel.MatchString(label) {
			return false
		}
	}
	return true
}
func port(p int) bool { return p > 0 && p <= 65535 }
func ipv4(s string) bool {
	p := net.ParseIP(s)
	return p != nil && p.To4() != nil && p.String() == s && !p.IsUnspecified() && !p.IsMulticast() && s != "255.255.255.255"
}

var validName = regexp.MustCompile(`^[\p{L}\p{N}_ .-]{1,48}$`)

func valid(s string) bool            { return validName.MatchString(s) && strings.TrimSpace(s) != "" }
func addr(host string, p int) string { return net.JoinHostPort(host, strconv.Itoa(p)) }
func (c Config) validate() error {
	if e := wifiValid(c.WiFi); e != nil {
		return e
	}
	bad := errors.New("配置无效，请检查名称、地址、令牌和端口范围")
	if len(c.Nodes) > 32 || len(c.Forwards) > 128 || len(c.Opts) != 16 || c.Nodes == nil || c.Forwards == nil {
		return bad
	}
	for i, o := range c.Opts {
		switch i {
		case 5, 9, 10, 11:
			choices := "|关闭|1 小时|2 小时|6 小时|24 小时|"
			if i == 5 {
				choices = "|3 天|7 天|30 天|"
			}
			if i == 9 {
				choices = "|15 秒|30 秒|60 秒|"
			}
			v, ok := o.(string)
			if !ok || strings.Contains(v, "|") || !strings.Contains(choices, "|"+v+"|") {
				return bad
			}
		default:
			if _, ok := o.(bool); !ok {
				return bad
			}
		}
	}
	if c.Heal.Threshold != "连续 2 次" && c.Heal.Threshold != "连续 3 次" && c.Heal.Threshold != "连续 5 次" {
		return bad
	}
	if c.Heal.Cool != "1 分钟" && c.Heal.Cool != "5 分钟" && c.Heal.Cool != "10 分钟" {
		return bad
	}
	if c.Pulse != "" {
		u, e := url.Parse(c.Pulse)
		if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || len(c.Pulse) > 2048 {
			return errors.New("心跳地址必须是 HTTPS")
		}
	}
	if c.Opts[12] == true && (!regexp.MustCompile(`^\d+:[\w-]+$`).MatchString(c.Bot) || !validChats(c.Chat)) {
		return errors.New("请设置有效的 Telegram 令牌和会话 ID")
	}
	if err := c.Notice.validate(); err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, n := range c.Nodes {
		if !valid(n.Name) || !ipv4(n.IP) || !port(n.Port) || len(n.Token) > 1024 || len(n.Rules) > 128 || n.Rules == nil {
			return bad
		}
		key := addr(n.IP, n.Port)
		if seen[n.Name] || seen[key] {
			return errors.New("节点重复")
		}
		seen[key] = true
		seen[n.Name] = true
		names := map[string]bool{}
		ports := map[int]bool{n.Port: true}
		for _, r := range n.Rules {
			if !valid(r.Name) || !hostValid(r.target()) || !port(r.Local) || !port(r.Remote) || names[r.Name] || ports[r.Remote] {
				return bad
			}
			names[r.Name] = true
			ports[r.Remote] = true
		}
	}
	fs := map[int]Forward{}
	for _, f := range c.Forwards {
		if !valid(f.Name) || !port(f.Port) || !port(f.To) || (f.Bind != "127.0.0.1" && f.Bind != "0.0.0.0") || !ipv4(f.Dest) || fs[f.Port].Port != 0 {
			return bad
		}
		fs[f.Port] = f
	}
	for _, f := range fs {
		v := map[int]bool{}
		for f.Port != 0 && strings.HasPrefix(f.Dest, "127.") {
			if v[f.Port] {
				return errors.New("本机转发循环")
			}
			v[f.Port] = true
			f = fs[f.To]
		}
	}
	return nil
}
func crypt(b []byte, encrypt bool) ([]byte, error) {
	if len(b) == 0 {
		return nil, errors.New("空配置")
	}
	in := windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
	var out windows.DataBlob
	var err error
	if encrypt {
		err = windows.CryptProtectData(&in, nil, nil, 0, nil, 5, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, nil, 0, nil, 1, &out)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte{}, unsafe.Slice(out.Data, int(out.Size))...), nil
}
func atomic(path string, b []byte) error {
	f, e := os.CreateTemp("data", "writing-")
	if e != nil {
		return e
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	_, e = f.Write(b)
	if e == nil {
		e = f.Sync()
	}
	f.Close()
	if e != nil {
		return e
	}
	return os.Rename(tmp, path)
}
func (c Config) save() error {
	if e := c.validate(); e != nil {
		return e
	}
	b, e := json.Marshal(c)
	if e != nil {
		return e
	}
	b, e = crypt(b, true)
	if e != nil {
		return e
	}
	if _, e = decodeSettings(b); e != nil {
		return e
	}
	if e = atomic(savingFile, []byte("pending")); e != nil {
		return e
	}
	if e = atomic(primarySettings, b); e != nil {
		os.Remove(savingFile)
		return e
	}
	if archive(c, b) != nil {
		record("配置", "应急副本更新失败，请检查磁盘空间", true)
		emit("config", "应急副本更新失败")
	}
	mirrorOK = atomic(goodSettings, b) == nil
	if !mirrorOK {
		record("配置", "已保存设置，但无法更新加密恢复副本", true)
	}
	return nil
}

const primarySettings = "data/settings.bin"
const goodSettings = "data/settings.good"

var mirrorOK, usedMirror bool

func decodeSettings(b []byte) (Config, error) {
	var c Config
	plain, e := crypt(b, false)
	if e != nil {
		return c, e
	}
	c.Heal.Wired = true
	c.Heal.Radio = true
	c.Heal.Windows = true
	c.Heal.WSL = true
	if e = json.Unmarshal(plain, &c); e != nil {
		return c, e
	}
	for i, n := range c.Nodes {
		for j, r := range n.Rules {
			c.Nodes[i].Rules[j].Host = r.target()
		}
	}
	return c, c.validate()
}
func load() error { return loadSettings(false) }
func loadSettings(repair bool) error {
	b, e := os.ReadFile(primarySettings)
	var c Config
	if e == nil {
		c, e = decodeSettings(b)
	}
	usedMirror = false
	if e != nil {

		backup, err := os.ReadFile(goodSettings)
		if err != nil {
			return e
		}
		c, err = decodeSettings(backup)
		if err != nil {
			return e
		}
		usedMirror = true
		if repair {
			mirrorOK = preserveBroken(primarySettings) == nil && atomic(primarySettings, backup) == nil
			if mirrorOK {
				if archive(c, backup) != nil {
					record("配置", "应急副本更新失败", true)
				}
			}
		}
	} else if repair {
		mirrorOK = atomic(goodSettings, b) == nil
	}
	cfg = c
	return nil
}
func (n Node) config() []byte {
	proxies := []any{}
	for _, r := range n.Rules {
		proxies = append(proxies, map[string]any{"name": r.Name, "type": "tcp", "localIP": r.target(), "localPort": r.Local, "remotePort": r.Remote})
	}
	b, _ := json.Marshal(map[string]any{"serverAddr": n.IP, "serverPort": n.Port, "loginFailExit": false, "auth": map[string]string{"method": "token", "token": n.Token}, "log": map[string]any{"to": "console", "disablePrintColor": true}, "transport": map[string]any{"heartbeatInterval": 15, "heartbeatTimeout": 60, "tcpMux": true}, "proxies": proxies})
	return b
}
func importConfig() error {
	c := defaults()
	if e := json.NewDecoder(os.Stdin).Decode(&c); e != nil {
		return errors.New("无法解析迁移配置")
	}
	if e := c.validate(); e != nil {
		return e
	}
	for _, n := range c.Nodes {
		if e := verify(n); e != nil {
			return e
		}
	}
	c.Rev = time.Now().Unix()
	fmt.Printf("配置验证通过，共 %d 个节点\n", len(c.Nodes))
	return c.save()
}
