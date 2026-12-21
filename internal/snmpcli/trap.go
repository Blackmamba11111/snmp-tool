package snmpcli

import (
	"fmt"
	"net"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gosnmp/gosnmp"

	"snmptool/internal/mib"
)

// SendNotification emits a Trap or an Inform for v2c/v3, or a v1 Trap.
func SendNotification(cfg Config, spec TrapSpec, store *mib.Store) Result {
	start := time.Now()
	res := Result{Vars: []VarBind{}}
	client, err := cfg.Build()
	if err != nil {
		res.Error = err.Error()
		return res
	}
	if client.Port == 161 {
		client.Port = 162
	}
	defer func() {
		// Conn is nil until Connect() succeeds; a v1 PDU with no varbinds
		// returns before that point.
		if client.Conn != nil {
			_ = client.Conn.Close()
		}
	}()

	v, _ := cfg.version()
	// A v3 Trap is emitted with this tool as the authoritative engine; without a
	// local engine ID the library would block on discovery against the receiver.
	if v == gosnmp.Version3 && !spec.IsInform && strings.TrimSpace(cfg.EngineID) == "" {
		cfg.EngineID = localEngineIDHex
	}
	uptime := spec.Uptime
	if uptime == 0 {
		uptime = uint32(time.Since(bootTime).Seconds() * 100)
	}

	var vars []gosnmp.SnmpPDU
	if v != gosnmp.Version1 {
		vars = append(vars, gosnmp.SnmpPDU{
			Name: "1.3.6.1.2.1.1.3.0", Type: gosnmp.TimeTicks, Value: uptime,
		})
		if spec.NotifyOID != "" {
			vars = append(vars, gosnmp.SnmpPDU{
				Name:  "1.3.6.1.6.3.1.1.4.1.0",
				Type:  gosnmp.ObjectIdentifier,
				Value: strings.TrimPrefix(strings.TrimSpace(spec.NotifyOID), "."),
			})
		}
	}
	for _, sv := range spec.Vars {
		if strings.TrimSpace(sv.OID) == "" {
			continue
		}
		pdu, err := buildSetPDU(sv, store)
		if err != nil {
			res.Error = err.Error()
			res.Elapsed = time.Since(start).Milliseconds()
			return res
		}
		vars = append(vars, pdu)
	}
	// A v1 Trap carries enterprise/generic/specific fields and may legitimately
	// have no varbinds; v2c/v3 PDUs must carry at least the uptime pair.
	if len(vars) == 0 && v != gosnmp.Version1 {
		res.Error = "a notification requires at least one varbind or a notification OID"
		res.Elapsed = time.Since(start).Milliseconds()
		return res
	}

	trap := gosnmp.SnmpTrap{
		Variables:    vars,
		IsInform:     spec.IsInform,
		Enterprise:   strings.TrimPrefix(strings.TrimSpace(spec.Enterprise), "."),
		AgentAddress: spec.AgentAddress,
		GenericTrap:  spec.GenericTrap,
		SpecificTrap: spec.SpecificTrap,
		Timestamp:    uint(uptime),
	}
	if v == gosnmp.Version1 {
		if trap.Enterprise == "" {
			trap.Enterprise = "1.3.6.1.4.1.8072.9999"
		}
		if trap.AgentAddress == "" {
			trap.AgentAddress = localIPv4()
		}
	}

	if err := client.Connect(); err != nil {
		res.Error = normalizeError(err)
		res.Elapsed = time.Since(start).Milliseconds()
		return res
	}
	resp, err := client.SendTrap(trap)
	res.Elapsed = time.Since(start).Milliseconds()
	if err != nil {
		res.Error = normalizeError(err)
		return res
	}
	if resp != nil {
		for _, p := range resp.Variables {
			res.Vars = append(res.Vars, toVarBind(p, store))
		}
	}
	res.Count = len(res.Vars)
	return res
}

var bootTime = time.Now()

func localIPv4() string {
	conn, err := net.Dial("udp", "8.8.8.8:80")
	if err != nil {
		return "127.0.0.1"
	}
	defer conn.Close()
	if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok {
		return addr.IP.String()
	}
	return "127.0.0.1"
}

// discardLogger silences the library's internal diagnostics.
type discardLogger struct{}

func (discardLogger) Print(v ...any)                 {}
func (discardLogger) Printf(format string, v ...any) {}

func newDiscardLogger() gosnmp.Logger { return gosnmp.NewLogger(discardLogger{}) }

// V3User is one credential entry used to decrypt received v3 traps.
type V3User struct {
	User     string `json:"user"`
	Auth     string `json:"auth"`
	AuthPass string `json:"authPass"`
	Priv     string `json:"priv"`
	PrivPass string `json:"privPass"`
}

// TrapEvent is one received notification.
type TrapEvent struct {
	ID         int64     `json:"id"`
	Received   string    `json:"received"`
	Source     string    `json:"source"`
	Version    string    `json:"version"`
	PDUType    string    `json:"pduType"`
	Community  string    `json:"community"`
	User       string    `json:"user"`
	NotifyOID  string    `json:"notifyOid"`
	NotifyName string    `json:"notifyName"`
	Uptime     string    `json:"uptime"`
	Enterprise string    `json:"enterprise"`
	Vars       []VarBind `json:"vars"`
	Raw        int       `json:"rawBytes"`
}

