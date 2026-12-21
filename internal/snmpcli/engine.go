package snmpcli

import (
	"encoding/hex"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/gosnmp/gosnmp"

	"snmptool/internal/mib"
)

// Config carries every connection parameter exposed by the UI.
type Config struct {
	Host      string `json:"host"`
	Port      int    `json:"port"`
	Version   string `json:"version"`
	Community string `json:"community"`
	Transport string `json:"transport"`

	User            string `json:"user"`
	SecurityLevel   string `json:"securityLevel"`
	AuthProtocol    string `json:"authProtocol"`
	AuthPass        string `json:"authPass"`
	PrivProtocol    string `json:"privProtocol"`
	PrivPass        string `json:"privPass"`
	ContextName     string `json:"contextName"`
	ContextEngineID string `json:"contextEngineId"`
	EngineID        string `json:"engineId"`

	TimeoutMs      int `json:"timeoutMs"`
	Retries        int `json:"retries"`
	MaxRepetitions int `json:"maxRepetitions"`
	MaxRows        int `json:"maxRows"`
	MaxOids        int `json:"maxOids"`
}

// VarBind is the JSON-friendly view of one returned OID.
type VarBind struct {
	OID   string `json:"oid"`
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value string `json:"value"`
	Extra string `json:"extra,omitempty"`
}

// Result is the outcome of one SNMP operation.
type Result struct {
	Vars    []VarBind `json:"vars"`
	Count   int       `json:"count"`
	Elapsed int64     `json:"elapsedMs"`
	Error   string    `json:"error,omitempty"`
}

// SetVar is one varbind supplied by the user for a SET request.
type SetVar struct {
	OID   string `json:"oid"`
	Type  string `json:"type"`
	Value string `json:"value"`
}

// TrapSpec describes an outgoing notification.
type TrapSpec struct {
	IsInform     bool     `json:"isInform"`
	NotifyOID    string   `json:"notifyOid"`
	Enterprise   string   `json:"enterprise"`
	AgentAddress string   `json:"agentAddress"`
	GenericTrap  int      `json:"genericTrap"`
	SpecificTrap int      `json:"specificTrap"`
	Uptime       uint32   `json:"uptime"`
	Vars         []SetVar `json:"vars"`
}

func (c Config) version() (gosnmp.SnmpVersion, error) {
	switch strings.ToLower(strings.TrimSpace(c.Version)) {
	case "v1", "1", "v1c":
		return gosnmp.Version1, nil
	case "v2c", "v2", "2", "":
		return gosnmp.Version2c, nil
	case "v3", "3":
		return gosnmp.Version3, nil
	}
	return 0, fmt.Errorf("unsupported SNMP version %q", c.Version)
}

func authProtocol(s string) gosnmp.SnmpV3AuthProtocol {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "MD5":
		return gosnmp.MD5
	case "SHA", "SHA1", "SHA-1":
		return gosnmp.SHA
	case "SHA224", "SHA-224":
		return gosnmp.SHA224
	case "SHA256", "SHA-256":
		return gosnmp.SHA256
	case "SHA384", "SHA-384":
		return gosnmp.SHA384
	case "SHA512", "SHA-512":
		return gosnmp.SHA512
	}
	return gosnmp.NoAuth
}

func privProtocol(s string) gosnmp.SnmpV3PrivProtocol {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "DES":
		return gosnmp.DES
	case "AES", "AES128", "AES-128":
		return gosnmp.AES
	case "AES192", "AES-192":
		return gosnmp.AES192
	case "AES256", "AES-256":
		return gosnmp.AES256
	case "AES192C":
		return gosnmp.AES192C
	case "AES256C":
		return gosnmp.AES256C
	}
	return gosnmp.NoPriv
}

func securityLevel(s string) gosnmp.SnmpV3MsgFlags {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "noauthnopriv":
		return gosnmp.NoAuthNoPriv
	case "authnopriv":
		return gosnmp.AuthNoPriv
	case "authpriv":
		return gosnmp.AuthPriv
	}
	return gosnmp.NoAuthNoPriv
}

