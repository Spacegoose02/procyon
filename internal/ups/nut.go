package ups

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

// Dial opens a TCP connection; tests replace it.
type Dial func(ctx context.Context, addr string) (net.Conn, error)

func netDial(ctx context.Context, addr string) (net.Conn, error) {
	d := net.Dialer{Timeout: 5 * time.Second}
	return d.DialContext(ctx, "tcp", addr)
}

// ---------- NUT (network UPS tools), port 3493 ----------
//
// The protocol is line based: "LIST UPS" and "LIST VAR <ups>" answer with
// BEGIN LIST ... / END LIST ... blocks, errors are "ERR <CODE>".

type nutConn struct {
	c net.Conn
	r *bufio.Reader
}

func (n *nutConn) cmd(line string) error {
	_, err := io.WriteString(n.c, line+"\n")
	return err
}

func (n *nutConn) readLine() (string, error) {
	s, err := n.r.ReadString('\n')
	if err != nil {
		return "", err
	}
	s = strings.TrimRight(s, "\r\n")
	if strings.HasPrefix(s, "ERR ") {
		return "", nutErr(strings.TrimPrefix(s, "ERR "))
	}
	return s, nil
}

// list sends "LIST <what>" and returns the lines between BEGIN and END.
func (n *nutConn) list(what string) ([]string, error) {
	if err := n.cmd("LIST " + what); err != nil {
		return nil, err
	}
	first, err := n.readLine()
	if err != nil {
		return nil, err
	}
	if first != "BEGIN LIST "+what {
		return nil, fmt.Errorf("unexpected reply %q", first)
	}
	var res []string
	for {
		l, err := n.readLine()
		if err != nil {
			return nil, err
		}
		if l == "END LIST "+what {
			return res, nil
		}
		res = append(res, l)
		if len(res) > 2000 {
			return nil, errors.New("reply too long")
		}
	}
}

func nutErr(code string) error {
	msg := map[string]string{
		"UNKNOWN-UPS":          "the server has no UPS by that name",
		"ACCESS-DENIED":        "the server refused access (check upsd.conf LISTEN and upsd.users)",
		"DATA-STALE":           "the UPS driver lost contact with the UPS (data is stale)",
		"DRIVER-NOT-CONNECTED": "the NUT driver isn't running or can't see the UPS",
		"PASSWORD-REQUIRED":    "the server needs a user name and password",
		"INVALID-PASSWORD":     "wrong password",
		"INVALID-USERNAME":     "unknown user name",
	}[code]
	if msg == "" {
		msg = strings.ToLower(code)
	}
	return fmt.Errorf("NUT: %s", msg)
}

// splitQuoted splits `VAR ups key "a \"b\""` into fields, unquoting.
func splitQuoted(s string) []string {
	var res []string
	var b strings.Builder
	inQ, esc, have := false, false, false
	for _, r := range s {
		switch {
		case esc:
			b.WriteRune(r)
			esc = false
		case r == '\\' && inQ:
			esc = true
		case r == '"':
			inQ = !inQ
			have = true
		case r == ' ' && !inQ:
			if have || b.Len() > 0 {
				res = append(res, b.String())
				b.Reset()
				have = false
			}
		default:
			b.WriteRune(r)
		}
	}
	if have || b.Len() > 0 {
		res = append(res, b.String())
	}
	return res
}

// NUTList returns the UPS names a NUT server knows, with descriptions.
func NUTList(ctx context.Context, dial Dial, addr string) (map[string]string, error) {
	n, closeFn, err := nutOpen(ctx, dial, addr, "", "")
	if err != nil {
		return nil, err
	}
	defer closeFn()
	lines, err := n.list("UPS")
	if err != nil {
		return nil, err
	}
	res := map[string]string{}
	for _, l := range lines {
		f := splitQuoted(l)
		if len(f) >= 2 && f[0] == "UPS" {
			res[f[1]] = strings.Join(f[2:], " ")
		}
	}
	return res, nil
}