// TrapReceiver listens for Trap and Inform PDUs and keeps a bounded history.
type TrapReceiver struct {
	mu      sync.Mutex
	params  []*gosnmp.GoSNMP
	udp     *gosnmp.TrapListener
	tcp     *gosnmp.TrapListener
	running bool
	port    int
	events  []TrapEvent
	subs    map[chan TrapEvent]struct{}
	seq     int64
	store   *mib.Store
	lastErr string
	count   int64
}

// NewTrapReceiver creates an idle receiver.
func NewTrapReceiver(store *mib.Store) *TrapReceiver {
	return &TrapReceiver{
		events: make([]TrapEvent, 0, 256),
		subs:   map[chan TrapEvent]struct{}{},
		store:  store,
	}
}

// localEngineIDHex is the engine ID this tool uses when it acts as the
// authoritative engine (v3 notifications it originates, and discovery
// responses it must provide as a receiver).
const localEngineIDHex = "80001f8880534e4d5031"

func securityTable(users []V3User) *gosnmp.SnmpV3SecurityParametersTable {
	table := gosnmp.NewSnmpV3SecurityParametersTable(newDiscardLogger())
	// A no-auth entry with an empty name lets SNMPv3 engine-discovery probes
	// decode, so the receiver can answer them with a Report PDU.
	if b, err := decodeHexOrRaw(localEngineIDHex); err == nil {
		_ = table.Add("", &gosnmp.UsmSecurityParameters{
			UserName:               "",
			AuthenticationProtocol: gosnmp.NoAuth,
			PrivacyProtocol:        gosnmp.NoPriv,
			AuthoritativeEngineID:  string(b),
			Logger:                 newDiscardLogger(),
		})
	}
	for _, u := range users {
		if strings.TrimSpace(u.User) == "" {
			continue
		}
		sp := &gosnmp.UsmSecurityParameters{
			UserName:                 u.User,
			AuthenticationProtocol:   authProtocol(u.Auth),
			AuthenticationPassphrase: u.AuthPass,
			PrivacyProtocol:          privProtocol(u.Priv),
			PrivacyPassphrase:        u.PrivPass,
			Logger:                   newDiscardLogger(),
		}
		_ = table.Add(u.User, sp)
	}
	return table
}

func (r *TrapReceiver) buildParams(users []V3User, transport string) *gosnmp.GoSNMP {
	p := &gosnmp.GoSNMP{
		Version:       gosnmp.Version3,
		Transport:     transport,
		SecurityModel: gosnmp.UserSecurityModel,
		MsgFlags:      gosnmp.AuthPriv,
		Timeout:       3 * time.Second,
		Retries:       0,
		Logger:        newDiscardLogger(),
		SecurityParameters: &gosnmp.UsmSecurityParameters{
			Logger: newDiscardLogger(),
			// A local engine ID lets the receiver answer SNMPv3 engine
			// discovery probes (RFC 3414 section 4), which senders need
			// before they can emit an authenticated v3 notification.
			AuthoritativeEngineID: string(mustHex(localEngineIDHex)),
		},
	}
	p.SetTrapSecurityParametersTable(securityTable(users))
	return p
}

// Start begins listening. Users may be empty for v1/v2c only.
func (r *TrapReceiver) Start(port int, users []V3User, withTCP bool) error {
	if port <= 0 || port > 65535 {
		port = 162
	}
	r.mu.Lock()
	if r.running {
		table := securityTable(users)
		for _, p := range r.params {
			p.SetTrapSecurityParametersTable(table)
		}
		r.mu.Unlock()
		return nil
	}
	r.mu.Unlock()

	udpParams := r.buildParams(users, "udp")
	udpListener := gosnmp.NewTrapListener()
	udpListener.Params = udpParams
	udpListener.OnNewTrap = r.onTrap
	udpListener.CloseTimeout = 2 * time.Second

	udpErr := make(chan error, 1)
	go func() { udpErr <- udpListener.Listen(fmt.Sprintf("0.0.0.0:%d", port)) }()
	select {
	case <-udpListener.Listening():
	case err := <-udpErr:
		r.setErr(err.Error())
		return fmt.Errorf("无法在 UDP %d 监听：%w（端口可能被占用，或低于 1024 需要管理员权限）", port, err)
	case <-time.After(2500 * time.Millisecond):
		udpListener.Close()
		return fmt.Errorf("UDP %d 监听超时", port)
	}

	r.mu.Lock()
	r.udp = udpListener
	r.params = []*gosnmp.GoSNMP{udpParams}
	r.port = port
	r.running = true
	r.lastErr = ""
	r.mu.Unlock()

	if withTCP {
		tcpParams := r.buildParams(users, "tcp")
		tcpListener := gosnmp.NewTrapListener()
		tcpListener.Params = tcpParams
		tcpListener.OnNewTrap = r.onTrap
		tcpListener.CloseTimeout = 2 * time.Second
		tcpErr := make(chan error, 1)
		go func() { tcpErr <- tcpListener.Listen(fmt.Sprintf("tcp://0.0.0.0:%d", port)) }()
		select {
		case <-tcpListener.Listening():
			r.mu.Lock()
			r.tcp = tcpListener
			r.params = append(r.params, tcpParams)
			r.mu.Unlock()
		case err := <-tcpErr:
			r.setErr("TCP: " + err.Error())
		case <-time.After(1500 * time.Millisecond):
			tcpListener.Close()
		}
	}
	return nil
}