// Build assembles a ready-to-use gosnmp client.
func (c Config) Build() (*gosnmp.GoSNMP, error) {
	v, err := c.version()
	if err != nil {
		return nil, err
	}
	host := strings.TrimSpace(c.Host)
	if host == "" {
		return nil, fmt.Errorf("target host is required")
	}
	port := c.Port
	if port <= 0 || port > 65535 {
		port = 161
	}
	timeout := time.Duration(c.TimeoutMs) * time.Millisecond
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	retries := c.Retries
	if retries < 0 {
		retries = 0
	}
	maxOids := c.MaxOids
	if maxOids <= 0 {
		maxOids = 20
	}

	transport := "udp"
	if strings.EqualFold(c.Transport, "tcp") {
		transport = "tcp"
	}

	client := &gosnmp.GoSNMP{
		Target:             host,
		Port:               uint16(port),
		Transport:          transport,
		Version:            v,
		Community:          c.Community,
		Timeout:            timeout,
		Retries:            retries,
		MaxOids:            maxOids,
		ExponentialTimeout: false,
	}
	if client.Community == "" {
		client.Community = "public"
	}

	if v == gosnmp.Version3 {
		level := securityLevel(c.SecurityLevel)
		user := strings.TrimSpace(c.User)
		if user == "" {
			return nil, fmt.Errorf("SNMPv3 用户名不能为空：请点击右上角「v3 参数」填写用户名")
		}
		// gosnmp validates that any protocol set has a passphrase, regardless of
		// the message flags. Clear the protocols a lower security level does not
		// use, otherwise noAuthNoPriv / authNoPriv fail without any credentials.
		usm := &gosnmp.UsmSecurityParameters{
			UserName:               user,
			AuthenticationProtocol: gosnmp.NoAuth,
			PrivacyProtocol:        gosnmp.NoPriv,
		}
		if level == gosnmp.AuthNoPriv || level == gosnmp.AuthPriv {
			usm.AuthenticationProtocol = authProtocol(c.AuthProtocol)
			usm.AuthenticationPassphrase = c.AuthPass
			if usm.AuthenticationProtocol == gosnmp.NoAuth {
				return nil, fmt.Errorf("SNMPv3 认证协议不受支持或未选择（当前 %q），可选 MD5 / SHA / SHA224 / SHA256 / SHA384 / SHA512", c.AuthProtocol)
			}
			if c.AuthPass == "" {
				return nil, fmt.Errorf("SNMPv3 认证密码为空：安全级别需要认证，请点击右上角「v3 参数」填写认证密码")
			}
		}
		if level == gosnmp.AuthPriv {
			usm.PrivacyProtocol = privProtocol(c.PrivProtocol)
			usm.PrivacyPassphrase = c.PrivPass
			if usm.PrivacyProtocol == gosnmp.NoPriv {
				return nil, fmt.Errorf("SNMPv3 加密协议不受支持或未选择（当前 %q），可选 DES / AES / AES192 / AES256 / AES192C / AES256C", c.PrivProtocol)
			}
			if c.PrivPass == "" {
				return nil, fmt.Errorf("SNMPv3 加密密码为空：安全级别为 authPriv 时必须填写加密密码")
			}
		}
		if c.EngineID != "" {
			b, err := decodeHexOrRaw(c.EngineID)
			if err != nil {
				return nil, fmt.Errorf("invalid engine id: %w", err)
			}
			usm.AuthoritativeEngineID = string(b)
		}
		client.SecurityModel = gosnmp.UserSecurityModel
		client.MsgFlags = level
		client.SecurityParameters = usm
		client.ContextName = c.ContextName
		if c.ContextEngineID != "" {
			b, err := decodeHexOrRaw(c.ContextEngineID)
			if err != nil {
				return nil, fmt.Errorf("invalid context engine id: %w", err)
			}
			client.ContextEngineID = string(b)
		}
	}
	return client, nil
}

