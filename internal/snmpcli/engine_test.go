package snmpcli

import (
	"net"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/gosnmp/gosnmp"

	"snmptool/internal/mib"
)

// fakeAgent is a minimal v2c responder used to exercise the client paths
// (GET / GETNEXT / GETBULK / WALK) without a real device.
type fakeAgent struct {
	conn *net.UDPConn
	oids []gosnmp.SnmpPDU
	done chan struct{}
}

func newFakeAgent(t *testing.T, oids []gosnmp.SnmpPDU) *fakeAgent {
	t.Helper()
	conn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	a := &fakeAgent{conn: conn, oids: oids, done: make(chan struct{})}
	sort.Slice(a.oids, func(i, j int) bool { return a.oids[i].Name < a.oids[j].Name })
	go a.serve()
	t.Cleanup(func() {
		close(a.done)
		conn.Close()
	})
	return a
}

func (a *fakeAgent) port() int { return a.conn.LocalAddr().(*net.UDPAddr).Port }

func (a *fakeAgent) serve() {
	decoder := &gosnmp.GoSNMP{Version: gosnmp.Version2c, Community: "public", Logger: newDiscardLogger()}
	buf := make([]byte, 65535)
	for {
		select {
		case <-a.done:
			return
		default:
		}
		n, remote, err := a.conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		req, err := decoder.SnmpDecodePacket(buf[:n])
		if err != nil {
			continue
		}
		resp := &gosnmp.SnmpPacket{
			Version:   gosnmp.Version2c,
			Community: req.Community,
			PDUType:   gosnmp.GetResponse,
			RequestID: req.RequestID,
		}
		switch req.PDUType {
		case gosnmp.GetRequest:
			for _, v := range req.Variables {
				resp.Variables = append(resp.Variables, a.lookup(v.Name))
			}
		case gosnmp.GetNextRequest:
			for _, v := range req.Variables {
				resp.Variables = append(resp.Variables, a.next(v.Name))
			}
		case gosnmp.SetRequest:
			// Apply the write and echo the stored values back.
			for _, v := range req.Variables {
				a.write(v)
				resp.Variables = append(resp.Variables, a.lookup(v.Name))
			}
		case gosnmp.GetBulkRequest:
			for _, v := range req.Variables {
				cur := a.next(v.Name)
				for i := 0; i < int(req.MaxRepetitions) && cur.Type != gosnmp.NoSuchObject; i++ {
					resp.Variables = append(resp.Variables, cur)
					cur = a.next(cur.Name)
				}
			}
		}
		out, err := resp.MarshalMsg()
		if err != nil {
			continue
		}
		_, _ = a.conn.WriteToUDP(out, remote)
	}
}

// norm drops the leading dot gosnmp may keep on decoded OIDs.
func norm(oid string) string { return strings.TrimPrefix(oid, ".") }

func (a *fakeAgent) write(in gosnmp.SnmpPDU) {
	for i := range a.oids {
		if norm(a.oids[i].Name) == norm(in.Name) {
			a.oids[i].Value = in.Value
			a.oids[i].Type = in.Type
		}
	}
}

func (a *fakeAgent) lookup(oid string) gosnmp.SnmpPDU {
	for _, v := range a.oids {
		if norm(v.Name) == norm(oid) {
			return v
		}
	}
	return gosnmp.SnmpPDU{Name: oid, Type: gosnmp.NoSuchObject}
}

func (a *fakeAgent) next(oid string) gosnmp.SnmpPDU {
	for _, v := range a.oids {
		if norm(v.Name) > norm(oid) {
			return v
		}
	}
	return gosnmp.SnmpPDU{Name: oid, Type: gosnmp.NoSuchObject}
}

func agentConfig(port int) Config {
	return Config{
		Host: "127.0.0.1", Port: port, Version: "v2c", Community: "public",
		TimeoutMs: 1500, Retries: 0, MaxRepetitions: 10, MaxRows: 100,
	}
}

func testStore(t *testing.T) *mib.Store {
	t.Helper()
	store := mib.NewStore()
	store.LoadBuiltin()
	return store
}

func TestExecuteGet(t *testing.T) {
	agent := newFakeAgent(t, []gosnmp.SnmpPDU{
		{Name: "1.3.6.1.2.1.1.1.0", Type: gosnmp.OctetString, Value: []byte("edge-router-01")},
		{Name: "1.3.6.1.2.1.1.3.0", Type: gosnmp.TimeTicks, Value: uint32(123456)},
	})
	store := testStore(t)

	res := Execute(agentConfig(agent.port()), "get", []string{"1.3.6.1.2.1.1.1.0"}, nil, store)
	if res.Error != "" {
		t.Fatalf("unexpected error: %s", res.Error)
	}
	if res.Count != 1 || res.Vars[0].Value != "edge-router-01" {
		t.Fatalf("unexpected result: %+v", res.Vars)
	}
	if res.Vars[0].Name != "sysDescr.0" {
		t.Fatalf("symbolic name not resolved: %q", res.Vars[0].Name)
	}

	res = Execute(agentConfig(agent.port()), "get", []string{"1.3.6.1.2.1.1.3.0"}, nil, store)
	if res.Count != 1 || res.Vars[0].Extra == "" {
		t.Fatalf("timeticks not humanized: %+v", res.Vars)
	}
}