func nutOpen(ctx context.Context, dial Dial, addr, user, pass string) (*nutConn, func(), error) {
	c, err := dial(ctx, addr)
	if err != nil {
		return nil, nil, err
	}
	dl := time.Now().Add(10 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(dl) {
		dl = d
	}
	_ = c.SetDeadline(dl)
	n := &nutConn{c: c, r: bufio.NewReader(c)}
	closeFn := func() { _ = n.cmd("LOGOUT"); c.Close() }
	if user != "" {
		for _, l := range []string{"USERNAME " + user, "PASSWORD " + pass} {
			if err := n.cmd(l); err != nil {
				c.Close()
				return nil, nil, err
			}
			if _, err := n.readLine(); err != nil { // OK or ERR
				c.Close()
				return nil, nil, err
			}
		}
	}
	return n, closeFn, nil
}

// ReadNUT reads every variable of one UPS. A blank name picks the first UPS
// the server lists.
func ReadNUT(ctx context.Context, dial Dial, addr, name, user, pass string) (Status, error) {
	n, closeFn, err := nutOpen(ctx, dial, addr, user, pass)
	if err != nil {
		return Status{}, err
	}
	defer closeFn()
	if name == "" {
		lines, err := n.list("UPS")
		if err != nil {
			return Status{}, err
		}
		for _, l := range lines {
			if f := splitQuoted(l); len(f) >= 2 && f[0] == "UPS" {
				name = f[1]
				break
			}
		}
		if name == "" {
			return Status{}, errors.New("NUT: the server has no UPS configured")
		}
	}
	lines, err := n.list("VAR " + name)
	if err != nil {
		return Status{}, err
	}
	vars := map[string]string{}
	for _, l := range lines {
		if f := splitQuoted(l); len(f) >= 4 && f[0] == "VAR" {
			vars[f[2]] = f[3]
		}
	}
	st := FromNUT(vars)
	st.Name = name
	return st, nil
}

func num(s string) (float64, bool) {
	f := strings.Fields(s)
	if len(f) == 0 {
		return 0, false
	}
	v, err := strconv.ParseFloat(f[0], 64)
	return v, err == nil
}

// FromNUT normalizes NUT variables (as from upsc).
func FromNUT(v map[string]string) Status {
	st := Status{Charge: -1, Runtime: -1, Load: -1, Raw: v}
	st.Flags = strings.Fields(v["ups.status"])
	st.OnBattery = st.Has("OB")
	st.LowBatt = st.Has("LB")
	if x, ok := num(v["battery.charge"]); ok {
		st.Charge = x
	}
	if x, ok := num(v["battery.runtime"]); ok {
		st.Runtime = int(x)
	}
	if x, ok := num(v["ups.load"]); ok {
		st.Load = x
	}
	st.InputV, _ = num(v["input.voltage"])
	st.OutputV, _ = num(v["output.voltage"])
	st.BatteryV, _ = num(v["battery.voltage"])
	if x, ok := num(v["ups.realpower.nominal"]); ok {
		st.Nominal = x
	} else if x, ok := num(v["ups.power.nominal"]); ok {
		st.Nominal = x * 0.6 // VA to W, the usual power factor when only VA is known
	}
	if x, ok := num(v["ups.realpower"]); ok {
		st.Power = x
	} else if st.Load >= 0 && st.Nominal > 0 {
		st.Power = st.Load / 100 * st.Nominal
	}
	st.Model = first(v["device.model"], v["ups.model"])
	st.Maker = first(v["device.mfr"], v["ups.mfr"])
	st.Serial = first(v["device.serial"], v["ups.serial"])
	return st
}

func first(ss ...string) string {
	for _, s := range ss {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return ""
}

// ---------- apcupsd network information server, port 3551 ----------
//
// Each message is a big-endian uint16 length and that many bytes. Send
// "status", read "KEY : value" lines until a zero length.

// ReadApcupsd reads the status of an apcupsd server (like apcaccess).
func ReadApcupsd(ctx context.Context, dial Dial, addr string) (Status, error) {
	c, err := dial(ctx, addr)
	if err != nil {
		return Status{}, err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	msg := []byte("status")
	if err := binary.Write(c, binary.BigEndian, uint16(len(msg))); err != nil {
		return Status{}, err
	}
	if _, err := c.Write(msg); err != nil {
		return Status{}, err
	}
	r := bufio.NewReader(c)
	vars := map[string]string{}
	for i := 0; i < 500; i++ {
		var n uint16
		if err := binary.Read(r, binary.BigEndian, &n); err != nil {
			return Status{}, fmt.Errorf("apcupsd: %w", err)
		}
		if n == 0 {
			return FromApcupsd(vars), nil
		}
		buf := make([]byte, n)
		if _, err := io.ReadFull(r, buf); err != nil {
			return Status{}, fmt.Errorf("apcupsd: %w", err)
		}
		k, val, ok := strings.Cut(string(buf), ":")
		if ok {
			vars[strings.TrimSpace(k)] = strings.TrimSpace(val)
		}
	}
	return Status{}, errors.New("apcupsd: reply too long")
}

// FromApcupsd normalizes apcaccess-style variables to NUT terms.
func FromApcupsd(v map[string]string) Status {
	st := Status{Charge: -1, Runtime: -1, Load: -1, Raw: v}
	for _, w := range strings.Fields(strings.ToUpper(v["STATUS"])) {
		switch w {
		case "ONLINE":
			st.Flags = append(st.Flags, "OL")
		case "ONBATT":
			st.Flags = append(st.Flags, "OB", "DISCHRG")
		case "LOWBATT":
			st.Flags = append(st.Flags, "LB")
		case "REPLACEBATT":
			st.Flags = append(st.Flags, "RB")
		case "OVERLOAD":
			st.Flags = append(st.Flags, "OVER")
		case "CAL":
			st.Flags = append(st.Flags, "CAL")
		case "TRIM":
			st.Flags = append(st.Flags, "TRIM")
		case "BOOST":
			st.Flags = append(st.Flags, "BOOST")
		case "COMMLOST":
			st.Flags = append(st.Flags, "COMMLOST")
		case "SHUTTING":
			st.Flags = append(st.Flags, "FSD")
		}
	}
	st.OnBattery = st.Has("OB")
	st.LowBatt = st.Has("LB")
	if x, ok := num(v["BCHARGE"]); ok {
		st.Charge = x
	}
	if x, ok := num(v["TIMELEFT"]); ok { // minutes
		st.Runtime = int(x * 60)
	}
	if x, ok := num(v["LOADPCT"]); ok {
		st.Load = x
	}
	st.InputV, _ = num(v["LINEV"])
	st.OutputV, _ = num(v["OUTPUTV"])
	st.BatteryV, _ = num(v["BATTV"])
	st.Nominal, _ = num(v["NOMPOWER"])
	if st.Load >= 0 && st.Nominal > 0 {
		st.Power = st.Load / 100 * st.Nominal
	}
	st.Model = first(v["MODEL"], v["APCMODEL"])
	if v["APC"] != "" || v["APCMODEL"] != "" { // apcupsd talks to APC units
		st.Maker = "APC"
	}
	st.Serial = v["SERIALNO"]
	return st
}