func mustHex(s string) []byte {
	b, err := decodeHexOrRaw(s)
	if err != nil {
		return nil
	}
	return b
}

func decodeHexOrRaw(s string) ([]byte, error) {
	clean := strings.NewReplacer(" ", "", ":", "", "-", "", "0x", "", "0X", "").Replace(s)
	if len(clean)%2 != 0 {
		return nil, fmt.Errorf("hex string must have an even number of digits")
	}
	b, err := hex.DecodeString(clean)
	if err != nil {
		return nil, err
	}
	return b, nil
}

// Execute runs one read operation against the target.
func Execute(cfg Config, op string, oids []string, setVars []SetVar, store *mib.Store) Result {
	start := time.Now()
	res := Result{Vars: []VarBind{}}
	client, err := cfg.Build()
	if err != nil {
		res.Error = err.Error()
		return res
	}
	// Conn is nil until Connect() succeeds, so only close when dialled.
	defer func() {
		if client.Conn != nil {
			_ = client.Conn.Close()
		}
	}()

	if err := client.Connect(); err != nil {
		res.Error = normalizeError(err)
		res.Elapsed = time.Since(start).Milliseconds()
		return res
	}

	op = strings.ToLower(strings.TrimSpace(op))
	var pkt *gosnmp.SnmpPacket

	switch op {
	case "get", "getnext", "getbulk":
		oids = cleanOIDs(oids)
		if len(oids) == 0 {
			res.Error = "at least one OID is required"
			return res
		}
		switch op {
		case "get":
			pkt, err = client.Get(oids)
		case "getnext":
			pkt, err = client.GetNext(oids)
		case "getbulk":
			nonRepeaters := uint8(0)
			maxRep := uint32(cfg.MaxRepetitions)
			if maxRep <= 0 {
				maxRep = 10
			}
			pkt, err = client.GetBulk(oids, nonRepeaters, maxRep)
		}
	case "walk", "subtree", "bulkwalk":
		roots := cleanOIDs(oids)
		if len(roots) == 0 {
			res.Error = "a subtree OID is required"
			return res
		}
		maxRows := cfg.MaxRows
		if maxRows <= 0 {
			maxRows = 2000
		}
		for _, root := range roots {
			var rows []gosnmp.SnmpPDU
			rows, err = walkRoot(client, root, op)
			if err != nil {
				break
			}
			for _, p := range rows {
				res.Vars = append(res.Vars, toVarBind(p, store))
				if maxRows > 0 && len(res.Vars) >= maxRows {
					break
				}
			}
			if maxRows > 0 && len(res.Vars) >= maxRows {
				break
			}
		}
	case "set":
		var pdus []gosnmp.SnmpPDU
		for _, sv := range setVars {
			pdu, err := buildSetPDU(sv, store)
			if err != nil {
				res.Error = err.Error()
				res.Elapsed = time.Since(start).Milliseconds()
				return res
			}
			pdus = append(pdus, pdu)
		}
		if len(pdus) == 0 {
			res.Error = "at least one varbind is required"
			return res
		}
		pkt, err = client.Set(pdus)
	default:
		res.Error = fmt.Sprintf("unknown operation %q", op)
		return res
	}

	res.Elapsed = time.Since(start).Milliseconds()
	if err != nil {
		res.Error = normalizeError(err)
		return res
	}
	if pkt != nil {
		for _, p := range pkt.Variables {
			res.Vars = append(res.Vars, toVarBind(p, store))
		}
	}
	res.Count = len(res.Vars)
	if len(res.Vars) == 0 && pkt != nil && pkt.Error == gosnmp.NoSuchName {
		res.Error = fmt.Sprintf("no such object (SNMP error %d, index %d)", pkt.Error, pkt.ErrorIndex)
	}
	return res
}