func TestExecuteWalkAndBulkWalk(t *testing.T) {
	agent := newFakeAgent(t, []gosnmp.SnmpPDU{
		{Name: "1.3.6.1.2.1.2.2.1.8.1", Type: gosnmp.Integer, Value: 1},
		{Name: "1.3.6.1.2.1.2.2.1.8.2", Type: gosnmp.Integer, Value: 2},
		{Name: "1.3.6.1.2.1.2.2.1.8.3", Type: gosnmp.Integer, Value: 7},
		{Name: "1.3.6.1.2.1.2.2.1.10.1", Type: gosnmp.Counter32, Value: uint(900)},
	})
	store := testStore(t)

	for _, op := range []string{"walk", "bulkwalk"} {
		res := Execute(agentConfig(agent.port()), op, []string{"1.3.6.1.2.1.2.2.1.8"}, nil, store)
		if res.Error != "" {
			t.Fatalf("%s: unexpected error: %s", op, res.Error)
		}
		if res.Count != 3 {
			t.Fatalf("%s: expected 3 rows, got %d (%+v)", op, res.Count, res.Vars)
		}
		if res.Vars[2].Value != "7" {
			t.Fatalf("%s: unexpected last value: %+v", op, res.Vars[2])
		}
	}
}

func TestExecuteSet(t *testing.T) {
	agent := newFakeAgent(t, []gosnmp.SnmpPDU{
		{Name: "1.3.6.1.2.1.1.5.0", Type: gosnmp.OctetString, Value: []byte("new-name")},
	})
	store := testStore(t)

	res := Execute(agentConfig(agent.port()), "set", nil,
		[]SetVar{{OID: "1.3.6.1.2.1.1.5.0", Type: "OctetString", Value: "new-name"}}, store)
	if res.Error != "" {
		t.Fatalf("unexpected error: %s", res.Error)
	}
	if res.Count != 1 || res.Vars[0].Value != "new-name" {
		t.Fatalf("unexpected set result: %+v", res.Vars)
	}
}

func TestExecuteUnreachable(t *testing.T) {
	store := testStore(t)
	// Port 1 on loopback is closed: the call must fail fast with a message.
	cfg := agentConfig(1)
	cfg.TimeoutMs = 300
	start := time.Now()
	res := Execute(cfg, "get", []string{"1.3.6.1.2.1.1.1.0"}, nil, store)
	if res.Error == "" {
		t.Fatalf("expected timeout error, got %+v", res)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("timeout handling too slow: %v", elapsed)
	}
}