func (r *TrapReceiver) setErr(msg string) {
	r.mu.Lock()
	r.lastErr = msg
	r.mu.Unlock()
}

// Stop closes the listener.
func (r *TrapReceiver) Stop() {
	r.mu.Lock()
	udp := r.udp
	tcp := r.tcp
	r.udp = nil
	r.tcp = nil
	r.running = false
	r.mu.Unlock()
	if udp != nil {
		udp.Close()
	}
	if tcp != nil {
		tcp.Close()
	}
}

// Status reports the current listener state.
func (r *TrapReceiver) Status() (bool, int, int64, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.running, r.port, r.count, r.lastErr
}

// Events returns a copy of the buffered history, newest first.
func (r *TrapReceiver) Events() []TrapEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]TrapEvent, len(r.events))
	copy(out, r.events)
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// Clear drops the buffered history.
func (r *TrapReceiver) Clear() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = r.events[:0]
}

// Subscribe returns a channel feeding live events plus an unsubscribe func.
func (r *TrapReceiver) Subscribe() (chan TrapEvent, func()) {
	ch := make(chan TrapEvent, 32)
	r.mu.Lock()
	r.subs[ch] = struct{}{}
	r.mu.Unlock()
	return ch, func() {
		r.mu.Lock()
		if _, ok := r.subs[ch]; ok {
			delete(r.subs, ch)
			close(ch)
		}
		r.mu.Unlock()
	}
}

// onTrap converts a decoded PDU into an event and fan-outs to subscribers.
func (r *TrapReceiver) onTrap(packet *gosnmp.SnmpPacket, addr *net.UDPAddr) {
	if packet == nil {
		return
	}
	ev := TrapEvent{
		Received:  time.Now().Format("2006-01-02 15:04:05.000"),
		Version:   versionName(packet.Version),
		PDUType:   pduName(packet.PDUType),
		Community: packet.Community,
	}
	if addr != nil {
		ev.Source = addr.String()
	}
	if usm, ok := packet.SecurityParameters.(*gosnmp.UsmSecurityParameters); ok && usm != nil {
		ev.User = usm.UserName
	}

	if packet.PDUType == gosnmp.Trap && packet.Version == gosnmp.Version1 {
		ent := strings.TrimPrefix(packet.Enterprise, ".")
		ev.Enterprise = ent
		ev.NotifyOID = ent
		label := ent
		if r.store != nil && ent != "" {
			if l, _, _ := r.store.Resolve(ent); l != "" {
				label = l
			}
		}
		ev.NotifyName = fmt.Sprintf("%s · generic=%d specific=%d", label, packet.GenericTrap, packet.SpecificTrap)
	}

	for _, p := range packet.Variables {
		vb := toVarBind(p, r.store)
		switch strings.TrimPrefix(p.Name, ".") {
		case "1.3.6.1.6.3.1.1.4.1.0":
			oid, _ := p.Value.(string)
			if oid == "" {
				oid = fmt.Sprintf("%v", p.Value)
			}
			oid = strings.TrimPrefix(oid, ".")
			ev.NotifyOID = oid
			if r.store != nil {
				label, _, _ := r.store.Resolve(oid)
				ev.NotifyName = label
			} else {
				ev.NotifyName = oid
			}
			continue
		case "1.3.6.1.2.1.1.3.0":
			ev.Uptime = vb.Value
			if vb.Extra != "" {
				ev.Uptime += " (" + vb.Extra + ")"
			}
		}
		ev.Vars = append(ev.Vars, vb)
	}

	r.mu.Lock()
	r.seq++
	ev.ID = r.seq
	r.count++
	r.events = append(r.events, ev)
	if len(r.events) > 500 {
		r.events = r.events[len(r.events)-500:]
	}
	for ch := range r.subs {
		select {
		case ch <- ev:
		default:
		}
	}
	r.mu.Unlock()
}

func versionName(v gosnmp.SnmpVersion) string {
	switch v {
	case gosnmp.Version1:
		return "v1"
	case gosnmp.Version2c:
		return "v2c"
	case gosnmp.Version3:
		return "v3"
	}
	return "unknown"
}

func pduName(t gosnmp.PDUType) string {
	switch t {
	case gosnmp.Trap:
		return "Trap(v1)"
	case gosnmp.SNMPv2Trap:
		return "Trap(v2)"
	case gosnmp.InformRequest:
		return "Inform"
	case gosnmp.GetResponse:
		return "Response"
	case gosnmp.Report:
		return "Report"
	}
	return t.String()
}

// SortModuleNames is a helper used by callers that need deterministic output.
func SortModuleNames(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}