func walkRoot(client *gosnmp.GoSNMP, root, op string) ([]gosnmp.SnmpPDU, error) {
	if op == "bulkwalk" && client.Version != gosnmp.Version1 {
		return client.BulkWalkAll(root)
	}
	return client.WalkAll(root)
}

func cleanOIDs(in []string) []string {
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		s = strings.TrimPrefix(s, ".")
		if s == "" {
			continue
		}
		out = append(out, s)
	}
	return out
}

// normalizeError turns library errors into messages a network engineer can act
// on. v3 security failures (report PDUs) otherwise only surface as terse
// strings such as "wrong digest".
func normalizeError(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "unknown username"), strings.Contains(lower, "unknown user name"):
		return "SNMPv3 认证失败：设备上不存在该用户或未启用该用户（unknown username）。请核对用户名、安全级别，以及设备为该用户配置的认证/加密密码"
	case strings.Contains(lower, "wrong digest"):
		return "SNMPv3 认证失败：认证密码错误或认证协议不匹配（wrong digest）。请核对认证协议（MD5 或 SHA 系列）与认证密码"
	case strings.Contains(lower, "incoming packet is not authentic"),
		strings.Contains(lower, "authentication failure"):
		return "SNMPv3 认证失败：设备拒绝了请求（用户名、安全级别、认证协议或认证密码与设备不一致）。请核对用户名、安全级别、认证协议（MD5 或 SHA 系列）与认证密码"
	case strings.Contains(lower, "decryption error"):
		return "SNMPv3 解密失败：加密密码错误或加密协议不匹配（decryption error）。请核对加密协议（DES 或 AES 系列）与加密密码"
	case strings.Contains(lower, "unknown security level"):
		return "SNMPv3 安全级别不被设备接受（unknown security level）。请核对安全级别（authPriv / authNoPriv / noAuthNoPriv）是否与设备一致"
	case strings.Contains(lower, "unknown security model"):
		return "SNMPv3 安全模型不被设备接受（unknown security models）"
	case strings.Contains(lower, "not in time window"):
		return "SNMPv3 引擎时间窗口校验失败（not in time window）。请重试；若持续失败，检查设备时钟或清空「EngineID」后重新自动发现"
	case strings.Contains(lower, "unknown engine id"):
		return "SNMPv3 引擎 ID 不匹配（unknown engine id）。请清空「EngineID」由设备自动发现后重试"
	case strings.Contains(lower, "authenticationpassphrase is required"):
		return "SNMPv3 认证密码为空：当前安全级别需要认证，请点击右上角「v3 参数」填写认证密码"
	case strings.Contains(lower, "privacypassphrase is required"):
		return "SNMPv3 加密密码为空：安全级别 authPriv 必须填写加密密码"
	case strings.Contains(lower, "authenticationprotocol is required"):
		return "SNMPv3 认证协议未设置，请点击右上角「v3 参数」选择 MD5 或 SHA 系列"
	case strings.Contains(lower, "privacyprotocol is required"):
		return "SNMPv3 加密协议未设置，请点击右上角「v3 参数」选择 DES 或 AES 系列"
	case strings.Contains(lower, "username is required"):
		return "SNMPv3 用户名不能为空，请点击右上角「v3 参数」填写"
	case strings.Contains(lower, "message is not authenticated"):
		return "SNMPv3 设备要求认证，但当前安全级别未启用认证。请将安全级别提高到 authNoPriv 或 authPriv"
	case strings.Contains(lower, "timeout"), strings.Contains(lower, "request timeout"):
		return "请求超时：请检查目标地址、端口、防火墙与设备 ACL；v1/v2c 核对 community，v3 逐项核对用户名、安全级别、认证协议与密码、加密协议与密码（v3 认证或解密不通过时，部分设备静默丢弃请求，表现为超时）"
	case strings.Contains(lower, "no response"):
		return "设备无响应（no response）"
	case strings.Contains(lower, "no such host"), strings.Contains(lower, "no route to host"),
		strings.Contains(lower, "connection refused"), strings.Contains(lower, "network is unreachable"):
		return "无法连接目标：" + msg
	}
	return msg
}