// TestBuildV3SecurityLevels locks the v3 configuration rules: protocols the
// selected security level does not use must be cleared (gosnmp rejects a set
// protocol without a passphrase), and missing credentials fail with an
// actionable message.
func TestBuildV3SecurityLevels(t *testing.T) {
	base := Config{Host: "127.0.0.1", Port: 161, Version: "v3", User: "monitor",
		AuthProtocol: "SHA", PrivProtocol: "AES", TimeoutMs: 1000}

	usmOf := func(t *testing.T, cfg Config) (*gosnmp.GoSNMP, *gosnmp.UsmSecurityParameters) {
		t.Helper()
		c, err := cfg.Build()
		if err != nil {
			t.Fatalf("Build(%+v): %v", cfg, err)
		}
		usm, ok := c.SecurityParameters.(*gosnmp.UsmSecurityParameters)
		if !ok {
			t.Fatalf("unexpected security parameters type %T", c.SecurityParameters)
		}
		return c, usm
	}

	// noAuthNoPriv ignores the (default) auth/priv protocols and passwords.
	cfg := base
	cfg.SecurityLevel = "noAuthNoPriv"
	c, usm := usmOf(t, cfg)
	if c.MsgFlags != gosnmp.NoAuthNoPriv {
		t.Fatalf("msg flags = %v", c.MsgFlags)
	}
	if usm.AuthenticationProtocol != gosnmp.NoAuth || usm.PrivacyProtocol != gosnmp.NoPriv {
		t.Fatalf("protocols not cleared for noAuthNoPriv: auth=%v priv=%v",
			usm.AuthenticationProtocol, usm.PrivacyProtocol)
	}

	// authNoPriv needs only the authentication passphrase.
	cfg = base
	cfg.SecurityLevel = "authNoPriv"
	cfg.AuthPass = "authpass123"
	c, usm = usmOf(t, cfg)
	if c.MsgFlags != gosnmp.AuthNoPriv {
		t.Fatalf("msg flags = %v", c.MsgFlags)
	}
	if usm.AuthenticationProtocol != gosnmp.SHA || usm.AuthenticationPassphrase != "authpass123" {
		t.Fatalf("auth params = %+v", usm)
	}
	if usm.PrivacyProtocol != gosnmp.NoPriv || usm.PrivacyPassphrase != "" {
		t.Fatalf("privacy should be cleared for authNoPriv: %+v", usm)
	}

	// authPriv with MD5/DES (old devices) and SHA256/AES256 (new devices).
	for _, tc := range []struct {
		name, auth, priv string
		wantAuth         gosnmp.SnmpV3AuthProtocol
		wantPriv         gosnmp.SnmpV3PrivProtocol
	}{
		{"MD5/DES", "MD5", "DES", gosnmp.MD5, gosnmp.DES},
		{"SHA256/AES256", "SHA256", "AES256", gosnmp.SHA256, gosnmp.AES256},
	} {
		cfg = base
		cfg.SecurityLevel = "authPriv"
		cfg.AuthProtocol, cfg.PrivProtocol = tc.auth, tc.priv
		cfg.AuthPass, cfg.PrivPass = "authpass123", "privpass123"
		c, usm = usmOf(t, cfg)
		if c.MsgFlags != gosnmp.AuthPriv {
			t.Fatalf("%s: msg flags = %v", tc.name, c.MsgFlags)
		}
		if usm.AuthenticationProtocol != tc.wantAuth || usm.PrivacyProtocol != tc.wantPriv {
			t.Fatalf("%s: protocols = %v/%v", tc.name, usm.AuthenticationProtocol, usm.PrivacyProtocol)
		}
		if usm.AuthenticationPassphrase != "authpass123" || usm.PrivacyPassphrase != "privpass123" {
			t.Fatalf("%s: passphrases not forwarded", tc.name)
		}
	}

	// Missing credentials must be rejected before dialling.
	bad := []struct {
		name string
		edit func(*Config)
		want string
	}{
		{"empty user", func(c *Config) { c.SecurityLevel = "authPriv"; c.User = "" }, "用户名"},
		{"auth pass", func(c *Config) { c.SecurityLevel = "authPriv"; c.PrivPass = "x" }, "认证密码"},
		{"priv pass", func(c *Config) { c.SecurityLevel = "authPriv"; c.AuthPass = "x" }, "加密密码"},
		{"bad auth proto", func(c *Config) { c.SecurityLevel = "authNoPriv"; c.AuthPass = "x"; c.AuthProtocol = "BOGUS" }, "认证协议"},
		{"bad priv proto", func(c *Config) {
			c.SecurityLevel = "authPriv"
			c.AuthPass, c.PrivPass = "x", "y"
			c.PrivProtocol = "BOGUS"
		}, "加密协议"},
	}
	for _, tc := range bad {
		cfg = base
		tc.edit(&cfg)
		if _, err := cfg.Build(); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: err = %v, want substring %q", tc.name, err, tc.want)
		}
	}
}

// TestNormalizeErrorV3 checks that the terse library/report errors are mapped
// to actionable Chinese guidance.
func TestNormalizeErrorV3(t *testing.T) {
	cases := []struct{ in, want string }{
		{"unknown username", "不存在该用户"},
		{"incoming packet is not authentic, discarding", "设备拒绝了请求"},
		{"authentication failure", "设备拒绝了请求"},
		{"wrong digest", "认证密码错误或认证协议不匹配"},
		{"decryption error", "解密失败"},
		{"unknown security level", "安全级别不被设备接受"},
		{"unknown engine id", "引擎 ID 不匹配"},
		{"not in time window", "时间窗口"},
		{"request timeout (after 1 retries)", "请求超时"},
		{"read udp 127.0.0.1:1: i/o timeout", "请求超时"},
		{"securityParameters.AuthenticationPassphrase is required when an authentication protocol is specified", "认证密码为空"},
		{"securityParameters.PrivacyPassphrase is required when a privacy protocol is specified", "加密密码为空"},
		{"message is not authenticated but user \"x\" requires authentication", "设备要求认证"},
		{"some brand new failure", "some brand new failure"},
	}
	for _, tc := range cases {
		got := normalizeError(errString(tc.in))
		if !strings.Contains(got, tc.want) {
			t.Errorf("normalizeError(%q) = %q, want substring %q", tc.in, got, tc.want)
		}
	}
	if normalizeError(nil) != "" {
		t.Errorf("nil error should map to empty string")
	}
}

type errString string

func (e errString) Error() string { return string(e) }