// buildSetPDU converts a UI varbind into a gosnmp PDU, inferring the ASN.1
// type from the MIB when the caller leaves it on "auto".
func buildSetPDU(sv SetVar, store *mib.Store) (gosnmp.SnmpPDU, error) {
	oid := strings.TrimSpace(strings.TrimPrefix(sv.OID, "."))
	if oid == "" {
		return gosnmp.SnmpPDU{}, fmt.Errorf("SET requires an OID")
	}
	typ := strings.ToLower(strings.TrimSpace(sv.Type))
	if typ == "" || typ == "auto" {
		typ = inferType(oid, store)
	}
	val := sv.Value
	pdu := gosnmp.SnmpPDU{Name: oid, Type: gosnmp.OctetString}
	switch typ {
	case "integer", "int":
		n, err := strconv.ParseInt(strings.TrimSpace(val), 10, 64)
		if err != nil {
			return pdu, fmt.Errorf("%s: %q is not an integer", oid, val)
		}
		pdu.Type = gosnmp.Integer
		pdu.Value = int(n)
	case "string", "octetstring", "octet":
		pdu.Type = gosnmp.OctetString
		pdu.Value = []byte(val)
	case "hex":
		b, err := decodeHexOrRaw(val)
		if err != nil {
			return pdu, fmt.Errorf("%s: invalid hex value: %w", oid, err)
		}
		pdu.Type = gosnmp.OctetString
		pdu.Value = b
	case "oid":
		pdu.Type = gosnmp.ObjectIdentifier
		pdu.Value = strings.TrimPrefix(strings.TrimSpace(val), ".")
	case "ip", "ipaddress":
		ip := net.ParseIP(strings.TrimSpace(val))
		if ip == nil {
			return pdu, fmt.Errorf("%s: %q is not an IP address", oid, val)
		}
		pdu.Type = gosnmp.IPAddress
		pdu.Value = ip.String()
	case "counter", "counter32":
		n, err := strconv.ParseUint(strings.TrimSpace(val), 10, 32)
		if err != nil {
			return pdu, fmt.Errorf("%s: %q is not a Counter32", oid, val)
		}
		pdu.Type = gosnmp.Counter32
		pdu.Value = uint(n)
	case "gauge", "gauge32", "unsigned":
		n, err := strconv.ParseUint(strings.TrimSpace(val), 10, 32)
		if err != nil {
			return pdu, fmt.Errorf("%s: %q is not a Gauge32", oid, val)
		}
		pdu.Type = gosnmp.Gauge32
		pdu.Value = uint(n)
	case "timeticks", "time":
		n, err := strconv.ParseUint(strings.TrimSpace(val), 10, 32)
		if err != nil {
			return pdu, fmt.Errorf("%s: %q is not a TimeTicks value", oid, val)
		}
		pdu.Type = gosnmp.TimeTicks
		pdu.Value = uint(n)
	case "counter64":
		n, err := strconv.ParseUint(strings.TrimSpace(val), 10, 64)
		if err != nil {
			return pdu, fmt.Errorf("%s: %q is not a Counter64", oid, val)
		}
		pdu.Type = gosnmp.Counter64
		pdu.Value = n
	case "null":
		pdu.Type = gosnmp.Null
		pdu.Value = nil
	default:
		return pdu, fmt.Errorf("%s: unsupported type %q", oid, sv.Type)
	}
	return pdu, nil
}

func inferType(oid string, store *mib.Store) string {
	if store == nil {
		return "string"
	}
	_, n, _ := store.Resolve(oid)
	if n == nil {
		return "string"
	}
	switch strings.ToUpper(n.BaseType) {
	case "INTEGER", "INTEGER32":
		return "integer"
	case "OCTET STRING", "DISPLAYSTRING", "PHYSADDRESS":
		return "string"
	case "OBJECT IDENTIFIER":
		return "oid"
	case "IPADDRESS":
		return "ip"
	case "COUNTER32":
		return "counter"
	case "GAUGE32", "UNSIGNED32":
		return "gauge"
	case "TIMETICKS":
		return "timeticks"
	case "COUNTER64":
		return "counter64"
	}
	return "string"
}

func toVarBind(p gosnmp.SnmpPDU, store *mib.Store) VarBind {
	p.Name = strings.TrimPrefix(p.Name, ".")
	vb := VarBind{OID: p.Name}
	vb.Name = p.Name
	if store != nil {
		label, _, _ := store.Resolve(p.Name)
		vb.Name = label
	}
	switch p.Type {
	case gosnmp.OctetString:
		b, ok := p.Value.([]byte)
		if !ok {
			vb.Type = "STRING"
			vb.Value = fmt.Sprintf("%v", p.Value)
			break
		}
		if printable(b) {
			vb.Type = "STRING"
			vb.Value = string(b)
		} else {
			vb.Type = "HEX-STRING"
			vb.Value = hex.EncodeToString(b)
			vb.Extra = fmt.Sprintf("%d bytes", len(b))
		}
	case gosnmp.Integer:
		vb.Type = "INTEGER"
		vb.Value = fmt.Sprintf("%d", gosnmp.ToBigInt(p.Value))
	case gosnmp.Counter32:
		vb.Type = "Counter32"
		vb.Value = fmt.Sprintf("%d", gosnmp.ToBigInt(p.Value))
	case gosnmp.Gauge32:
		vb.Type = "Gauge32"
		vb.Value = fmt.Sprintf("%d", gosnmp.ToBigInt(p.Value))
	case gosnmp.TimeTicks:
		n := gosnmp.ToBigInt(p.Value)
		vb.Type = "Timeticks"
		vb.Value = n.String()
		vb.Extra = ticksHuman(n.Uint64())
	case gosnmp.Counter64:
		vb.Type = "Counter64"
		vb.Value = fmt.Sprintf("%d", gosnmp.ToBigInt(p.Value))
	case gosnmp.ObjectIdentifier:
		vb.Type = "OID"
		s, _ := p.Value.(string)
		vb.Value = s
		if store != nil && s != "" {
			label, _, _ := store.Resolve(s)
			if label != s {
				vb.Extra = label
			}
		}
	case gosnmp.IPAddress:
		vb.Type = "IpAddress"
		vb.Value = fmt.Sprintf("%v", p.Value)
	case gosnmp.Null:
		vb.Type = "NULL"
		vb.Value = ""
	case gosnmp.NoSuchObject:
		vb.Type = "NoSuchObject"
		vb.Value = "no such object"
	case gosnmp.NoSuchInstance:
		vb.Type = "NoSuchInstance"
		vb.Value = "no such instance"
	case gosnmp.EndOfMibView:
		vb.Type = "EndOfMibView"
		vb.Value = "end of MIB view"
	default:
		vb.Type = strings.ToUpper(p.Type.String())
		vb.Value = fmt.Sprintf("%v", p.Value)
	}
	return vb
}

func printable(b []byte) bool {
	if len(b) == 0 {
		return true
	}
	for _, c := range b {
		if c == '\n' || c == '\r' || c == '\t' {
			continue
		}
		if c < 0x20 || c > 0x7e {
			return false
		}
	}
	return true
}

func ticksHuman(n uint64) string {
	cs := n % 100
	s := (n / 100) % 60
	m := (n / 6000) % 60
	h := (n / 360000) % 24
	d := n / 8640000
	switch {
	case d > 0:
		return fmt.Sprintf("%dd %dh %dm", d, h, m)
	case h > 0:
		return fmt.Sprintf("%dh %dm %ds", h, m, s)
	case m > 0:
		return fmt.Sprintf("%dm %d.%02ds", m, s, cs)
	}
	return fmt.Sprintf("%d.%02ds", s, cs)
}
